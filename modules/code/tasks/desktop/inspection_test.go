package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDeliveryCheckCommandsStayWithOneProject(t *testing.T) {
	b, _ := boardViewFor(nil)
	first := service.Charter{Project: protocol.ProjectID{1}, AcceptanceCommands: "go test ./...\ngo vet ./..."}
	second := service.Charter{Project: protocol.ProjectID{2}, AcceptanceCommands: "npm test"}
	b.state.Charters = []service.Charter{first, second}
	b.openCharterDialog(first.Project)
	var d charterDialogState
	d.sync(b)
	if d.acceptanceCommands != first.AcceptanceCommands || d.draftKey() != d.initial {
		t.Fatal("project commands were not loaded")
	}
	d.acceptanceCommands = ""
	if d.draftKey() == d.initial || d.apply(first).AcceptanceCommands != "" {
		t.Fatal("clearing delivery checks did not change the draft")
	}
	d.acceptanceCommands = "go test ./cmd/..."
	if d.apply(first).AcceptanceCommands != d.acceptanceCommands || d.apply(second).AcceptanceCommands != second.AcceptanceCommands {
		t.Fatal("editing delivery checks targeted the wrong project")
	}
	d.startBatch(service.LeadBot, "Bot", []projectNavRow{{first.Project, "API", first}, {second.Project, "Web", second}})
	for _, ch := range b.state.Charters {
		if d.apply(ch).AcceptanceCommands != ch.AcceptanceCommands {
			t.Fatal("batch schedule changes must preserve per-project commands")
		}
	}
}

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
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		panel := ui.Column(c).FillWidth()
		_, accept := taskReviewAction(c, panel, b, item, b.canWriteTasks())
		canAccept = accept != nil
		panel.Children(func() { renderDeliveryChecks(c, b, item) })
	}, 292, 280)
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

func TestInspectionBatchRetryAndIsolation(t *testing.T) {
	store := service.NewStore(t.TempDir())
	b, _ := boardViewFor(store)
	lead := "role:" + protocol.NewRoleID().String()
	first, second, other := protocol.ProjectID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	saved, err := store.SaveCharter(service.Charter{Project: first, Lead: lead, Goal: "Keep this goal", Heartbeat: 15}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rows := []projectNavRow{{first, "Web API", saved}, {second, "Web Client", service.Charter{Project: second}}, {other, "Docs", service.Charter{Project: other}}}
	d := charterDialogState{}
	d.startBatch(lead, "Reviewer", rows)
	d.query = " WEB "
	for _, row := range d.filteredProjects() {
		d.setChecked(row.ProjectID, true)
	}
	if len(d.selected) != 2 || d.selected[other] {
		t.Fatal("filter selected unrelated projects")
	}
	services := storeBackedTestServices(store)
	exec := services.Execute
	fail := true
	services.Execute = func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
		call := req.Command.Data.(*protocol.NativeModuleCall)
		if fail && call.Action == "charter_save" && strings.Contains(string(call.Input), second.String()) {
			return protocol.Output{}, errors.New("unavailable")
		}
		return exec(ctx, req)
	}
	b.attachSlotContext(services, nil)
	d.saveBatch(b, func(e error) { err = e })
	if err == nil || !strings.Contains(err.Error(), "Web Client") || len(d.selected) != 1 || !d.selected[second] {
		t.Fatalf("retry selection %v, error %v", d.selected, err)
	}
	fail = false
	d.saveBatch(b, func(e error) { err = e })
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []protocol.ProjectID{first, second} {
		ch, ok, err := store.ReadCharter(id)
		if !ok || err != nil || ch.Lead != lead || ch.Heartbeat != 30 || !ch.Brief.Enabled || ch.Brief.Hour != 9 || ch.Brief.Minute != 30 || !slices.Equal(ch.Brief.Weekdays, []int{1, 2, 3, 4, 5}) {
			t.Fatalf("saved charter %+v, error %v", ch, err)
		}
		if id == first && (ch.Revision != saved.Revision+1 || ch.Goal != saved.Goal) {
			t.Fatalf("previous write overwritten: %+v", ch)
		}
	}
	if _, ok, err := store.ReadCharter(other); ok || err != nil {
		t.Fatal("unselected project changed")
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
	state.SetResources([]native.PanelResource{{Kind: panelKindFeedback}})
	r.attachApp(&native.App{Panel: state})
	catalog := i18n.New(Locales)
	var pick uint64
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		if pick != 0 {
			r.openFeedback(c, feedbackSelection{contact: key, item: pick})
			pick = 0
		}
		renderFeedbackPanel(c, b, feedbackFor(c, state.Scope))
	}, 320, 620)
	tt.SetLocale("en")
	tt.Frame()
	if tt.HasText("Private") || tt.HasText("Closed") || !tt.HasText("Second summary") || !tt.HasText("First summary") {
		t.Fatalf("wrong feedback: %v", tt.Texts())
	}
	for _, id := range []uint64{2, 1} {
		pick = id
		tt.Frame()
		if len(state.Tabs) != 1 || state.Active.Kind != panelKindFeedback {
			t.Fatalf("feedback tabs = %+v", state.Tabs)
		}
	}
	if rect, ok := tt.Find("First summary"); !ok || rect.X > 1 || !tt.HasText("Other pending issues") {
		t.Fatalf("detail inset or selection %v, %v", rect, tt.Texts())
	}
	b.state.TriageItems = nil
	tt.Frame()
	if rect, ok := tt.Find("No pending feedback"); !ok || rect.X < 1 || tt.HasText("Back to context") {
		t.Fatalf("empty inset %v: %v", rect, tt.Texts())
	}
}

