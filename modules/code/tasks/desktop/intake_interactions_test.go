package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestFeedbackListSelection(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	b.fetching = true
	b.services.Async = nil
	pid := protocol.ProjectID{1}
	now := time.Now().UnixMilli()
	for i := range 405 {
		b.state.TriageItems = append(b.state.TriageItems, service.TriageItem{ID: uint64(i + 1), Title: fmt.Sprintf("Alert %03d", i), Project: pid, Status: service.TriageOpen, UpdatedAt: now})
	}
	v := intakeWindow{b: b, tab: pendingTab, folded: map[string]bool{}}
	cat := i18n.New(Locales)
	var dialog *promotion
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Key("list").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() { v.render(c) })
			ui.Column().Key("details").Style(style.Width(320), style.Height(style.Fill)).Children(func() { v.details(c) })
		})
		dialog = promotionOf(c)
	}, 1240, 750)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
	frame()
	idle := len(tt.Remakes())
	for range 3 {
		b.invalidate()
		tt.Frame()
	}
	for _, r := range tt.Remakes()[idle:] {
		if r.Remade() && strings.Contains(r.At, "/tasks/desktop/") {
			t.Errorf("unchanged board replaced UI: %+v", r)
		}
	}
	start := len(tt.Remakes())
	tt.Resize(1241, 750)
	v.selectionChanged.bump()
	frame()
	for _, r := range tt.Remakes()[start:] {
		if strings.Contains(r.At, "/intake_list.go:") && r.Retired != 0 {
			t.Fatalf("unchanged intake rows replaced: %+v", r)
		}
	}
	pick := func(i int, mods ui.Modifiers, n int) {
		t.Helper()
		tt.HoldModifiers(mods)
		if err := tt.Click(fmt.Sprintf("Alert %03d", i)); err != nil {
			t.Fatal(err)
		}
		tt.HoldModifiers(0)
		frame()
		if got := len(v.selectedFeedback()); got != n {
			t.Fatalf("row %d mods %d: selected %d, want %d", i, mods, got, n)
		}
	}
	pick(1, 0, 1)
	pick(4, ui.Shift, 4)
	pick(2, ui.Super, 3)
	pick(2, ui.Ctrl, 4)
	copyIDs := func(title, want string) {
		t.Helper()
		if err := tt.RightClick(title); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(cat.In("en", "tasks_inbox_copy_id")); err != nil {
			t.Fatal(err)
		}
		frame()
		if got := tt.Clipboard(); got != want {
			t.Fatalf("copied %q, want %q", got, want)
		}
	}
	copyIDs("Alert 002", "triage/2\ntriage/3\ntriage/4\ntriage/5")
	if err := tt.RightClick("Alert 002"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(cat.In("en", "tasks_feedback_convert_many", "count", 4)); err != nil {
		t.Fatal(err)
	}
	frame()
	if !dialog.open || len(dialog.items) != 4 || dialog.link {
		t.Fatalf("wrong menu target: %d items", len(dialog.items))
	}
	tt.Key(0, ui.KeyEscape)
	frame()
	tt.Key(ui.Cmd, ui.KeyA)
	frame()
	if n := len(v.selectedFeedback()); n != 405 {
		t.Fatalf("select all covered %d rows", n)
	}
	tt.Key(0, ui.KeyEscape)
	frame()
	if len(v.selectedFeedback()) != 1 {
		t.Fatal("Escape did not leave the active row")
	}
	pick(1, 0, 1)
	pick(3, ui.Shift, 3)
	before := len(tt.OwnedWrites())
	copyIDs("Alert 005", "triage/6")
	if writes := tt.OwnedWrites()[before:]; len(writes) != 0 {
		t.Fatalf("context-menu selection wrote signals during render: %v", writes)
	}
	if v.selected != "triage/6" || len(v.selectedFeedback()) != 1 {
		t.Fatal("context menu did not select the single target")
	}
	if err := tt.RightClick("Alert 005"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(cat.In("en", "tasks_queue_link")); err != nil {
		t.Fatal(err)
	}
	frame()
	if !dialog.open || !dialog.link || dialog.item.ID != 6 || len(dialog.items) != 1 {
		t.Fatal("right click did not retarget the selection")
	}
	tt.Key(0, ui.KeyEscape)
	frame()
	v.query = "Alert 00"
	v.filters.bump()
	frame()
	tt.Key(ui.Ctrl, ui.KeyA)
	frame()
	if len(v.selectedFeedback()) != 10 {
		t.Fatalf("filtered selection %d", len(v.selectedFeedback()))
	}
	if err := tt.RightClick("Alert 002"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem(cat.In("en", "tasks_feedback_ignore_many", "count", 10)); err != nil {
		t.Fatal(err)
	}
	frame()
	if len(v.selection.dismiss) != 10 || v.selection.busy {
		t.Fatal("bulk dismiss must wait for confirmation")
	}
	tt.Key(0, ui.KeyEscape)
	frame()
	if len(v.selection.dismiss) != 0 || len(v.selectedFeedback()) != 10 {
		t.Fatal("cancel should keep the selection")
	}
	v.folded[dayKey(now)] = true
	v.groupsDirty = true
	v.foldChanged.bump()
	frame()
	if len(v.selectedFeedback()) != 0 {
		t.Fatal("collapsed items selected")
	}
}

func TestInboxOpeningAfterDelayedReadAndRejectedPost(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprint(explicit), func(t *testing.T) {
			b, _ := boardViewFor(nil)
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			var work func()
			b.services.Async = func(f func()) bool { work = f; return true }
			b.services.Post = func(func(*ui.Context)) bool { return false }
			b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				if req.Command.Data.(*protocol.NativeModuleCall).Action != "command_center_list" {
					t.Fatal(req.Command)
				}
				raw, err := json.Marshal(commandCenterRPCResponse{Version: "first", Inbox: []service.InboxItem{
					{ID: 7, Title: "Delayed review", Kind: service.InboxReview, State: service.InboxOpen, CreatedAt: time.Now().UnixMilli()},
				}})
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
			}
			v := intakeWindow{b: b, tab: pendingTab, opening: true, folded: map[string]bool{}}
			cat := i18n.New(Locales)
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Light)
				v.render(c)
			}, 900, 620)
			defer tt.Close()
			tt.SetLocale("en")
			if work == nil || !v.opening {
				t.Fatal("initial request not pending")
			}
			if explicit {
				if err := tt.Click(cat.In("en", processedTab)); err != nil {
					t.Fatal(err)
				}
			}
			work()
			tt.Frame()
			if explicit && (v.tab != processedTab || tt.HasText("Delayed review")) {
				t.Fatal("late read replaced explicit tab")
			}
			if explicit {
				if err := tt.Click(cat.In("en", confirmTab)); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if v.tab != confirmTab || v.opening || !tt.HasText("Delayed review") {
				t.Fatalf("tab=%s rows=%v", v.tab, tt.Texts())
			}
			if writes := tt.OwnedWrites(); len(writes) != 0 {
				t.Fatalf("opening wrote during render: %v", writes)
			}
		})
	}
}

