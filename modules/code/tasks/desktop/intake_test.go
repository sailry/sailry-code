package desktop

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestIntakeWorkspace(t *testing.T) {
	b, _ := boardViewFor(nil)
	first, second := protocol.ProjectID{1}, protocol.ProjectID{2}
	role := protocol.RoleID{9}
	snapshot := &sdkproto.Snapshot{Projects: []protocol.Project{{ID: first, Name: "API"}, {ID: second, Name: "Web"}}, Roles: []protocol.RoleProfile{{ID: role, Name: "Support"}}}
	var provider string
	b.services = view.Services{
		Node:     protocol.NodeID{1},
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) { return snapshot, true },
		Prepare:  func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
		Execute: func(context.Context, protocol.Request) (protocol.Output, error) {
			t.Fatal("unexpected execution")
			return protocol.Output{}, nil
		},
		OpenConnectorAccount: func(_ protocol.NodeID, kind string, _ func()) bool { provider = kind; return true },
	}
	b.fetching = true
	src := service.ProjectSource{ID: "feed", Name: "Tickets", Kind: service.SourceKindPlugin, PackageID: "acme.tickets", Target: "bugs", Enabled: true, Project: first, AdditionalProjects: []protocol.ProjectID{second}, SubscriptionContact: "role:" + role.String()}
	b.state.Sources = []service.ProjectSource{src, {ID: "chat", Kind: service.SourceKindPlugin, TargetRecipient: "team:default"}}
	b.state.TriageItems = []service.TriageItem{{ID: 1, Project: first, Title: "Checkout", Summary: "Missing total", SourceID: src.ID, Status: service.TriageOpen, UpdatedAt: time.Now().UnixMilli()}}
	b.state.Inbox = []service.InboxItem{{ID: 1, Kind: service.InboxDecision, TriageID: 1, State: service.InboxOpen}, {ID: 2, Kind: service.InboxBrief, State: service.InboxOpen}, {ID: 3, Title: "Review order", Kind: service.InboxReview, State: service.InboxOpen}}
	if n := pendingCount(b.state); n != 2 {
		t.Fatalf("count %d", n)
	}
	v := intakeWindow{b: b, tab: pendingTab, folded: map[string]bool{}}
	var d *sourcesDialogState
	var p *promotion
	catalog := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Key("main").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() { v.render(c) })
			ui.Column().Key("details").Style(style.Width(400), style.Height(style.Fill)).Children(func() { v.details(c) })
		})
		d = sourcesDialogOf(c)
		p = promotionOf(c)
	}, 1280, 900)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tr := func(key string) string { return catalog.In("zh-CN", key) }
	frame := func() { tt.Frame(); tt.Advance(time.Second); tt.Frame() }
	click := func(label string) {
		t.Helper()
		el, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || el.Bounds.W <= 0 {
			t.Fatalf("missing %s in %v", label, tt.Texts())
		}
		tt.ClickAt(el.Bounds.Center())
		frame()
	}
	frame()
	if !tt.HasText("Checkout") || !tt.HasText("Tickets") {
		t.Fatal(tt.Texts())
	}
	filter, ok := tt.AccessByRole(ui.RoleMenuButton, tr("tasks_queue_all_sources"))
	if !ok || filter.Bounds.X+filter.Bounds.W != 1280-400-kit.PanelInset {
		t.Fatalf("expected inbox filters at right panel inset, got %+v", filter.Bounds)
	}
	click(tr("tasks_feedback_promote"))
	if !p.open || !tt.HasText(tr("tasks_queue_execute")) || p.owner != src.SubscriptionContact {
		t.Fatal(tt.Texts())
	}
	click("Web")
	if len(p.selected) != 2 {
		t.Fatalf("promotion selection %v", p.selected)
	}
	click(tr("tasks_charter_cancel"))
	click(tr("tasks_queue_confirm"))
	if len(v.rows) != 1 || !tt.HasText("Review order") {
		t.Fatal(tt.Texts())
	}
	v.switchTab(sourcesTab)
	frame()
	if len(v.rows) != 1 || v.rows[0].key != src.ID {
		t.Fatal("unexpected source list")
	}
	add, ok := tt.AccessByRole(ui.RoleButton, tr("tasks_sources_add"))
	if !ok || add.Bounds.X+add.Bounds.W != 1280-400-kit.PanelInset {
		t.Fatalf("expected add source at right panel inset, got %+v", add.Bounds)
	}
	click(tr("tasks_sources_add"))
	if !d.open || !tt.HasText(tr("tasks_queue_scope")) {
		t.Fatal(tt.Texts())
	}
	click("API")
	if len(d.selected) != 1 || d.selected[0] != first {
		t.Fatal("source scope")
	}
	click(tr("tasks_queue_add_account"))
	if provider != "github" || !d.open || len(d.selected) != 1 {
		t.Fatalf("draft lost: %q, %v", provider, d.selected)
	}

	for _, kind := range []service.SourceKind{service.SourceKindTencentDocs, service.SourceKindDingTable, service.SourceKindWeComTable} {
		if !slices.Contains(engineeringSourceKinds, kind) {
			t.Fatalf("missing table source %s", kind)
		}
		d.changeKind(kind)
		d.advanced, d.commentOnDone = true, true
		d.fields.bump()
		frame()
		if !tt.HasText(tr("tasks_source_"+string(kind))) || !tt.HasText(tr("tasks_table_field")) || tt.HasText(tr("tasks_sources_two_way_close")) {
			t.Fatalf("invalid table editor for %s: %v", kind, tt.Texts())
		}
		click(tr("tasks_queue_add_account"))
		if !d.open || provider != kind.Provider() || len(d.selected) != 1 {
			t.Fatal("wrong table account or lost draft", provider)
		}
	}
}