func TestGroupInspectorProjectSchedules(t *testing.T) {
	b, _ := boardViewFor(nil)
	catalog := i18n.New(Locales)
	key := "team:" + protocol.TeamID{1}.String()
	projects := []protocol.Project{{ID: protocol.ProjectID{1}, Name: "Docs"}, {ID: protocol.ProjectID{2}, Name: "Web"}}
	b.state.Charters = []service.Charter{{Project: projects[0].ID, Lead: key}, {Project: projects[1].ID, Lead: key, Heartbeat: 30}}
	services := view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
		return &sdkproto.Snapshot{Projects: projects}, true
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		sections := b.buildInspectorSections(c, bot.SlotContext{Services: services, Contact: bot.ContactView{Key: key, Kind: "group"}})
		ui.Column(c).Fill().Children(func() {
			for _, section := range sections {
				ui.Column(c.Key(section.ID)).FillWidth().Children(func() {
					ui.Text(c, section.Title)
					section.Render(c, nil)
				})
			}
		})
	}, 280, 420)
	tt.SetLocale("zh-CN")
	tt.Frame()
	for _, label := range []string{"任务", "暂无任务记录", "项目巡检", "Issue 订阅", "选择订阅项目", "项目反馈", "查看项目反馈"} {
		if !tt.HasText(label) {
			t.Fatalf("missing %q in %v", label, tt.Texts())
		}
	}
	for _, row := range []struct{ name, status string }{{"Docs", "未开启"}, {"Web", "每 30 分钟"}} {
		button, ok := tt.AccessByRole(ui.RoleButton, row.name)
		label, found := tt.Find(row.status)
		if !ok || !found || label.Y < button.Bounds.Y || label.Y+label.H > button.Bounds.Y+button.Bounds.H || label.X < button.Bounds.X+button.Bounds.W/2 {
			t.Fatalf("misplaced status %q %v on %q %v: %v", row.status, label, row.name, button.Bounds, tt.Texts())
		}
	}
}