func TestReportsDeliveredToOwningWindow(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.fetching = true
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	var jobs []func()
	var failure error
	b.services.Async = func(f func()) bool { jobs = append(jobs, f); return true }
	b.services.Post = func(func(*ui.Context)) bool { return false }
	b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		if req.Command.Data.(*protocol.NativeModuleCall).Action != "project_reports" {
			t.Fatal(req.Command)
		}
		if failure != nil {
			return protocol.Output{}, failure
		}
		raw, err := json.Marshal(service.ProjectReports{Plans: []service.ReportPlan{{ID: "daily", Name: "Daily report"}}})
		return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
	}
	v := intakeWindow{b: b, tab: plansTab, folded: map[string]bool{}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, i18n.New(Locales))
		theme.Apply(c, "", theme.Light)
		v.render(c)
	}, 900, 620)
	defer tt.Close()
	if len(jobs) != 1 || !v.reports.loading {
		t.Fatalf("requests=%d", len(jobs))
	}
	jobs[0]()
	tt.Frame()
	if v.reports.loading || !tt.HasText("Daily report") {
		t.Fatal(tt.Texts())
	}
	tt.Frame()
	poll := func() {
		t.Helper()
		n := len(jobs)
		v.reports.updated = time.Now().Add(-time.Minute)
		tt.Advance(16 * time.Second)
		if len(jobs) != n+1 {
			t.Fatalf("expected one report poll, got %d", len(jobs)-n)
		}
		jobs[n]()
		tt.Frame()
	}
	before := len(tt.Remakes())
	poll()
	if v.reports.loading || !tt.HasText("Daily report") {
		t.Fatal("report poll did not settle")
	}
	b.invalidate()
	tt.Frame()
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "/tasks/desktop/") {
			t.Fatalf("identical report poll replaced UI: %+v", r)
		}
	}
	failure = fmt.Errorf("report service offline")
	poll()
	if v.reports.problem == "" || !tt.HasText("Daily report") {
		t.Fatal("poll error missing or cached report lost")
	}
	before = len(tt.Remakes())
	poll()
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "/tasks/desktop/") {
			t.Fatalf("identical poll error replaced UI: %+v", r)
		}
	}
	failure = nil
	poll()
	if v.reports.problem != "" || !tt.HasText("Daily report") {
		t.Fatal("report did not recover")
	}
}

