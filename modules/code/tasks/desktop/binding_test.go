package desktop

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBoardServiceBinding(t *testing.T) {
	a, z := protocol.NodeID{1}, protocol.NodeID{2}
	b := newBoardView()
	b.pollInterval = time.Hour
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = a
	b.attachSlotContext(s, nil)
	partial := view.Services{OpenPanelTab: func(view.PanelTabSpec) bool { return false }}
	for _, n := range []protocol.NodeID{a, {}} {
		partial.Node = n
		b.bindTaskContact(bot.SlotContext{Node: z, CanWrite: true, Services: partial})
		got := b.getServices()
		if got.Node != a || !b.canWriteTasks() || got.Async == nil || got.Post == nil {
			t.Fatal("same profile lost RPCs")
		}
	}
	tt := ui.NewTester(func() {
		p := b.observe(ui.Current())
		ui.Text(func() string {
			p.access.read()
			if !b.canWriteTasks() {
				return "Unavailable"
			}
			return b.getServices().Node.String()
		})
	}, 520, 200)
	defer tt.Close()
	if !tt.HasText(a.String()) {
		t.Fatal(tt.Texts())
	}
	b.state.Items = []service.Item{{ID: 1, Title: "Old"}}
	b.sourceAccountsLoaded = true
	b.sourceAccounts = []connectorAccountOption{{Label: "Old"}}
	b.rpcVersion = "old"
	b.records[1] = &taskRecordCache{loaded: true}
	b.polling = map[string]bool{"feed": true}
	partial.Node = z
	b.attachSlotContext(partial, nil)
	tt.Frame()
	got := b.getServices()
	if got.Node != z || got.Execute != nil || got.Prepare != nil || got.Async != nil || got.Post != nil || b.canWriteTasks() || !tt.HasText("Unavailable") {
		t.Fatal("partial profile inherited old RPCs", tt.Texts())
	}
	if len(b.snapshot().Items) != 0 || len(b.connectorAccounts(false)) != 0 || b.sourceAccountsLoaded || b.rpcVersion != "" || b.sourcePolling("feed") || len(b.records) != 0 {
		t.Fatal("old profile cached")
	}
	s.Node = z
	b.attachSlotContext(s, nil)
	tt.Frame()
	if !tt.HasText(z.String()) {
		t.Fatal(tt.Texts())
	}
	s.Node = a
	b.attachSlotContext(s, nil)
	tt.Frame()
	if !tt.HasText(a.String()) {
		t.Fatal("writable to writable switch not published", tt.Texts())
	}
}

func TestBoardLateServiceResults(t *testing.T) {
	for _, action := range []string{"command_center_list", "card_accept", "source_accounts"} {
		for _, stage := range []string{"queued", "executing", "posted"} {
			t.Run(action+"/"+stage, func(t *testing.T) {
				b := newBoardView()
				var job func()
				var post func(*ui.Context)
				var calls int
				s := storeBackedTestServices(service.NewStore(t.TempDir()))
				s.Node = protocol.NodeID{1}
				s.Async = func(f func()) bool { job = f; return true }
				s.Post = func(f func(*ui.Context)) bool { post = f; return true }
				switchProfile := func() {
					b.attachSlotContext(view.Services{Node: protocol.NodeID{2}}, nil)
					b.attachSlotContext(s, func() { t.Fatal("retired service invalidated new profile") })
					b.state.Items = []service.Item{{ID: 1, Title: "New"}}
					b.rpcVersion = "new"
					b.fetching = true
					b.sourceAccountsBusy = true
					b.sourceAccounts = []connectorAccountOption{{Label: "New"}}
					b.accepting = map[uint64]bool{1: true}
				}
				s.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
					call := req.Command.Data.(*protocol.NativeModuleCall)
					if call.Action != action {
						t.Fatal(call.Action)
					}
					calls++
					if stage == "executing" {
						switchProfile()
					}
					raw := map[string]string{"command_center_list": `{"version":"old","items":[{"id":1,"title":"Old"}]}`, "card_accept": `{"id":1,"title":"Old"}`, "source_accounts": `{"accounts":[{"label":"Old"}]}`}[action]
					return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(raw)}}, nil
				}
				b.attachSlotContext(s, nil)
				switch action {
				case "command_center_list":
					b.snapshot()
				case "card_accept":
					b.acceptTask(service.Item{ID: 1, Revision: 1})
				case "source_accounts":
					b.connectorAccounts(false)
				}
				if job == nil {
					t.Fatal("missing job")
				}
				if stage == "queued" {
					switchProfile()
				}
				job()
				if stage == "posted" {
					if post == nil {
						t.Fatal("missing delivery")
					}
					switchProfile()
				}
				if post != nil {
					post(nil)
				}
				wantCalls := 1
				if stage == "queued" {
					wantCalls = 0
				}
				if calls != wantCalls || !b.fetching || b.rpcVersion != "new" || len(b.state.Items) != 1 || b.state.Items[0].Title != "New" || !b.reviewActionPending(1) || !b.sourceAccountsBusy || b.sourceAccounts[0].Label != "New" || b.reloadNeeded {
					t.Fatal("stale result changed new service", calls, b.state.Items, b.rpcVersion)
				}
			})
		}
	}
}

