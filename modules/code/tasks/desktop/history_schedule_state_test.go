package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"

	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestRejectedMutationPostOnlyReleasesBoardState(t *testing.T) {
	b := newBoardView()
	var work func()
	var wakes, callbacks int
	b.services = view.Services{
		Async: func(fn func()) bool { work = fn; return true },
		Post:  func(func(*ui.Context)) bool { return false },
		Wake:  func() { wakes++ },
	}
	b.invalidateFn = func() { callbacks++ }
	b.accepting = map[uint64]bool{1: true}
	other := ui.NewTester(func() {
		p := b.observe(ui.Current())
		d := p.detail(1)
		ui.Text(func() string {
			d.review.read()
			if b.reviewActionPending(1) {
				return "Review pending"
			}
			return "Ready"
		})
		ui.Text(func() string {
			p.data.read()
			if item, ok := b.item(1); ok {
				return item.Title
			}
			return "Waiting"
		})
	}, 420, 220)
	defer other.Close()
	if !other.HasText("Review pending") || !other.HasText("Waiting") {
		t.Fatal(other.Texts())
	}
	b.dispatchMutation(nil, func(view.Services) error {
		b.applyUpdatedItem(b.binding, service.Item{ID: 1, Title: "Review accepted"})
		return nil
	}, func(error) { callbacks++ }, func() boardChange {
		delete(b.accepting, 1)
		return boardChange{kind: "review", item: 1}
	})
	work()
	other.Frame()
	if !other.HasText("Ready") || !other.HasText("Review accepted") {
		t.Fatal(other.Texts())
	}
	if callbacks != 0 || wakes != 1 || b.reviewActionPending(1) || !b.reloadNeeded {
		t.Fatalf("callbacks=%d wakes=%d pending=%v reload=%v", callbacks, wakes, b.accepting, b.reloadNeeded)
	}
}