func TestReportReadRetiresWithPane(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	var jobs []func()
	var reads int
	b.services.Async = func(f func()) bool { jobs = append(jobs, f); return true }
	b.services.Execute = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
		reads++
		raw, err := json.Marshal(service.ProjectReports{Plans: []service.ReportPlan{{ID: "daily", Name: fmt.Sprintf("Report %d", reads)}}})
		return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
	}
	v := intakeWindow{b: b, tab: plansTab}
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		c := ui.Current()
		ui.Show(visible, func() { v.watchReports(c) })
		ui.Text(func() string {
			v.reports.rowsChanged.read()
			if len(v.reports.plans) == 0 {
				return "Empty"
			}
			return v.reports.plans[0].title
		})
	}, 400, 300)
	defer tt.Close()
	jobs[0]()
	visible.Set(false)
	visible.Set(true)
	tt.Frame()
	if !tt.HasText("Empty") || len(jobs) != 2 || !v.reports.loading {
		t.Fatal("stale queued result", tt.Texts(), len(jobs))
	}
	visible.Set(false)
	visible.Set(true)
	if len(jobs) != 3 {
		t.Fatal(len(jobs))
	}
	jobs[2]()
	jobs[1]()
	tt.Frame()
	if reads != 2 || !tt.HasText("Report 2") || v.reports.loading {
		t.Fatal("retired request ran", reads, tt.Texts())
	}
}

func TestInboxCopyLinkedIDs(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	b.fetching = true
	b.services.Async = nil
	now := time.Now().UnixMilli()
	b.state.Items = []service.Item{{ID: 51}, {ID: 29}}
	b.state.Inbox = []service.InboxItem{{ID: 7, Title: "Review request", Item: 51, Kind: service.InboxReview, State: service.InboxOpen, CreatedAt: now}}
	b.state.TriageItems = []service.TriageItem{{ID: 7, Title: "Linked issue", Status: service.TriagePromoted, CardID: 29, CardIDs: []uint64{29, 51}, UpdatedAt: now}}
	v := intakeWindow{b: b, tab: confirmTab, folded: map[string]bool{}}
	cat := i18n.New(Locales)
	var toast string
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		v.render(c)
		ui.ToastViewportBase(func(ui.Element) {}, func(msg ui.ToastParts) { toast = msg.Title })
	}, 1024, 750)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	copyRow := func(title, action, want, message string) {
		t.Helper()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if err := tt.RightClick(title); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(cat.In("en", action)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if tt.Clipboard() != want || toast != cat.In("en", message) {
			t.Fatalf("%s: clipboard %q, toast %q", title, tt.Clipboard(), toast)
		}
	}
	copyRow("Review request", "tasks_inbox_copy_id", "notice/7", "tasks_inbox_ids_copied")
	copyRow("Review request", "tasks_menu_copy_number", "#T-51", "tasks_inbox_ids_copied")
	v.switchTab(processedTab)
	copyRow("Linked issue", "tasks_inbox_copy_id", "triage/7", "tasks_inbox_ids_copied")
	copyRow("Linked issue", "tasks_menu_copy_number", "#T-29\n#T-51", "tasks_inbox_ids_copied")
	tt.FailClipboard(fmt.Errorf("unavailable"))
	copyRow("Linked issue", "tasks_inbox_copy_id", "#T-29\n#T-51", "tasks_inbox_copy_failed")
}