func TestInspectorInspectionActionOpensBatchPicker(t *testing.T) {
	b, _ := boardViewFor(nil)
	catalog := i18n.New(Locales)
	services := view.Services{Node: protocol.NodeID{1}, Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
		return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: protocol.ProjectID{1}, Name: "Docs"}, {ID: protocol.ProjectID{2}, Name: "Web"}}}, true
	}}
	contact := bot.ContactView{Key: "role:" + protocol.NewRoleID().String(), Kind: "bot", Name: "Reviewer"}
	var draft *charterDialogState
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		sc := bot.SlotContext{Services: services, CanWrite: true, Contact: contact}
		b.renderAboveChatChips(c, sc)
		sections := b.buildInspectorSections(c, sc)
		sections[1].Actions(c, nil)
		draft = charterDialogOf(c)
	}, 800, 820)
	tt.SetLocale("en")
	tt.Frame()
	action, ok := tt.AccessByRole(ui.RoleButton, "Set up project inspections")
	if !ok {
		t.Fatal("missing inspection action")
	}
	tt.ClickAt(action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Web") || !tt.HasText("Docs") || draft.lead != contact.Key || tt.HasText("Delivery check commands") {
		t.Fatalf("picker missing projects or lead %v", tt.Texts())
	}
	tt.Click("Select all results")
	tt.Frame()
	if len(draft.selected) != 2 || !tt.HasText("Apply to 2 projects") {
		t.Fatalf("unexpected selection %v", tt.Texts())
	}
}

func TestFeedbackDetailsAreScopedToCurrentIssue(t *testing.T) {
	services := storeBackedTestServices(service.NewStore(t.TempDir()))
	var jobs []func()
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
	item := service.TriageItem{ID: 1, Project: protocol.ProjectID{1}, Summary: "Short excerpt"}
	tt := ui.NewTester(func(c *ui.Context) {
		theme.Apply(c, "", theme.Light)
		renderFeedbackBody(c, services, item)
	}, 320, 420)
	tt.Frame()
	item.ID = 2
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
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		sc := bot.SlotContext{Services: services, CanWrite: true, Contact: contact}
		b.renderAboveChatChips(c, sc)
		sections := b.buildInspectorSections(c, sc)
		if sections[2].ID != "subscriptions" || sections[3].ID != "feedback" {
			t.Fatal("missing independent feedback sections")
		}
		sections[2].Actions(c, nil)
		draft = sourcesDialogOf(c)
	}, 800, 820)
	tt.SetLocale("en")
	tt.Frame()
	action, ok := tt.AccessByRole(ui.RoleButton, "Add subscription")
	if !ok {
		t.Fatal("missing subscription action")
	}
	tt.ClickAt(action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if !tt.HasText("Docs") || draft.contact != contact.Key || draft.project != pid || !draft.editing {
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
	var picker *charterDialogState
	var source *sourcesDialogState
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		sections = b.buildInspectorSections(c, sc)
		ui.Column(c).Fill().Children(func() {
			for _, sec := range sections {
				ui.Column(c.Key(sec.ID)).FillWidth().Children(func() {
					ui.Row(c).FillWidth().Children(func() { sec.Actions(c, nil) })
					sec.Render(c, nil)
				})
			}
		})
		picker, source = charterDialogOf(c), sourcesDialogOf(c)
	}, 268, 540)
	tt.SetLocale("en")
	tt.Frame()
	if s := sections[0]; !s.Empty || s.Count != 0 || s.Badge != 0 || !tt.HasText("Cancelled") || !tt.HasText("#T-18  Check host") || !tt.HasText("No active tasks") {
		t.Fatalf("closed task missing or counted as active: %+v %v", s, tt.Texts())
	}
	for _, key := range []string{"tasks_bind_project", "tasks_inspection_add", "tasks_subscription_add", "tasks_subscription_choose"} {
		action, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", key))
		if !ok || !action.Disabled || action.Bounds.X+action.Bounds.W > 268.5 {
			t.Fatalf("read-only action %q: %+v", key, action)
		}
		tt.ClickAt(action.Bounds.X+8, action.Bounds.Y+action.Bounds.H/2)
	}
	if picker.open || source.open {
		t.Fatal("read-only contact opened an add dialog")
	}
	sc.CanWrite = true
	tt.Frame()
	if err := tt.Click(cat.In("en", "tasks_inspection_add")); err != nil || !picker.open || picker.lead != key {
		t.Fatalf("inspection shortcut: lead=%q err=%v", picker.lead, err)
	}
	if err := tt.Click(cat.In("en", "tasks_subscription_choose")); err != nil || !source.open || source.contact != key {
		t.Fatalf("subscription shortcut: contact=%q err=%v", source.contact, err)
	}
}
