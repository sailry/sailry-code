package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDeliveryCheckStatusAndRetry(t *testing.T) {
	const commands = "go test ./..."
	item := service.Item{ID: 3, Revision: 7, Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Status: service.InReview}
	b := newBoardView()
	b.pollInterval, b.fetchedAt = time.Hour, time.Now()
	b.state.Charters = []service.Charter{{Project: item.Project, AcceptanceCommands: commands}}
	calls := 0
	b.services.Prepare = func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(item.Node, cmd) }
	b.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		call := req.Command.Data.(*protocol.NativeModuleCall)
		if call.Action == "command_center_list" {
			return protocol.Output{}, errors.New("offline")
		}
		var input struct{ Item, Revision uint64 }
		if call.Action != "card_recheck" || call.ReadOnly || call.ProjectID != item.Project || json.Unmarshal(call.Input, &input) != nil || input.Item != item.ID || input.Revision != item.Revision {
			t.Fatalf("unexpected mutation %+v", call)
		}
		calls++
		updated := item
		updated.Revision++
		updated.Acceptance.State = "running"
		raw, _ := json.Marshal(updated)
		return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
	}
	cat := i18n.New(Locales)
	var canAccept bool
	var checks revision
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			checks.read()
			panel := ui.Column().Style(style.Width(style.Fill))
			_, accept := taskReviewAction(c, b, item, b.canWriteTasks())
			canAccept = accept != nil
			panel.Children(func() { renderDeliveryChecks(c, b, item) })
		})
	}, 292, 280)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	for _, tc := range []struct {
		state, commands, label, action string
		readOnly                       bool
	}{
		{"", "", "", "", false},
		{"", commands, "Not run", "Run checks", false},
		{"passed", commands, "Passed", "", false},
		{"passed", "go vet ./...", "Outdated", "Run checks", false},
		{"running", commands, "Running", "", false},
		{"blocked", commands, "Blocked", "Retry checks", false},
		{"failed", commands, "Failed", "", true},
		{"failed", "", "Failed", "", false},
		{"failed", commands, "Failed", "Retry checks", false},
	} {
		item.Acceptance = service.AcceptanceResult{State: tc.state}
		if tc.state != "" {
			item.Acceptance.RuleHash = service.AcceptanceRuleHash(commands)
			item.Acceptance.Commit = strings.Repeat("a", 40)
			item.Acceptance.Detail = "Check result"
		}
		b.readOnly, b.state.Charters[0].AcceptanceCommands = tc.readOnly, tc.commands
		checks.bump()
		tt.Frame()
		if canAccept != (!tc.readOnly && (tc.commands == "" || tc.label == "Passed")) {
			t.Fatalf("unexpected acceptance availability for %+v", tc)
		}
		if tt.HasText("Delivery checks") != (tc.label != "") || tc.label != "" && !tt.HasText(tc.label) ||
			tt.HasText("Run checks") != (tc.action == "Run checks") || tt.HasText("Retry checks") != (tc.action == "Retry checks") {
			t.Fatalf("unexpected checks for %+v: %v", tc, tt.Texts())
		}
	}
	if !tt.HasText("aaaaaaaa") || !tt.HasText("Check result") {
		t.Fatalf("missing check details: %v", tt.Texts())
	}
	tt.Click("Retry checks")
	if calls != 1 || len(b.state.Items) != 1 || b.state.Items[0].Acceptance.State != "running" {
		t.Fatalf("retry did not apply the updated card, got %d calls", calls)
	}
}