func TestSourceSyncBusyAndResult(t *testing.T) {
	for _, tc := range []struct{ raw, key string }{
		{`{"polled":1,"new_or_changed":4}`, "tasks_sources_polled"},
		{`{"polled":1,"new_or_changed":0}`, "tasks_sync_current"},
		{`{"polled":1,"errors":{"feed":"offline"}}`, "tasks_sync_failed"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			b, _ := boardViewFor(nil)
			b.fetching = true
			src := service.ProjectSource{ID: "feed", Name: "Test feed", Kind: service.SourceKindSentryProject, Enabled: true}
			b.state.Sources = []service.ProjectSource{src}
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			var jobs []func()
			var dispatch *ui.Context
			b.services.Async = func(fn func()) bool { jobs = append(jobs, fn); return true }
			b.services.Post = func(fn func(*ui.Context)) bool { dispatch.Post(func() { fn(dispatch) }); return true }
			b.services.Execute = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
				call := req.Command.Data.(*protocol.NativeModuleCall)
				if call.Action != "source_poll_now" || !strings.Contains(string(call.Input), `"summary_only":true`) {
					t.Fatalf("unexpected RPC: %+v", call)
				}
				return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(tc.raw)}}, nil
			}
			v := intakeWindow{b: b, tab: sourcesTab}
			cat := i18n.New(Locales)
			var toast string
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				dispatch = c
				v.details(c)
				ui.ToastViewportBase(func(ui.Element) {}, func(msg ui.ToastParts) { toast = msg.Title })
			}, 410, 700)
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.Frame()
			sync, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_sources_poll_now"))
			if !ok {
				t.Fatal(tt.Texts())
			}
			tt.ClickAt(ui.Point{X: sync.Bounds.X + 16, Y: sync.Bounds.Y + 16})
			tt.Frame()
			busy, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_sync_busy"))
			if !ok || !busy.Disabled || !busy.Busy || busy.Bounds != sync.Bounds {
				t.Fatalf("sync button moved or not busy: %+v %+v", sync, busy)
			}
			b.syncSource(src)
			if len(jobs) != 1 {
				t.Fatalf("scheduled %d jobs", len(jobs))
			}
			jobs[0]()
			tt.Frame()
			tt.Frame()
			want := cat.In("en", tc.key, "source", src.Name, "count", 4, "reason", "offline")
			if toast != want || b.sourcePolling(src.ID) || !b.reloadNeeded {
				t.Fatalf("sync toast %q, expected %q", toast, want)
			}
		})
	}
}