func TestReportsRetireOnServiceSwitch(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	var jobs []func()
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = protocol.NodeID{1}
	s.Async = func(f func()) bool { jobs = append(jobs, f); return true }
	s.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"plans":[{"id":"daily","name":"Old"}]}`)}}, nil
	}
	b.attachSlotContext(s, nil)
	v := intakeWindow{b: b, tab: plansTab}
	tt := ui.NewTester(func() {
		c := ui.Current()
		v.watchReports(c)
		ui.Text(func() string {
			v.reports.rowsChanged.read()
			if len(v.reports.plans) == 0 {
				return "Waiting"
			}
			return v.reports.plans[0].title
		})
	}, 480, 300)
	defer tt.Close()
	jobs[0]()
	tt.Frame()
	if !tt.HasText("Old") {
		t.Fatal(tt.Texts())
	}
	v.openReport(*v.reports.plans[0].plan, false)
	s.Node = protocol.NodeID{2}
	s.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"plans":[{"id":"daily","name":"New"}]}`)}}, nil
	}
	b.attachSlotContext(s, nil)
	tt.Frame()
	if !tt.HasText("Waiting") || v.reports.editor != nil || len(jobs) != 2 {
		t.Fatal(tt.Texts(), len(jobs))
	}
	jobs[1]()
	tt.Frame()
	if !tt.HasText("New") {
		t.Fatal(tt.Texts())
	}
}