func TestFeedbackSelectionAndGutters(t *testing.T) {
	b, r := boardViewFor(nil)
	key := "role:reviewer"
	pid, other := protocol.ProjectID{1}, protocol.ProjectID{2}
	b.state.Charters = []service.Charter{{Project: pid, Lead: key}, {Project: other, Lead: "team:other"}}
	b.state.TriageItems = []service.TriageItem{
		{ID: 1, Project: pid, Title: "Older", Summary: "First summary", Status: service.TriageOpen, UpdatedAt: 1},
		{ID: 2, Project: pid, Title: "Newer", Summary: "Second summary", Status: service.TriageOpen, UpdatedAt: 2},
		{ID: 3, Project: other, Title: "Private", Status: service.TriageOpen},
		{ID: 4, Project: pid, Title: "Closed", Status: "closed"},
	}
	state := &native.PanelState{Scope: "page/" + string(PageID) + "#bot:node:" + key}
	state.SetResources([]native.PanelResource{{Kind: panelKindFeedback, OwnsInset: true}})
	r.attachApp(&native.App{Panel: state})
	catalog := i18n.New(Locales)
	pick := ui.NewSignal(uint64(0))
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		ui.Watch(pick.Get, func(id, _ uint64) {
			if id != 0 {
				r.openFeedback(c, feedbackSelection{contact: key, item: id})
			}
		})
		renderFeedbackPanel(c, b, feedbackFor(c, state.Scope))
	}, 320, 620)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if tt.HasText("Private") || tt.HasText("Closed") || !tt.HasText("Second summary") || tt.HasText("First summary") || !tt.HasText("Older") {
		t.Fatalf("wrong feedback: %v", tt.Texts())
	}
	for _, label := range []string{"Promote to task", "Dismiss"} {
		count := 0
		for _, entry := range tt.AccessAll() {
			if entry.Role != ui.RoleButton || entry.Name != label {
				continue
			}
			count++
			if label == "Dismiss" && 320-entry.Bounds.X-entry.Bounds.W != entry.Bounds.Y {
				t.Fatalf("uneven toolbar insets: %+v", entry.Bounds)
			}
			if !entry.Disabled || entry.Bounds.W != 32 || entry.Bounds.H != 32 || entry.Bounds.X < 240 || entry.Bounds.Y > 12 {
				t.Fatalf("unexpected read-only toolbar action: %+v", entry)
			}
		}
		if count != 1 {
			t.Fatalf("expected one %q action, got %d", label, count)
		}
	}
	older, ok := tt.AccessByRole(ui.RoleButton, "Older")
	if !ok {
		t.Fatal("missing feedback row")
	}
	tt.ClickAt(older.Bounds.Center())
	tt.Frame()
	if !tt.HasText("First summary") || tt.HasText("Second summary") {
		t.Fatalf("row did not switch detail: %v", tt.Texts())
	}
	for _, id := range []uint64{2, 1} {
		pick.Set(id)
		tt.Frame()
		if len(state.Tabs) != 1 || state.Active.Kind != panelKindFeedback || !state.ActiveOwnsInset() {
			t.Fatalf("feedback tabs = %+v", state.Tabs)
		}
	}
	if rect, ok := tt.Find("First summary"); !ok || rect.X != kit.PanelInset || !tt.HasText("Other pending issues") {
		t.Fatalf("detail inset or selection %v, %v", rect, tt.Texts())
	}
	b.state.TriageItems = nil
	b.invalidate()
	tt.Frame()
	if rect, ok := tt.Find("No pending feedback"); !ok || rect.X < 1 || tt.HasText("Back to context") {
		t.Fatalf("empty inset %v: %v", rect, tt.Texts())
	}
}

func TestFeedbackToolbarActsOnCurrentIssue(t *testing.T) {
	store := service.NewStore(t.TempDir())
	pid := protocol.ProjectID{2}
	src, err := store.SaveProjectSource(service.ProjectSource{Project: pid, Kind: service.SourceKindGitHubRepo, Owner: "acme", Repo: "shop", IncludeIssues: true, Account: protocol.ConnectorAccountID{1}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	items, err := store.UpsertTriageItems(protocol.NodeID{1}, pid, src.ID, []service.TriageItem{
		{Title: "First issue", Summary: "First summary", Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/shop#42", Key: "#42"}},
		{Title: "Second issue", Summary: "Second summary", Ref: protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "acme/shop#17", Key: "#17"}},
	}, time.Now().UnixMilli())
	if err != nil || len(items) != 2 {
		t.Fatalf("seed feedback: %v %v", items, err)
	}
	b, _ := boardViewFor(store)
	sel := feedbackSelection{project: pid, item: items[0].ID}
	cat := i18n.New(Locales)
	var dialog *promotion
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		dialog = promotionOf(c)
		renderFeedbackPanel(c, b, &sel)
	}, 300, 580)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()
	click := func(key string) {
		t.Helper()
		action, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", key))
		if !ok || action.Disabled {
			t.Fatalf("missing %s action: %v", key, tt.Texts())
		}
		tt.ClickAt(action.Bounds.Center())
		tt.Frame()
	}
	click("tasks_feedback_dismiss")
	first, found, err := store.ReadTriageItem(items[0].ID)
	if err != nil || !found || first.Status != service.TriageDismissed {
		t.Fatalf("dismissed item: %v %v", first, err)
	}
	tt.Frame()
	if sel.item != items[1].ID || !tt.HasText(items[1].Summary) {
		t.Fatal(tt.Texts())
	}
	click("tasks_feedback_promote")
	if !dialog.open || dialog.item.ID != items[1].ID || dialog.link {
		t.Fatalf("incorrect promotion: %+v", dialog)
	}
}

