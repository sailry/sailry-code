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
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestEditorCompletionUsesInitiatingWindow(t *testing.T) {
	for _, tc := range []struct{ action, button string }{
		{"source_save", "tasks_charter_save"},
		{"triage_promote", "tasks_queue_create"},
		{"delivery_checks_save", "tasks_charter_save"},
		{"card_answer", "tasks_ask_confirm"},
		{"card_cancel", "tasks_menu_cancel"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			b := newBoardView()
			b.pollInterval, b.fetching, b.sourceAccountsLoaded = 0, true, true
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			b.services.Node = protocol.NodeID{1}
			var jobs []func()
			var calls, posts, wakes int
			b.services.Async = func(job func()) bool { jobs = append(jobs, job); return true }
			b.services.Post = func(func(*ui.Context)) bool { posts++; return false }
			b.services.Wake = func() { wakes++ }
			b.invalidateFn = func() { t.Fatal("editor ran a rejected service refresh") }
			b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				if action := req.Command.Data.(*protocol.NativeModuleCall).Action; action != tc.action {
					t.Fatalf("unexpected action %q", action)
				}
				calls++
				if calls == 1 {
					return protocol.Output{}, errors.New("temporary failure")
				}
				raw := `{"id":7,"revision":2}`
				switch tc.action {
				case "source_save":
					raw = `{"id":"feed"}`
				case "delivery_checks_save":
					raw = `{}`
				case "triage_promote":
					raw = `{"dispatch_failed":0}`
				}
				return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(raw)}}, nil
			}
			cat := i18n.New(Locales)
			var busy, closed func() bool
			project := protocol.ProjectID{1}
			item := service.Item{ID: 7, Revision: 1, Project: project, Status: service.InProgress}
			b.state.Items = []service.Item{item}
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				w := mountTaskWindow(c)
				switch tc.action {
				case "source_save":
					d := &w.sources
					*d = sourcesDialogState{open: true, sourceID: "feed", kind: service.SourceKindSentryProject, target: "org/app", contact: "role:test", mode: service.SourceCollect, accountKey: (protocol.ConnectorAccountID{1}).String()}
					busy, closed = func() bool { return d.busy }, func() bool { return !d.open }
					renderSourcesDialog(c, b)
				case "triage_promote":
					d := &w.promotion
					issue := service.TriageItem{ID: 1, Project: project, Title: "Test issue"}
					*d = promotion{open: true, item: issue, items: []service.TriageItem{issue}, title: issue.Title, owner: "role:test", selected: []protocol.ProjectID{project}}
					busy, closed = func() bool { return d.busy }, func() bool { return !d.open }
					renderPromotion(c, b)
				case "delivery_checks_save":
					d := &w.checks
					*d = deliveryChecks{node: b.services.Node, project: service.Charter{Project: project}, name: "API", commands: "check"}
					busy, closed = func() bool { return d.busy }, func() bool { return d.project.Project == (protocol.ProjectID{}) }
					renderDeliverySettings(c, b, d.node)
				default:
					st := newAskSelection()
					st.selected = ui.NewSignal(0)
					busy = func() bool { return st.submitting.Peek() || st.cancelling.Peek() }
					closed = func() bool { return b.state.Items[0].Revision == 2 }
					renderTaskAskOptions(c, st, b, item, []string{"Yes"}, nil, true)
				}
			}, 900, 900)
			defer tt.Close()
			tt.SetLocale("en")
			for i := range 2 {
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				button, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", tc.button))
				if !ok || button.Disabled || button.Offscreen {
					t.Fatalf("attempt %d: action unavailable: %v", i, tt.Texts())
				}
				tt.ClickAt(button.Bounds.Center())
				tt.Frame()
				if len(jobs) != i+1 || !busy() {
					t.Fatalf("action not pending: jobs=%d busy=%t %v", len(jobs), busy(), tt.Texts())
				}
				jobs[i]()
				if !busy() {
					t.Fatal("worker changed editor directly")
				}
				tt.Frame()
				if busy() || closed() != (i == 1) || !b.reloadNeeded || posts != i+1 || wakes != i+1 || calls != i+1 {
					t.Fatalf("attempt %d: busy=%t closed=%t reload=%t posts=%d wakes=%d calls=%d %v", i, busy(), closed(), b.reloadNeeded, posts, wakes, calls, tt.Texts())
				}
				b.reloadNeeded = false
			}
		})
	}
}