// Mount only the details pane so the list poll cannot deliver a fresh copy
// between clicks. The scheduler returns its new revision with each save.
func TestReportActionsBeforeListRefresh(t *testing.T) {
	b, _ := boardViewFor(nil)
	b.fetching = true
	plan := service.ReportPlan{ID: "daily", Revision: 1, Name: "Daily brief", Frequency: "daily", Timezone: "UTC"}
	v := intakeWindow{b: b, tab: plansTab}
	v.reports.data.Plans = []service.ReportPlan{plan}
	b.services = view.Services{
		Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(protocol.NodeID{1}, cmd) },
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			call := req.Command.Data.(*protocol.NativeModuleCall)
			var next service.ReportPlan
			if err := json.Unmarshal(call.Input, &next); err != nil {
				t.Fatal(err)
			}
			if call.Action != "project_report_save" || next.ID != plan.ID || next.Revision != plan.Revision || next.Paused == plan.Paused {
				t.Fatalf("%s sent %+v after %+v", call.Action, next, plan)
			}
			plan = next
			plan.Revision++
			raw, err := json.Marshal(plan)
			return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, err
		},
	}
	catalog := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			v.indexReports(c)
			v.details(c)
		})
	}, 400, 740)
	defer tt.Close()
	tt.SetLocale("en")
	for _, key := range []string{"tasks_plan_pause", "tasks_plan_resume"} {
		btn, ok := tt.AccessByRole(ui.RoleButton, catalog.In("en", key))
		if !ok || btn.Disabled || btn.Offscreen {
			t.Fatalf("missing enabled %s before list refresh: %v", key, tt.Texts())
		}
		tt.ClickAt(btn.Bounds.Center())
		tt.Frame()
	}
	if plan.Revision != 3 || plan.Paused || *v.reports.plans[0].plan != plan {
		t.Fatalf("scheduler and displayed plan disagree: %+v, %+v", plan, v.reports.plans[0].plan)
	}
}

func TestReportTemplates(t *testing.T) {
	catalog := i18n.New(Locales)
	for _, locale := range []string{"en", "zh-CN"} {
		tr := func(key string) string { return catalog.In(locale, key) }
		base := service.ReportPlan{Bot: "role:sender", Timezone: "America/New_York", Project: protocol.ProjectID{3}}
		d := reportEditor{draft: base}
		for _, tpl := range reportTemplates {
			d.applyTemplate(tpl, tr)
			p := d.draft
			if p.Bot != base.Bot || p.Timezone != base.Timezone || p.Project != base.Project || tr(tpl.key+"_hint") == tpl.key+"_hint" {
				t.Fatalf("%s %s scope or description: %+v", locale, tpl.key, p)
			}
			if tpl.key == "tasks_template_custom" {
				if p.Name != "" || p.Instructions != "" {
					t.Fatal("custom report must start blank")
				}
				continue
			}
			if p.Name == "" || p.Name == tpl.key || p.Instructions == "" || p.Instructions == tpl.key+"_instructions" || len(p.Instructions) > 4096 {
				t.Fatalf("%s %s: missing template copy", locale, tpl.key)
			}
			if tpl.hours != 0 && (d.frequency != 2 || d.interval != "4" || p.Hours != 4) || tpl.weekday != 0 && (d.frequency != 1 || p.Weekday != tpl.weekday) || tpl.hours == 0 && tpl.weekday == 0 && d.frequency != 0 || p.Hour != tpl.hour || p.Minute != tpl.minute {
				t.Fatalf("%s schedule: %+v", tpl.key, d)
			}
		}
		d.draft.ID, d.draft.Name, d.draft.Instructions = "saved", "My report", "Keep these instructions"
		before := d.draft
		d.applyTemplate(reportTemplates[0], tr)
		if d.draft != before {
			t.Fatal("edited an existing report")
		}
	}
}

func TestInboxNewestFirst(t *testing.T) {
	old := time.Date(2026, 12, 15, 20, 0, 0, 0, time.Local).UnixMilli()
	newer := old + 86400000
	st := service.CommandCenterState{
		TriageItems: []service.TriageItem{
			{ID: 1, Status: service.TriageOpen, FirstSeenAt: newer, UpdatedAt: old},
			{ID: 2, Status: service.TriageOpen, FirstSeenAt: newer, UpdatedAt: newer},
			{ID: 3, Status: service.TriageOpen, FirstSeenAt: newer, UpdatedAt: newer},
			{ID: 4, Status: service.TriageDismissed, UpdatedAt: newer},
		},
		Inbox: []service.InboxItem{
			{ID: 5, State: service.InboxOpen, CreatedAt: old},
			{ID: 6, State: service.InboxOpen, CreatedAt: newer},
			{ID: 7, State: service.InboxDismissed, CreatedAt: old, ResolvedAt: newer + 1},
		},
	}
	for tab, want := range map[string][]string{
		pendingTab: {"triage/2", "triage/3", "triage/1"}, confirmTab: {"notice/6", "notice/5"}, processedTab: {"notice/7", "triage/4"},
	} {
		var got []string
		for _, r := range intakeRows(st, tab) {
			got = append(got, r.key)
			if r.day != dayKey(r.at) {
				t.Fatalf("wrong date group: %s", r.day)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s order %v, want %v", tab, got, want)
		}
	}
}