func TestGroupInspectorWithoutProjectSchedules(t *testing.T) {
	b, _ := boardViewFor(nil)
	catalog := i18n.New(Locales)
	key := "team:" + protocol.TeamID{1}.String()
	projects := []protocol.Project{{ID: protocol.ProjectID{1}, Name: "Docs"}, {ID: protocol.ProjectID{2}, Name: "Web"}}
	b.state.Charters = []service.Charter{{Project: projects[0].ID, Lead: key}, {Project: projects[1].ID, Lead: key}}
	services := view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
		return &sdkproto.Snapshot{Projects: projects}, true
	}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			sections := b.buildInspectorSections(c, bot.SlotContext{Services: services, Contact: bot.ContactView{Key: key, Kind: "group"}})
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				for _, section := range sections {
					ui.Column().Key(section.ID).Style(style.Width(style.Fill)).Children(func() {
						ui.Text(section.Title)
						section.Render(c, nil)
					})
				}
			})
		})
	}, 280, 420)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()
	for _, key := range []string{"tasks_tab_tasks", "tasks_history_empty", "tasks_project_sources", "tasks_subscription_choose", "tasks_project_feedback", "tasks_feedback_view"} {
		label := catalog.In("zh-CN", key)
		if !tt.HasText(label) {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
	}
	if tt.HasText("Docs") || tt.HasText("Web") {
		t.Fatal("unexpected project inspector")
	}
}

func TestFeedbackDetailsAreScopedToCurrentIssue(t *testing.T) {
	services := storeBackedTestServices(service.NewStore(t.TempDir()))
	var jobs []func()
	services.Post = func(func(*ui.Context)) bool { t.Fatal("routed pane detail via shared services"); return false }
	services.Async = func(job func()) bool { jobs = append(jobs, job); return true }
	services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		call := req.Command.Data.(*protocol.NativeModuleCall)
		if call.Action != "triage_detail" || !call.ReadOnly {
			t.Fatalf("unexpected call %+v", call)
		}
		var target struct {
			ID uint64 `json:"id"`
		}
		if err := json.Unmarshal(call.Input, &target); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"detail": service.TriageDetail{ItemID: target.ID, BodyMarkdown: fmt.Sprintf("Full report %d", target.ID)}})
		return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
	}
	b := newBoardView()
	b.services = services
	item := service.TriageItem{ID: 1, Project: protocol.ProjectID{1}, Summary: "Short excerpt"}
	selected := ui.NewSignal(item.ID)
	refresh := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		doc := newFeedbackDocument()
		ui.Dynamic(func() {
			refresh.Get()
			item.ID = selected.Get()
			doc.render(c, b, item, nil)
		})
	}, 320, 420)
	t.Cleanup(tt.Close)
	tt.Frame()
	refresh.Set(1)
	tt.Frame()
	selected.Set(2)
	tt.Frame()
	refresh.Set(2)
	tt.Frame()
	if !tt.HasText("Short excerpt") || len(jobs) != 2 {
		t.Fatalf("fetches = %d body = %v", len(jobs), tt.Texts())
	}
	jobs[1]()
	jobs[0]()
	tt.Frame()
	if !tt.HasText("Full report 2") || tt.HasText("Full report 1") || len(jobs) != 2 {
		t.Fatalf("stale response changed the selection: %v", tt.Texts())
	}
	refresh.Set(3)
	tt.Frame()
	if len(jobs) != 2 || !tt.HasText("Full report 2") {
		t.Fatalf("lost loaded detail on refresh: %d, %v", len(jobs), tt.Texts())
	}
	item.UpdatedSeq++
	refresh.Set(4)
	tt.Frame()
	if len(jobs) != 3 || !tt.HasText("Short excerpt") || tt.HasText("Full report 2") {
		t.Fatalf("new revision reused stale detail: %d, %v", len(jobs), tt.Texts())
	}
	jobs[2]()
	selected.Set(3)
	tt.Frame()
	if !tt.HasText("Short excerpt") || tt.HasText("Full report 2") || len(jobs) != 4 {
		t.Fatalf("queued response changed new selection: %v", tt.Texts())
	}
	jobs[3]()
	tt.Close() // A queued result must not outlive the pane.
}