func TestEditorRefreshRunsOnlyOnServiceQueue(t *testing.T) {
	for _, mode := range []string{"open", "closed", "switched", "synchronous", "missing"} {
		t.Run(mode, func(t *testing.T) {
			b := newBoardView()
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			b.services.Node = protocol.NodeID{1}
			var owner *ui.Context
			tt := ui.NewTester(func() { owner = ui.Current() }, 320, 160)
			defer tt.Close()
			var posts []func(*ui.Context)
			var refreshes, callbacks, wakes int
			b.services.Post = func(post func(*ui.Context)) bool { posts = append(posts, post); return true }
			if mode == "missing" {
				b.services.Post = nil
			}
			if mode == "synchronous" {
				b.services.Async = nil
			}
			b.services.Wake = func() { wakes++ }
			b.invalidateFn = func() { refreshes++ }
			b.runAsyncMutation(owner, func(view.Services) error { return nil }, func(error) { callbacks++ })
			if !b.reloadNeeded || refreshes != 0 || mode != "synchronous" && callbacks != 0 {
				t.Fatalf("premature UI delivery: reload=%v refreshes=%d callbacks=%d", b.reloadNeeded, refreshes, callbacks)
			}
			if mode == "switched" {
				s, inv := b.services, b.invalidateFn
				b.attachSlotContext(view.Services{Node: protocol.NodeID{2}}, nil)
				b.attachSlotContext(s, inv)
			}
			wantCallbacks := 1
			if mode == "closed" {
				tt.Close()
				wantCallbacks = 0
			} else {
				tt.Frame()
				if mode == "switched" {
					wantCallbacks = 0
				}
			}
			if callbacks != wantCallbacks || refreshes != 0 {
				t.Fatalf("owner queue: callbacks=%d refreshes=%d", callbacks, refreshes)
			}
			if mode == "missing" {
				if wakes != 1 {
					t.Fatalf("missing service queue: wakes=%d", wakes)
				}
				return
			}
			if wakes != 0 || len(posts) != 1 {
				t.Fatalf("service queue: posts=%d wakes=%d", len(posts), wakes)
			}
			posts[0](nil)
			wantRefreshes := 1
			if mode == "switched" {
				wantRefreshes = 0
			}
			if refreshes != wantRefreshes || callbacks != wantCallbacks {
				t.Fatalf("service queue: callbacks=%d refreshes=%d", callbacks, refreshes)
			}
		})
	}
}

func TestEditorOwnerRetirementAndRejectedSubmission(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	b.services.Node = protocol.NodeID{1}
	var work func()
	b.services.Async = func(func()) bool { return false }
	var owner *ui.Context
	tt := ui.NewTester(func() { owner = ui.Current(); b.observe(owner) }, 320, 160)
	defer tt.Close()
	var completed, calls int
	start := func() {
		b.runAsyncMutation(owner, func(view.Services) error { calls++; return nil }, func(err error) {
			if err == nil {
				t.Fatal("retired callback ran")
			}
			completed++
		})
	}
	start()
	if completed != 1 || calls != 0 {
		t.Fatal("rejection did not immediately release editor")
	}
	b.services.Async = func(fn func()) bool { work = fn; return true }
	start()
	s := b.services
	b.attachSlotContext(view.Services{Node: protocol.NodeID{2}}, nil)
	b.attachSlotContext(s, nil)
	work()
	tt.Frame()
	if calls != 0 || completed != 1 || b.reloadNeeded {
		t.Fatal("old binding reached the new board")
	}
	other := ui.NewTester(func() {
		p := b.observe(ui.Current())
		ui.Text(func() string {
			if p.data.read() > 0 {
				return "Updated"
			}
			return "Waiting"
		})
	}, 320, 160)
	defer other.Close()
	var refresh func(*ui.Context)
	b.services.Post = func(post func(*ui.Context)) bool { refresh = post; return true }
	var refreshed int
	b.invalidateFn = func() { refreshed++ }
	start()
	tt.Close()
	work()
	other.Frame()
	if calls != 1 || completed != 1 || !b.reloadNeeded || !other.HasText("Updated") || refresh == nil || refreshed != 0 {
		t.Fatal("missing refresh after owner close", other.Texts())
	}
	refresh(nil)
	if refreshed != 1 || completed != 1 {
		t.Fatalf("service refresh after owner close: refreshed=%d completed=%d", refreshed, completed)
	}
}
