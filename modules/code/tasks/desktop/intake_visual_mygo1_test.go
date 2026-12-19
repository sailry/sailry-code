//go:build mygo1

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/projects"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	tests "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestInboxNavigationAndActions(t *testing.T) {
	for _, locale := range []string{"en", "zh-CN"} {
		t.Run(locale, func(t *testing.T) { testInboxNavigationAndActions(t, locale) })
	}
}
func testInboxNavigationAndActions(t *testing.T, locale string) {
	width, height := 1152, 739
	if locale == "zh-CN" {
		width, height = 1280, 800
	}
	catalog := i18n.New(Locales)
	tr := func(key string) string { return catalog.In(locale, key) }

	board := NewBoard()
	b := board.view
	b.fetching = true
	b.state.Items = []service.Item{{ID: 14, Title: "Invoice layout", Status: service.Todo}}
	mods := append([]desktop.Module{projects.Register}, harness.Modules()...)
	assembly := desktop.Assemble(append(mods, bot.Register(append(BotOptions(board), bot.WithSidebarEmbed(5))...), Module(board))...)
	node := protocol.NodeID{1}
	role := protocol.RoleID{1}
	pid := protocol.ProjectID{1}
	snap := &tests.Snapshot{Node: node, Roles: []protocol.RoleProfile{{ID: role, Name: "Luna"}, {ID: protocol.RoleID{2}, Name: "Alex"}}, Projects: []protocol.Project{{ID: pid, Name: "Storefront"}, {ID: protocol.ProjectID{2}, Name: "Payments"}}}
	sender := "role:" + role.String()
	brief := "Daily project brief"
	reports := service.ProjectReports{
		Plans: []service.ReportPlan{
			{ID: "daily", Name: brief, Bot: sender, Instructions: "Summarize progress, blockers and decisions I need to make.", Frequency: "daily", Hour: 9, Timezone: "Asia/Shanghai", Next: time.Now().AddDate(0, 0, 1).Truncate(24 * time.Hour).Add(time.Hour).UnixMilli()},
			{ID: "weekly", Name: "Storefront weekly review", Project: pid, Bot: "role:" + snap.Roles[1].ID.String(), Instructions: "Review recent deliveries.", Frequency: "weekly", Weekday: 5, Hour: 17, Timezone: "Asia/Shanghai", Paused: true},
		},
		Deliveries: []service.ReportDelivery{{Event: "last", Name: brief, PlanID: "daily", Bot: sender, Session: protocol.SessionID{3}, At: time.Now().Add(-time.Hour).UnixMilli(), State: "sent", Body: "[#T-14](sailry-task://14) The new invoice layout is ready for review. Checkout rounding still needs your decision."}},
	}
	var created service.ReportPlan
	var promoted struct {
		ID       uint64 `json:"id"`
		Dispatch bool   `json:"dispatch"`
		Locale   string `json:"locale"`
		Owner    string `json:"owner"`
	}
	ctx := view.WithServices(t.Context(), view.Services{Node: node, Snapshot: func(protocol.NodeID) (*tests.Snapshot, bool) { return snap, true }, Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) }, Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call.Action == "triage_promote" {
			if err := json.Unmarshal(call.Input, &promoted); err != nil {
				return protocol.Output{}, err
			}
			return protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"dispatch_failed":0}`)}}, nil
		}
		if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call.Action == "project_report_save" {
			if err := json.Unmarshal(call.Input, &created); err != nil {
				return protocol.Output{}, err
			}
			created.ID = "new"
			reports.Plans = append(reports.Plans, created)
			raw, _ := json.Marshal(created)
			return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
		}
		if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call.Action == "project_reports" {
			raw, _ := json.Marshal(reports)
			return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
		}
		return protocol.Output{}, nil
	}, OpenConnectorAccount: func(protocol.NodeID, string, func()) bool { return true }})
	app := fixtures.NewLive(&fixtures.Data{Workspace: &fixtures.Workspace{}}, assembly)
	app.Mode = theme.Dark
	app.BindWindow(ctx)
	defer app.CloseWindowBindings()
	app.SyncNativePages()
	now := time.Now().UnixMilli()
	owner := "role:" + role.String()
	for i, title := range []string{"Confirm checkout rounding rules", "Review the new invoice layout", "Approve a staging deploy", "Clarify the refund deadline", "Check order history after switching accounts"} {
		b.state.Inbox = append(b.state.Inbox, service.InboxItem{ID: uint64(i + 1), Title: title, Body: []string{"Should discounts apply before rounding the order total?", "The print preview now matches the downloaded PDF.", "The release candidate is ready for testing.", "When does the 14-day return window start?", "The list is now refreshed after switching accounts."}[i], Kind: []service.InboxKind{service.InboxDecision, service.InboxReview, service.InboxApproval, service.InboxDecision, service.InboxReview}[i], CreatedAt: now - int64(i)*36000000, State: service.InboxOpen, Project: pid, Recipient: owner})
	}
	tt := ui.NewTesterWith(func() { app.View(ui.Current()) }, float32(width), float32(height), ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	defer tt.Close()
	tt.SetLocale(locale)
	frame := func() {
		for range 4 {
			tt.Frame()
			tt.Advance(time.Second)
		}
	}
	click := func(name string) {
		e, ok := tt.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("no %s %v", name, tt.Texts())
		}
		if name == tr("tasks_project_feedback") && e.Bounds.H != 37 {
			t.Fatalf("unexpected menu height %f", e.Bounds.H)
		}
		tt.ClickAt(e.Bounds.Center())
	}
	frame()
	menu, ok := tt.AccessByRole(ui.RoleButton, tr("tasks_project_feedback"))
	if !ok {
		t.Fatal("missing inbox")
	}
	reportsMenu, ok := tt.AccessByRole(ui.RoleButton, tr("tasks_project_reports"))
	if !ok || reportsMenu.Bounds.X != menu.Bounds.X || reportsMenu.Bounds.H != menu.Bounds.H || reportsMenu.Bounds.Y-menu.Bounds.Y-menu.Bounds.H != 2 {
		t.Fatalf("workspace shortcuts should be adjacent: inbox %+v, reports %+v", menu.Bounds, reportsMenu.Bounds)
	}
	var buttons int
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleButton && a.Bounds.X >= menu.Bounds.X && a.Bounds.X < menu.Bounds.X+menu.Bounds.W && a.Bounds.Y < menu.Bounds.Y && a.Bounds.Y >= menu.Bounds.Y-52 {
			buttons++
		}
	}
	if buttons != 2 {
		t.Fatalf("workspace header needs task sources and new conversation, got %d actions", buttons)
	}
	click(tr("tasks_project_reports"))
	frame()
	if !tt.HasText(brief) {
		t.Fatal(tt.Texts())
	}
	checkActions := func(keys ...string) ui.Rect {
		t.Helper()
		var prev ui.Rect
		for i, key := range keys {
			btn, ok := tt.AccessByRole(ui.RoleButton, tr(key))
			r := btn.Bounds
			if !ok || btn.Offscreen || r.H != 32 || r.W > 180 || (i > 0 && (prev.Y != r.Y || prev.X+prev.W+8 != r.X)) {
				t.Fatalf("misaligned %s after %v: %+v", key, prev, btn)
			}
			prev = r
		}
		return prev
	}
	checkTools := func(remove string, keys ...string) {
		t.Helper()
		left, right := checkActions(remove), checkActions(keys...)
		if left.W != 32 || right.W != 32 || left.Y != right.Y || right.X-left.X <= float32(len(keys)*40) {
			t.Fatalf("expected separate delete and toolbar icons: %v %v", left, right)
		}
	}
	checkTools("tasks_plan_delete", "tasks_plan_edit", "tasks_plan_pause")
	weekly, ok := tt.AccessByRole(ui.RoleButton, reports.Plans[1].Name+" "+tr("tasks_paused")+" Storefront Alex")
	if !ok {
		t.Fatal("missing weekly report")
	}
	tt.ClickAt(ui.Point{X: weekly.Bounds.X + 8, Y: weekly.Bounds.Y + 8})
	frame()
	click(tr("tasks_plan_edit"))
	frame()
	if !tt.HasText(tr("tasks_plan_name")) || tt.HasText(tr("tasks_plan_template")) || !tt.HasText(reports.Plans[1].Name) {
		t.Fatal(tt.Texts())
	}
	click(tr("tasks_charter_cancel"))
	frame()
	click(tr("tasks_plan_new"))
	frame()
	if btn, ok := tt.AccessByRole(ui.RoleButton, tr("tasks_plan_create")); !ok || btn.Disabled || !tt.HasText(tr("tasks_template_brief")) {
		t.Fatal("default template must be ready to create")
	}
	choose := func(role ui.AccessRole, name string) {
		t.Helper()
		el, ok := tt.AccessByRole(role, name)
		if !ok || el.Offscreen || el.Disabled {
			t.Fatalf("unavailable %s: %+v", name, el)
		}
		tt.ClickAt(el.Bounds.Center())
		frame()
	}
	trigger, ok := tt.AccessByRole(ui.RoleMenuButton, tr("tasks_plan_template"))
	if !ok || trigger.Bounds.W <= 410 {
		t.Fatal("expected a wide template selector")
	}
	choose(ui.RoleMenuButton, tr("tasks_plan_template"))
	selected, hasSelected := tt.AccessByRole(ui.RoleMenuItemCheckBox, tr("tasks_template_brief"))
	option, hasOption := tt.AccessByRole(ui.RoleMenuItem, tr("tasks_template_weekly"))
	if !hasSelected || !hasOption || selected.Bounds.W != option.Bounds.W || option.Bounds.W < trigger.Bounds.W-10 {
		t.Fatalf("template rows should fill the menu: trigger=%v selected=%v option=%v", trigger.Bounds, selected.Bounds, option.Bounds)
	}
	tt.ClickAt(ui.Point{X: trigger.Bounds.X + trigger.Bounds.W - 12, Y: option.Bounds.Y + option.Bounds.H/2})
	frame()
	click(tr("tasks_plan_create"))
	frame()
	if created.Name != tr("tasks_template_weekly") || created.Instructions != tr("tasks_template_weekly_instructions") || created.Frequency != "weekly" || created.Weekday != 5 || created.Hour != 17 || created.Minute != 0 || created.Bot == "" || created.Timezone == "" {
		t.Fatalf("weekly template not saved: %+v", created)
	}
	click(tr("tasks_report_deliveries"))
	frame()
	if !tt.HasText(tr("tasks_plan_chat")) {
		t.Fatal(tt.Texts())
	}
	sent, hasTime := tt.Find(tr("tasks_delivery_time"))
	chat, hasChat := tt.AccessByRole(ui.RoleButton, tr("tasks_plan_chat"))
	taskLink, hasTask := tt.AccessByRole(ui.RoleLink, "#T-14")
	if !hasTime || !hasChat || !hasTask || chat.Bounds.X != sent.X || chat.Bounds.W > 200 || taskLink.Bounds.Y <= sent.Y || chat.Bounds.Y <= taskLink.Bounds.Y {
		t.Fatalf("report alignment: time=%v task=%v chat=%v", sent, taskLink.Bounds, chat.Bounds)
	}
	choose(ui.RoleLink, "#T-14")
	if !tt.HasText("Invoice layout") {
		t.Fatalf("missing task details: %v", tt.Texts())
	}
	click(i18n.In(locale, "close"))
	frame()
	click(tr("tasks_project_feedback"))
	frame()
	if !tt.HasText("Confirm checkout rounding rules") {
		t.Fatal("badge opened an empty tab")
	}
	checkFilters := func() {
		t.Helper()
		last, ok := tt.AccessByRole(ui.RoleButton, tr("tasks_queue_processed"))
		if !ok {
			t.Fatal("missing last tab")
		}
		for _, key := range []string{"tasks_queue_search", "tasks_queue_all_contacts", "tasks_queue_all_sources"} {
			role := ui.RoleMenuButton
			if key == "tasks_queue_search" {
				role = ui.RoleTextField
			}
			entry, ok := tt.AccessByRole(role, tr(key))
			delta := entry.Bounds.Y + entry.Bounds.H/2 - last.Bounds.Y - last.Bounds.H/2
			if !ok || entry.Offscreen || entry.Bounds.W < 50 || entry.Bounds.X < last.Bounds.X+last.Bounds.W-1 || delta < -1 || delta > 1 {
				t.Fatalf("%s must remain visible to the right of the tabs: %+v after %+v", key, entry.Bounds, last.Bounds)
			}
			last = entry
		}
	}
	checkFilters()
	click(tr("tasks_feedback_pending"))
	frame()
	checkFilters()
	if tt.HasText("Confirm checkout rounding rules") {
		t.Fatal("stale inspector on empty tab")
	}
	b.state.Sources = []service.ProjectSource{{ID: "repo", Kind: service.SourceKindGitHubRepo, Name: "Storefront", Project: pid, Owner: "sailry", Repo: "store", SubscriptionContact: owner, Enabled: true, IncludeIssues: true, IncludePRs: true, UpdatedAt: now}, {ID: "errors", Kind: service.SourceKindSentryProject, Name: "Production errors", Project: pid, SubscriptionContact: owner, Enabled: true, SentryOrg: "mall", SentryProject: "store", UpdatedAt: now}}
	for i, title := range []string{"Checkout total differs by one cent", "Exporting orders times out after 5,000 rows", "Dark mode filters are hard to read"} {
		b.state.TriageItems = append(b.state.TriageItems, service.TriageItem{Project: pid, SourceID: []string{"repo", "errors", "repo"}[i], ID: uint64(i + 1), Title: title, Author: "Anna", Status: service.TriageOpen, Summary: []string{"Applying a coupon and a membership discount changes the total shown at checkout.", "A monthly export sometimes fails on larger accounts.", "The filter buttons blend into the background."}[i], UpdatedAt: now - int64(i)*36000000})
	}
	b.intake = nil
	b.invalidate()
	frame()
	checkActions("tasks_feedback_dismiss", "tasks_queue_link", "tasks_feedback_promote")
	click(tr("tasks_feedback_promote"))
	frame()
	if !tt.HasText(tr("tasks_queue_execute")) {
		t.Fatal(tt.Texts())
	}
	click(tr("tasks_queue_create"))
	frame()
	if !promoted.Dispatch || promoted.ID == 0 || promoted.Owner != owner || promoted.Locale != locale || tt.HasText(tr("tasks_queue_execute")) {
		t.Fatalf("expected immediate dispatch with the active locale: %+v; %v", promoted, tt.Texts())
	}
	b.state.Items = []service.Item{{ID: 107, Title: "Verify the order total", Description: "Apply a coupon and a membership discount together. Confirm that checkout and order history show the same total.", Owner: owner, Project: pid, Node: node, Revision: 1, Status: service.Todo}}
	b.state.Inbox = append(b.state.Inbox, service.InboxItem{ID: 6, Key: service.SourceStartKey(107), Item: 107, Title: "Verify the order total", SourceID: "repo", Body: "Check how the checkout service rounds membership discounts.", Kind: service.InboxDecision, CreatedAt: now + 1, State: service.InboxOpen, Project: pid, Recipient: owner})
	b.intake = nil
	b.invalidate()
	click(tr("tasks_queue_confirm"))
	frame()
	checkActions("tasks_keep", "tasks_dispatch")
	click("#T-107  Verify the order total")
	frame()
	tt.Key(0, ui.KeyEscape)
	frame()

	b.state.TriageItems = append(b.state.TriageItems,
		service.TriageItem{ID: 4, Project: pid, SourceID: "repo", Title: "Coupon total differs at checkout", Status: service.TriagePromoted, CardID: 107, UpdatedAt: now, Summary: "Track the rounding fix in one task."},
		service.TriageItem{ID: 5, Project: pid, SourceID: "errors", Title: "Duplicate alert from staging", Status: service.TriageDismissed, UpdatedAt: now - 60000, Summary: "The production checkout is unaffected."})
	for i := range 500 {
		b.state.TriageItems = append(b.state.TriageItems, service.TriageItem{ID: uint64(i + 6), Project: pid, SourceID: "repo", Title: fmt.Sprintf("Archived request %d", i), Status: service.TriageDismissed, UpdatedAt: now - 86400000 - int64(i)})
	}
	b.intake = nil
	b.invalidate()
	click(tr("tasks_queue_processed"))
	frame()
	checkFilters()
	if !tt.HasText("Coupon total differs at checkout") || tt.HasText("Archived request 499") {
		t.Fatal("unexpected processed list viewport")
	}
	b.state.TriageItems = b.state.TriageItems[:5]
	b.intake = nil
	b.invalidate()
	frame()
	click(tr("tasks_sources_title"))
	frame()
	var search, filter, addSource ui.AccessInfo
	searchOK, filterOK, addOK := false, false, false
	for _, entry := range tt.AccessAll() {
		if entry.Bounds.Y < 40 || entry.Bounds.Y > 90 {
			continue
		}
		if entry.Role == ui.RoleTextField && entry.Name == tr("tasks_queue_search") {
			search, searchOK = entry, true
		}
		if entry.Role == ui.RoleMenuButton && entry.Name == tr("tasks_queue_all_contacts") {
			filter, filterOK = entry, true
		}
		if entry.Role == ui.RoleButton && entry.Name == tr("tasks_sources_add") {
			addSource, addOK = entry, true
		}
	}
	closeEnough := func(a, b float32) bool {
		if a > b {
			return a-b <= 1
		}
		return b-a <= 1
	}
	if !searchOK || !filterOK || !addOK || search.Bounds.W < 60 || filter.Bounds.W < 60 || !closeEnough(search.Bounds.X+search.Bounds.W+6, filter.Bounds.X) || !closeEnough(filter.Bounds.X+filter.Bounds.W+6, addSource.Bounds.X) {
		t.Fatalf("source search and filter should sit immediately to the left of the add button: search=%+v filter=%+v add=%+v texts=%v", search.Bounds, filter.Bounds, addSource.Bounds, tt.Texts())
	}
	checkTools("tasks_sources_delete", "tasks_subscription_edit", "tasks_sources_poll_now", "tasks_subscription_pause", "tasks_feedback_view")
	click(tr("tasks_sources_add"))
	frame()
	if !tt.HasText(tr("tasks_collect")) {
		t.Fatal(tt.Texts())
	}
}