func TestRejectedPollReleasesSurvivingWindow(t *testing.T) {
	b := newBoardView()
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	src := service.ProjectSource{ID: "feed", Kind: service.SourceKindSentryProject, Enabled: true}
	var jobs []func()
	var wakes, calls int
	b.invalidateFn = func() { t.Fatal("polling bypassed the service queue") }
	b.services.Async = func(fn func()) bool { jobs = append(jobs, fn); return true }
	b.services.Post = func(func(*ui.Context)) bool { return false }
	b.services.Wake = func() { wakes++ }
	b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		if req.Command.Data.(*protocol.NativeModuleCall).Action != "source_poll_now" {
			t.Fatal(req.Command)
		}
		calls++
		return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"polled":1}`)}}, nil
	}
	other := ui.NewTester(func() {
		p := b.observe(ui.Current())
		ui.Text(func() string {
			p.polling.read()
			if b.sourcePolling(src.ID) {
				return "Syncing"
			}
			return "Ready"
		})
	}, 320, 180)
	defer other.Close()
	for i := range 2 {
		b.syncSource(src)
		b.syncSource(src)
		other.Frame()
		if !other.HasText("Syncing") || len(jobs) != i+1 {
			t.Fatal(other.Texts(), len(jobs))
		}
		jobs[i]()
		other.Frame()
		if !other.HasText("Ready") || wakes != i+1 || calls != i+1 {
			t.Fatal(other.Texts(), wakes, calls)
		}
	}
	b.services.Async = func(func()) bool { return false }
	b.syncSource(src)
	other.Frame()
	if b.sourcePolling(src.ID) || !other.HasText("Ready") || calls != 2 {
		t.Fatal("rejected submission left polling busy")
	}
}

func TestDeliverySettingsRejectRetiredBinding(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = protocol.NodeID{1}
	s.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		t.Fatal("stale save submitted on the replacement node")
		return protocol.Output{}, nil
	}
	b.attachSlotContext(s, nil)
	var d *deliveryChecks
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		d = checksForWindow(c)
		*d = deliveryChecks{node: s.Node, binding: b.bindingID(), project: service.Charter{Project: protocol.ProjectID{1}}, commands: "check"}
		renderDeliverySettings(c, b, s.Node)
	}, 900, 700)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	save, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_charter_save"))
	if !ok || save.Disabled {
		t.Fatal("missing save", tt.Texts())
	}
	// Hold back projection delivery to reproduce a click before the watch runs.
	listeners := b.updates
	b.updates = nil
	b.attachSlotContext(view.Services{Node: protocol.NodeID{2}}, nil)
	b.attachSlotContext(s, nil)
	b.updates = listeners
	tt.ClickAt(save.Bounds.Center())
	tt.Frame()
	if d.busy || b.reloadNeeded {
		t.Fatal("retired editor accepted the click")
	}
	b.notifyProjections(boardChange{kind: "binding"})
	tt.Frame()
	if d.project.Project != (protocol.ProjectID{}) {
		t.Fatal("retired editor stayed open")
	}
}

func TestDeliverySettingsPreserveAutonomy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing bool
		want     service.Autonomy
	}{{"existing act", true, service.AutonomyAct}, {"new project", false, service.AutonomyPropose}} {
		t.Run(tc.name, func(t *testing.T) {
			store := service.NewStore(t.TempDir())
			project := protocol.ProjectID{1}
			if tc.existing {
				if _, err := store.SaveCharter(service.Charter{Project: project, Autonomy: service.AutonomyAct}, 0); err != nil {
					t.Fatal(err)
				}
			}
			b := newTestBoardView(store)
			state := b.charterFor(project)
			var d *deliveryChecks
			cat := i18n.New(Locales)
			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				if d != checksForWindow(c) {
					d = checksForWindow(c)
					*d = deliveryChecks{project: state, node: b.getServices().Node, name: "API", commands: state.AcceptanceCommands}
				}
				renderDeliverySettings(c, b, b.getServices().Node)
			}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleTextField, "Delivery check commands"); !ok {
				t.Fatal("missing project delivery checks")
			}
			d.commands = "go test ./..."
			d.validity.bump()
			tt.Frame()
			save, ok := tt.AccessByRole(ui.RoleButton, "Save")
			if !ok {
				t.Fatal("save button missing")
			}
			tt.ClickAt(save.Bounds.Center())
			tt.Frame()
			if _, assigned, err := store.ReadCharter(project); err != nil || assigned != tc.existing {
				t.Fatalf("delivery checks changed project ownership: %v %v", assigned, err)
			}
			got, ok, err := store.ReadProjectSettings(project)
			if err != nil || !ok || got.Autonomy != tc.want || got.AcceptanceCommands != "go test ./..." {
				t.Fatalf("saved project=%+v found=%v err=%v", got, ok, err)
			}
		})
	}
}

func TestBoardPollFailureRespectsIntervalAndExplicitReload(t *testing.T) {
	b := newBoardView()
	b.pollInterval = time.Hour
	services := storeBackedTestServices(service.NewStore(t.TempDir()))
	attempts := 0
	services.Async = func(fn func()) bool {
		attempts++
		if attempts == 2 {
			return false
		}
		fn()
		return true
	}
	execute := services.Execute
	services.Execute = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
		if attempts == 1 {
			return protocol.Output{}, errors.New("unavailable")
		}
		return execute(ctx, req)
	}
	b.attachSlotContext(services, nil)
	for attempt := 1; attempt <= 3; attempt++ {
		if attempt > 1 {
			b.forceReload()
		}
		b.snapshot()
		b.snapshot()
		if attempts != attempt || b.fetching {
			t.Fatalf("attempt %d: scheduled %d jobs, fetching=%t", attempt, attempts, b.fetching)
		}
	}
}

func TestTaskRecordsRetryCacheAndRefresh(t *testing.T) {
	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{Title: "Review", Owner: "role:demo"})
	if err != nil {
		t.Fatal(err)
	}
	b, router := boardViewFor(store)
	_ = b.snapshot()
	b.pollInterval = time.Hour
	var jobs []func()
	var posts []func(*ui.Context)
	var calls, invalidations int
	var reply string
	b.attachSlotContext(view.Services{
		Async: func(fn func()) bool {
			// Run command_center_list polls synchronously; queue board_history jobs for the test assertions.
			jobs = append(jobs, fn)
			return true
		},
		Post:    func(fn func(*ui.Context)) bool { posts = append(posts, fn); return true },
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
		Execute: func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
			call, ok := req.Command.Data.(*protocol.NativeModuleCall)
			if ok && call.Action == "command_center_list" {
				return storeBackedTestServices(store).Execute(ctx, req)
			}
			calls++
			var in struct{ Item uint64 }
			if !ok || call.Action != "board_history" || json.Unmarshal(call.Input, &in) != nil || in.Item != item.ID {
				t.Fatalf("unexpected history request: %+v", req.Command)
			}
			if reply == "" {
				return protocol.Output{}, errors.New("unavailable")
			}
			return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(reply)}}, nil
		},
	}, func() { invalidations++ })
	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetailPanel(c, b, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	const retry = "Retry loading activity"
	runJob := func() {
		t.Helper()
		if len(jobs) != 1 {
			t.Fatalf("queued jobs = %d, want 1", len(jobs))
		}
		fn := jobs[0]
		jobs = nil
		fn()
	}
	tt.Frame()
	tt.Frame()
	runJob() // transient error
	if len(posts) != 1 || invalidations != 0 {
		t.Fatalf("worker did not post error to UI: posts=%d invalidations=%d", len(posts), invalidations)
	}
	posts[0](nil)
	posts = nil
	for range 10 {
		tt.Frame()
	}
	if calls != 1 || len(jobs) != 0 || len(posts) != 0 || invalidations != 1 {
		t.Fatalf("error triggered a render loop: calls=%d jobs=%d posts=%d invalidations=%d", calls, len(jobs), len(posts), invalidations)
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, retry)
	if !ok {
		t.Fatal("retry button missing after failure")
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	reply = `{"records":[]}`
	runJob()
	posts[0](nil)
	posts = nil
	for range 3 {
		tt.Frame()
		if _, visible := tt.AccessByRole(ui.RoleButton, retry); visible || len(jobs) != 0 {
			t.Fatalf("successful empty result was not cached: retry=%v jobs=%d", visible, len(jobs))
		}
	}
	syncBoard := func() {
		before := invalidations
		b.fetchCommandCenterStateAsync(storeBackedTestServices(store), b.rpcVersion, b.binding)
		invalidations = before
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	syncBoard()
	tt.Frame()
	reply = `{"records":[{"text":"older"}]}`
	runJob() // defer publishing until the next snapshot and fetch complete
	if _, err := store.Move(item.ID, item.Revision, service.InReview); err != nil {
		t.Fatal(err)
	}
	syncBoard()
	tt.Frame()
	reply = `{"records":[{"text":"latest"}]}`
	runJob()
	if len(posts) != 2 {
		t.Fatalf("queued responses = %d, want 2", len(posts))
	}
	posts[1](nil)
	posts[0](nil)
	tt.Frame()
	if got, failed := b.taskRecords(item.ID); failed || len(got) != 1 || got[0].Text != "latest" || calls != 4 || invalidations != 4 || len(jobs) != 0 {
		t.Fatalf("stale reply or refetch: records=%v calls=%d invalidations=%d jobs=%d", got, calls, invalidations, len(jobs))
	}
}

func TestTaskRecordsRejectedDispatch(t *testing.T) {
	for _, reject := range []string{"async", "post"} {
		t.Run(reject, func(t *testing.T) {
			b := newTestBoardView(service.NewStore(t.TempDir()))
			var jobs, calls, posts, wakes, invalidations int
			var worker func()
			b.attachSlotContext(view.Services{
				Async:   func(fn func()) bool { jobs++; worker = fn; return reject != "async" },
				Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
				Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
					calls++
					return protocol.Output{}, errors.New("offline")
				},
				Post: func(func(*ui.Context)) bool { posts++; return false },
				Wake: func() { wakes++ },
			}, func() { invalidations++ })
			b.taskRecords(1)
			if reject == "post" {
				worker()
			}
			for range 10 {
				if _, failed := b.taskRecords(1); !failed {
					t.Fatal("dispatch rejection was not cached")
				}
			}
			if jobs != 1 || (reject == "async" && (calls != 0 || posts != 0 || invalidations != 1 || wakes != 0)) || (reject == "post" && (calls != 1 || posts != 1 || invalidations != 0 || wakes != 1)) {
				t.Fatalf("reject %s: jobs=%d calls=%d posts=%d invalidations=%d wakes=%d", reject, jobs, calls, posts, invalidations, wakes)
			}
		})
	}
}