func TestInspectorSubscriptionWithoutInspection(t *testing.T) {
	b, _ := boardViewFor(nil)
	catalog := i18n.New(Locales)
	pid := protocol.ProjectID{1}
	services := view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
		return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: pid, Name: "Docs"}}}, true
	}}
	contact := bot.ContactView{Key: "role:" + protocol.NewRoleID().String(), Kind: "bot", Name: "Reviewer"}
	var draft *sourcesDialogState
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		sc := bot.SlotContext{Services: services, CanWrite: true, Contact: contact}
		b.renderAboveChatChips(c, sc)
		ui.Dynamic(func() {
			sections := b.buildInspectorSections(c, sc)
			if len(sections) != 3 || sections[1].ID != "subscriptions" || sections[2].ID != "feedback" {
				t.Fatal("missing independent feedback sections")
			}
			sections[1].Actions(c, nil)
		})
		draft = sourcesDialogOf(c)
	}, 800, 820)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	action, ok := tt.AccessByRole(ui.RoleButton, "Add source")
	if !ok {
		t.Fatal("missing subscription action")
	}
	tt.ClickAt(action.Bounds.Center())
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Docs") || draft.contact != contact.Key || draft.mode != service.SourceCollect || !tt.HasText(catalog.In("en", "tasks_handling")) || !draft.open {
		t.Fatalf("missing project or recipient %v", tt.Texts())
	}
}

func TestInspectorSubscriptionRouting(t *testing.T) {
	b, _ := boardViewFor(nil)
	pid := protocol.ProjectID{1}
	contact, lead := "role:"+protocol.NewRoleID().String(), "team:"+protocol.TeamID{2}.String()
	b.state.Charters = []service.Charter{{Project: pid, Lead: lead}}
	b.state.Sources = []service.ProjectSource{{Project: pid, Kind: service.SourceKindRSSFeed, ID: "one", SubscriptionContact: contact}, {Project: pid, Kind: service.SourceKindGitHubRepo, ID: "two"}}
	b.state.TriageItems = []service.TriageItem{
		{ID: 1, Project: pid, SourceID: "one", Status: service.TriageOpen},
		{ID: 2, Project: pid, SourceID: "two", Status: service.TriageOpen},
		{ID: 3, Project: pid, SourceID: "removed", SubscriptionContact: contact, Status: service.TriageOpen},
	}
	if got := b.subscriptions(contact); len(got) != 1 || got[0].ID != "one" {
		t.Fatal(got)
	}
	if got := b.openIssues(contact, protocol.ProjectID{}); len(got) != 2 {
		t.Fatal(got)
	}
	if got := b.openIssues(lead, protocol.ProjectID{}); len(got) != 1 || got[0].ID != 2 {
		t.Fatal(got)
	}
}

func TestInspectorClosedTaskHistoryAndEmptyActions(t *testing.T) {
	b, _ := boardViewFor(nil)
	cat := i18n.New(Locales)
	key := "role:" + protocol.RoleID{1}.String()
	b.state.Items = []service.Item{{ID: 18, Title: "Check host", Status: service.Cancelled, Owner: key}}
	services := view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
		return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: protocol.ProjectID{1}, Name: "Docs"}}}, true
	}}
	sc := bot.SlotContext{Services: services, Contact: bot.ContactView{Key: key, Name: "Reviewer", Kind: "bot"}}
	var sections []bot.InspectorSection
	var source *sourcesDialogState
	canWrite := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			sc.CanWrite = canWrite.Get()
			sections = b.buildInspectorSections(c, sc)
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				for _, sec := range sections {
					ui.Column().Key(sec.ID).Style(style.Width(style.Fill)).Children(func() {
						ui.Row().Style(style.Width(style.Fill)).Children(func() { sec.Actions(c, nil) })
						sec.Render(c, nil)
					})
				}
			})
			source = sourcesDialogOf(c)
		})
	}, 268, 540)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if s := sections[0]; !s.Empty || s.Count != 0 || s.Badge != 0 || !tt.HasText("Cancelled") || !tt.HasText("#T-18  Check host") || !tt.HasText("No active tasks") {
		t.Fatalf("closed task missing or counted as active: %+v %v", s, tt.Texts())
	}
	for _, key := range []string{"tasks_subscription_add", "tasks_subscription_choose"} {
		action, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", key))
		if !ok || !action.Disabled || action.Bounds.X+action.Bounds.W > 268.5 {
			t.Fatalf("read-only action %q: %+v", key, action)
		}
		tt.ClickAt(ui.Point{X: action.Bounds.X + 8, Y: action.Bounds.Y + action.Bounds.H/2})
	}
	if source.open {
		t.Fatal("read-only contact opened an add dialog")
	}
	canWrite.Set(true)
	tt.Frame()
	if err := tt.Click(cat.In("en", "tasks_subscription_choose")); err != nil || !source.open || source.contact != key {
		t.Fatalf("subscription shortcut: contact=%q err=%v", source.contact, err)
	}
}