func TestFeedbackDocumentOpensStackAndFoldsLongBody(t *testing.T) {
	cat := i18n.New(Locales)
	item := service.TriageItem{ID: 1, Ref: protocol.ExternalRef{Provider: "sentry", Key: "API-12"}, Summary: "Location: runInterface\nlevel=error · 12 events · 2 users · platform=native"}
	detail := service.FallbackTriageDetail(item)
	detail.Sections = append(detail.Sections, service.TriageDetailSection{ID: "stacktrace", Code: "Duplicate stack", Frames: []service.TriageStackFrame{{Function: "flexLayout", Location: "file.go:1"}}})
	s := storeBackedTestServices(service.NewStore(t.TempDir()))
	s.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		raw, _ := json.Marshal(map[string]any{"detail": detail})
		return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
	}
	b := newBoardView()
	b.services = s
	var preview []string
	selected := ui.NewSignal(item.ID)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		doc := newFeedbackDocument()
		ui.Dynamic(func() {
			selected.Get()
			preview = feedbackPreview(c, item, "")
			doc.render(c, b, item, nil)
		})
	}, 320, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if !slices.Equal(preview, []string{"API-12", "Events 12"}) || tt.HasText("Duplicate stack") || !tt.HasText("flexLayout") || !tt.HasText("runInterface") {
		t.Fatalf("preview %q: %v", preview, tt.Texts())
	}
	if err := tt.Click(cat.In("en", "tasks_feedback_stack")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Duplicate stack") || tt.HasText("flexLayout") {
		t.Fatalf("stack %v", tt.Texts())
	}
	item = service.TriageItem{ID: 2, Summary: strings.Repeat("Timeout\n", 25) + "trace tail"}
	detail = service.FallbackTriageDetail(item)
	selected.Set(item.ID)
	tt.Frame()
	if tt.HasText("trace tail") || !tt.HasText(cat.In("en", "tasks_feedback_body")) {
		t.Fatalf("long fallback not folded: %v", tt.Texts())
	}
}

func TestFirstSourceSyncOnlyForCollection(t *testing.T) {
	for _, mode := range []string{service.SourceCollect, service.SourceSmart, service.SourceAuto} {
		t.Run(mode, func(t *testing.T) {
			b, _ := boardViewFor(nil)
			b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
			b.fetching, b.sourceAccountsLoaded = true, true
			b.sourceAccounts = []connectorAccountOption{{ID: protocol.ConnectorAccountID{1}, Kind: "sentry", Label: "Sentry"}}
			saves, polls := 0, 0
			var posts []func(*ui.Context)
			var refreshes int
			b.services.Post = func(post func(*ui.Context)) bool { posts = append(posts, post); return true }
			b.invalidateFn = func() { refreshes++ }
			b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
				call := req.Command.Data.(*protocol.NativeModuleCall)
				var raw json.RawMessage
				switch call.Action {
				case "source_save":
					saves++
					var src service.ProjectSource
					if err := json.Unmarshal(call.Input, &src); err != nil || src.Mode != mode || !src.Enabled || src.SentryProject != "app" {
						t.Fatalf("bad source: %s (%v)", call.Input, err)
					}
					src.ID = "saved"
					raw, _ = json.Marshal(src)
				case "source_poll_now":
					polls++
					if !strings.Contains(string(call.Input), `"source_id":"saved"`) {
						t.Fatalf("missing saved source: %s", call.Input)
					}
					raw = json.RawMessage(`{"polled":1}`)
				default:
					t.Fatalf("unexpected action: %s", call.Action)
				}
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
			}
			cat := i18n.New(Locales)
			var d *sourcesDialogState
			tt := ui.NewTester(func() {
				c := ui.Current()
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				if d == nil {
					d = sourcesDialogOf(c)
					*d = sourcesDialogState{open: true, kind: service.SourceKindSentryProject, contact: "role:test", target: "org/app", mode: mode, selected: []protocol.ProjectID{{1}}}
				}
				renderSourcesDialog(c, b)
			}, 900, 900)
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			save, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_sources_add"))
			if !ok {
				t.Fatal("missing save button")
			}
			tt.ClickAt(ui.Point{X: save.Bounds.X + 10, Y: save.Bounds.Y + 10})
			tt.Frame()
			if d.open || saves != 1 || mode == service.SourceCollect && polls != 1 || mode != service.SourceCollect && polls != 0 {
				t.Fatalf("mode %q: saved %d, polled %d, problem %q", mode, saves, polls, d.problem)
			}
			if refreshes != 0 || len(posts) != 1+polls || b.sourcePolling("saved") != (polls == 1) {
				t.Fatalf("editor touched service UI: refreshes=%d posts=%d polling=%t", refreshes, len(posts), b.sourcePolling("saved"))
			}
			for _, post := range posts {
				post(nil)
			}
			if refreshes != 1+polls || b.sourcePolling("saved") {
				t.Fatalf("service queue: refreshes=%d polling=%t", refreshes, b.sourcePolling("saved"))
			}
		})
	}
}