func TestAskCardMessageNode(t *testing.T) {
	local, remote, other := protocol.NodeID{1}, protocol.NodeID{2}, protocol.NodeID{3}
	for _, tc := range []struct {
		name                      string
		origin, executor, message protocol.NodeID
		allowed                   bool
	}{
		{"local", local, local, local, true}, {"profile desk", remote, remote, local, true}, {"remote contact", remote, local, remote, true}, {"remote executor", local, remote, remote, true}, {"unrelated", local, remote, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, r := boardViewFor(nil)
			b.fetching = true
			item := service.Item{ID: 1, Revision: 2, Project: protocol.ProjectID{4}, Node: tc.origin, ExecutionNode: tc.executor, Assignment: protocol.SessionID{5}, Status: service.InProgress, NeedsInput: "Choose"}
			b.state.Items = []service.Item{item}
			calls := 0
			s := storeBackedTestServices(service.NewStore(t.TempDir()))
			s.Node = local
			s.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				call := req.Command.Data.(*protocol.NativeModuleCall)
				var payload struct {
					Answer         string
					Item, Revision uint64
				}
				want := item.Project
				if tc.origin != tc.executor {
					want = protocol.ProjectID{}
				}
				if call.Action != "card_answer" || call.ProjectID != want || json.Unmarshal(call.Input, &payload) != nil || payload.Answer != "Yes" || payload.Item != 1 || payload.Revision != 2 {
					t.Fatal(call)
				}
				calls++
				return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"id":1,"revision":3}`)}}, nil
			}
			b.bindTaskContact(bot.SlotContext{Node: tc.origin, Services: s, CanWrite: true})
			cat := i18n.New(Locales)
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				renderTaskAskBlock(c, b, r, tc.message, `{"item":1,"revision":2,"question":"Choose","options":["Yes"]}`)
			}, 640, 420)
			defer tt.Close()
			tt.SetLocale("en")
			tt.Frame()
			if !tc.allowed {
				if _, ok := tt.AccessByRole(ui.RoleButton, "Yes"); ok || calls != 0 {
					t.Fatal("foreign item offered answer")
				}
				return
			}
			for _, label := range []string{"Yes", "Confirm"} {
				button, ok := tt.AccessByRole(ui.RoleButton, label)
				if !ok || button.Disabled {
					t.Fatal(tt.Texts())
				}
				tt.ClickAt(button.Bounds.Center())
				tt.Frame()
			}
			if calls != 1 || b.state.Items[0].Revision != 3 {
				t.Fatal("answer not applied", calls, tt.Texts())
			}
		})
	}
}

func TestSwitchFromReadOnlyResetsAccess(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = protocol.NodeID{1}
	b.bindTaskContact(bot.SlotContext{Node: s.Node, Services: s, CanWrite: false})
	if b.canWriteTasks() {
		t.Fatal("expected read-only binding")
	}
	s.Node = protocol.NodeID{2}
	b.attachSlotContext(s, nil)
	if !b.canWriteTasks() {
		t.Fatal("expected writable binding after switching profiles")
	}
}

func TestIntakeDialogsCloseOnBindingSwitch(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = protocol.NodeID{1}
	b.attachSlotContext(s, nil)
	v := intakeWindow{b: b, tab: pendingTab, folded: map[string]bool{}}
	src := service.ProjectSource{ID: "src-1", Name: "Feed"}
	cat := i18n.New(Locales)
	var win *taskWindow
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		win = mountTaskWindow(c)
		v.render(c)
	}, 960, 720)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	win.sources = sourcesDialogState{open: true, busy: true, kind: service.SourceKindGitHubRepo, target: "org/repo"}
	win.sourceEditor.bump()
	win.promotion = promotion{open: true, busy: true, title: "Issue"}
	win.promoteEditor.bump()
	v.deleting = &src
	v.deleteChanged.bump()
	v.selection.dismiss = []service.TriageItem{{ID: 1}}
	v.dismissChanged.bump()
	v.modal = 42
	v.modalChanged.bump()
	tt.Frame()
	if reads := tt.Untracked(); len(reads) != 0 {
		t.Fatalf("untracked dialog bindings: %v", reads)
	}
	s.Node = protocol.NodeID{2}
	b.attachSlotContext(s, nil)
	tt.Frame()
	if win.sources.open || win.sources.busy || win.promotion.open || win.promotion.busy || v.deleting != nil || len(v.selection.dismiss) != 0 || v.modal != 0 {
		t.Fatalf("stale intake modal survived profile switch: src=%+v promo=%+v del=%v dismiss=%d modal=%d", win.sources, win.promotion, v.deleting, len(v.selection.dismiss), v.modal)
	}
}

func TestReportSwitchDailyToIntervalNoRenderWrite(t *testing.T) {
	b := newBoardView()
	b.pollInterval = 0
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Node = protocol.NodeID{1}
	b.attachSlotContext(s, nil)
	v := intakeWindow{b: b, tab: plansTab, folded: map[string]bool{}}
	v.openReport(service.ReportPlan{ID: "daily", Name: "Daily", Frequency: "daily", Hours: 0}, false)
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		v.reportDialog(c)
	}, 720, 720)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleRadio, cat.In("en", "tasks_plan_interval"))
	if !ok {
		btn, ok = tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_plan_interval"))
	}
	if !ok {
		t.Fatalf("missing interval toggle in %v", tt.Texts())
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if v.reports.editor.draft.Frequency != "interval" || v.reports.editor.draft.Hours != 1 {
		t.Fatalf("unexpected draft after switching to interval: %+v", v.reports.editor.draft)
	}
	if len(tt.OwnedWrites())+len(tt.Untracked())+len(tt.StaticEffects())+len(tt.DisposedMemos()) != 0 {
		t.Fatalf("unexpected diagnostics: owned=%v untracked=%v static=%v disposed=%v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects(), tt.DisposedMemos())
	}
}

func TestIntakeConfirmReadOnlyReplyEnabled(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.pollInterval = 0
	b.fetching = true
	b.readOnly = true
	filled := ""
	b.fillContactPrompt = func(_ protocol.NodeID, _, draft string) bool { filled = draft; return true }
	b.activeContactKey = "role:lead"
	now := time.Now().UnixMilli()
	item := service.Item{ID: 7, Revision: 1, Title: "Needs reply", Status: service.InReview, OwnerAction: service.OwnerActionReply, UpdatedAt: now}
	b.state.Items = []service.Item{item}
	b.state.Inbox = []service.InboxItem{{ID: 1, Title: "Needs reply", Item: 7, Kind: service.InboxReview, State: service.InboxOpen, CreatedAt: now}}
	v := intakeWindow{b: b, tab: confirmTab, folded: map[string]bool{}}
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() { v.render(c) })
			ui.Column().Key("details").Style(style.Width(400), style.Height(style.Fill)).Children(func() { v.details(c) })
		})
	}, 1280, 900)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_menu_reply"))
	if !ok || btn.Disabled {
		t.Fatalf("expected enabled Reply button for read-only intake review, got ok=%v disabled=%v texts=%v", ok, btn.Disabled, tt.Texts())
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if filled == "" {
		t.Fatal("clicking Reply did not trigger contact prompt")
	}
}