func TestGitHubSourceRespondsToCIAndAccess(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.services = storeBackedTestServices(service.NewStore(t.TempDir()))
	b.fetching, b.sourceAccountsLoaded = true, true
	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		*sourcesDialogOf(c) = sourcesDialogState{open: true, kind: service.SourceKindGitHubRepo, target: "org/repo"}
		renderSourcesDialog(c, b)
	}, 960, 920)
	defer tt.Close()
	tt.SetLocale("en")
	frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
	frame()
	ci, branch := cat.In("en", "tasks_sources_ci"), cat.In("en", "tasks_sources_branch")
	for _, visible := range []bool{true, false} {
		if err := tt.Click(ci); err != nil {
			t.Fatal(err)
		}
		frame()
		if _, ok := tt.AccessByRole(ui.RoleTextField, branch); ok != visible {
			t.Fatalf("branch field visibility after toggling CI: %v", tt.Texts())
		}
	}
	for _, readOnly := range []bool{true, false} {
		b.readOnly = readOnly
		b.notifyProjections(boardChange{kind: "access"})
		frame()
		if save, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_sources_add")); !ok || save.Disabled != readOnly {
			t.Fatalf("save ignored readOnly=%t: %+v", readOnly, save)
		}
	}
}

func TestStackInspectorModes(t *testing.T) {
	cat := i18n.New(Locales)
	const fn = "sailry_node_runtime::logging::report::Events::on_event"
	frames := []service.TriageStackFrame{{Folded: 4, Header: "Startup"}, {Function: fn}, {Folded: 33}, {Function: "rquickjs_core::class::ffi::VTable::call_impl::<T>"}, {Function: "run", Location: "app.go:8", InApp: true, Culprit: true}}
	var toast string
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() { feedbackSection(c, service.TriageDetailSection{ID: "stacktrace", Frames: frames}) })
		ui.ToastViewportBase(func(ui.Element) {}, func(msg ui.ToastParts) { toast = msg.Title })
	}, 320, 750)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
	frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v, %v", label, err, tt.Texts())
		}
		frame()
	}
	tr := func(k string) string { return cat.In("zh-CN", "tasks_feedback_"+k) }
	for _, value := range []string{"40", "Startup", "05", "Events::on_event", "sailry_node_runtime::logging::report", "39", "VTable::call_impl::<T>", "run", "app.go:8"} {
		if !tt.HasText(value) {
			t.Fatalf("missing %q: %v", value, tt.Texts())
		}
	}
	if tt.HasText(tr("in_app")) {
		t.Fatal("stack rows should not repeat the in-app tag")
	}
	click("JSON")
	if tt.HasText("Events::on_event") {
		t.Fatal("frame list still visible in JSON mode")
	}
	click(tr("stack_copy"))
	var copied []service.TriageStackFrame
	if err := json.Unmarshal([]byte(tt.Clipboard()), &copied); err != nil || !slices.Equal(copied, frames) || toast != tr("stack_copied") {
		t.Fatalf("copy %v %s %q", err, tt.Clipboard(), toast)
	}
	frames[1].Function = "changed"
	frame()
	click(tr("stack_copy"))
	if !strings.Contains(tt.Clipboard(), "changed") {
		t.Fatal("stale JSON")
	}
	click(tr("frames"))
	if !tt.HasText("changed") {
		t.Fatal("stale stack")
	}
	tt.FailClipboard(fmt.Errorf("unavailable"))
	click(tr("stack_copy"))
	if toast != tr("stack_copy_failed") {
		t.Fatalf("unexpected copy failure toast %q", toast)
	}
}
