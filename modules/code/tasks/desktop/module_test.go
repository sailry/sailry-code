package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	sdkproto "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestModuleRegistersResourcesLocalesAndBlocks(t *testing.T) {
	store := service.NewStore(t.TempDir())
	assembly := native.Assemble(Module(boardForTestStore(store)))

	if PageID != bot.PageID {
		t.Fatalf("PageID = %q, want %q", PageID, bot.PageID)
	}
	if len(assembly.WorkspacePages) != 1 || assembly.WorkspacePages[0].Page != intakePageID || !assembly.WorkspacePages[0].HideRail {
		t.Fatalf("tasks module should register the sidebar-only inbox, got %d", len(assembly.WorkspacePages))
	}
	for _, kind := range []native.PanelKind{panelKindTimeline, panelKindFeedback} {
		if !assembly.HasPanelResource(kind) {
			t.Fatalf("missing panel resource %q", kind)
		}
	}
	for _, kind := range []native.PanelKind{panelKindTaskDetail, panelKindSession} {
		if assembly.HasPanelResource(kind) {
			t.Fatalf("dynamic panel tab %q must not be registered as a picker resource", kind)
		}
	}
	markdownBlocks := native.NewPreview(assembly).MarkdownBlockNames()
	if !slices.Contains(markdownBlocks, "report") {
		t.Fatalf("markdown blocks = %v, want report", markdownBlocks)
	}
	catalog := i18n.New(assembly.Locales...)
	for _, lang := range []string{"en", "zh-CN"} {
		for _, key := range []string{
			"tasks_composer_placeholder",
			"tasks_tab_tasks",
			"tasks_checks_title",
			"tasks_waiting",
			"tasks_running",
			"tasks_prompt_today",
			"tasks_charter_checks",
			"tasks_sources_title",
			"tasks_report_done",
			"tasks_report_doing",
			"tasks_report_risks",
			"tasks_report_next",
		} {
			if got := catalog.In(lang, key); got == key {
				t.Errorf("locale %s missing key %q", lang, key)
			}
		}
		if got := catalog.In(lang, "tasks_detail_title", "id", 5); strings.ContainsAny(got, "{}") {
			t.Errorf("locale %s tasks_detail_title left raw braces: %q", lang, got)
		}
		if got := catalog.In(lang, "tasks_sources_count", "count", 3); strings.ContainsAny(got, "{}") {
			t.Errorf("locale %s tasks_sources_count left raw braces: %q", lang, got)
		}
	}
}

func TestLocalesHaveNoDoubleBraces(t *testing.T) {
	entries, err := fs.ReadDir(Locales, "locales")
	if err != nil {
		t.Fatalf("ReadDir locales: %v", err)
	}
	for _, entry := range entries {
		data, err := fs.ReadFile(Locales, "locales/"+entry.Name())
		if err != nil {
			t.Fatalf("ReadFile %s: %v", entry.Name(), err)
		}
		if strings.Contains(string(data), "{{") || strings.Contains(string(data), "}}") {
			t.Errorf("%s contains double-brace placeholders; Harness i18n uses single {var}", entry.Name())
		}
	}
}

func TestBotSlotsRealProjectNamesClickableTasksAndDialogs(t *testing.T) {
	store := service.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{1, 2, 3}
	team := protocol.NewTeamID()
	contactKey := "team:" + team.String()
	sess := protocol.SessionID{42}

	item, err := store.Create(service.Draft{
		Title:   "Refactor parser",
		Project: proj,
		Target:  contactKey,
		Owner:   contactKey,
		Session: sess,
	})
	if err != nil {
		t.Fatalf("Create task: %v", err)
	}
	if _, err := store.Move(item.ID, item.Revision, service.InProgress); err != nil {
		t.Fatalf("Move task: %v", err)
	}
	if _, err := store.SaveCharter(service.Charter{
		Project: proj,
		Lead:    contactKey,
		Goal:    "Keep parser fast and clean",
		Health:  service.HealthOnTrack,
	}, 0); err != nil {
		t.Fatalf("SaveCharter: %v", err)
	}

	var openedTabs []view.PanelTabSpec
	services := view.Services{
		Node: nodeID,
		Snapshot: func(id protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{
				Projects: []protocol.Project{
					{ID: proj, Name: "Harbor API"},
				},
				Teams: []protocol.TeamProfile{
					{ID: team, Name: "Default Group"},
				},
			}, true
		},
		OpenPanelTab: func(spec view.PanelTabSpec) bool {
			openedTabs = append(openedTabs, spec)
			return true
		},
	}

	bv, router := boardViewFor(store)
	bv.attachSlotContext(services, nil)

	badge := bv.decorateSidebarItem(nil, bot.ContactView{Key: contactKey, SessionID: sess})
	if !badge.Running || badge.Failed || badge.WaitingCount != 0 {
		t.Fatalf("unexpected sidebar badge: %+v", badge)
	}

	if opts := BotOptions(boardForTestStore(store)); len(opts) == 0 {
		t.Fatal("BotOptions returned empty slice")
	}

	catalog := i18n.New(Locales)
	var renderedSections []bot.InspectorSection
	var renderedStats []bot.ProfileStat
	var renderedMeta *bot.OverviewMeta
	var renderedPrompts int
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		sctx := bot.SlotContext{
			Node:     nodeID,
			CanWrite: true,
			Services: services,
			Contact:  bot.ContactView{Key: contactKey, Kind: "group", SessionID: sess},
		}
		ui.Column().Key("root").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				renderedMeta = bv.buildOverviewMeta(c, sctx)
				bv.renderAboveChatChips(c, sctx)
				renderedSections = bv.buildInspectorSections(c, sctx)
				for _, sec := range renderedSections {
					ui.Column().Key(sec.ID).Style(style.Width(style.Fill)).Children(func() {
						if sec.ID == "tasks" {
							sec.Actions(c, func() {})
						}
						sec.Render(c, func() {})
					})
				}
				renderedStats = bv.buildProfileStats(c, sctx)
				renderedPrompts = len(bv.buildPromptStarters(c, sctx.Contact))
			})
			renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
		})
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tester.Close)
	tester.SetLocale("en")
	tester.Frame()

	if _, ok := tester.AccessByRole(ui.RoleButton, "New task"); ok {
		t.Fatal("task inspector must not offer manual creation")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "View in timeline"); !ok {
		t.Fatal("missing task timeline action")
	}
	// OverviewMeta uses icons.Tasks and reflects active running task.
	if renderedMeta == nil || renderedMeta.Icon != icons.Tasks || !renderedMeta.Active || renderedMeta.Badge != 1 {
		t.Fatalf("unexpected OverviewMeta: %+v", renderedMeta)
	}
	if len(renderedSections) != 3 || renderedSections[1].ID != "subscriptions" || renderedSections[2].ID != "feedback" {
		t.Fatalf("unexpected inspector sections: %+v", renderedSections)
	}
	if renderedSections[0].Order != 10 || renderedSections[0].GroupOnly || renderedSections[0].Empty {
		t.Fatalf("unexpected tasks section metadata: %+v", renderedSections[0])
	}
	// Real project name must render, never raw UUID!
	// Also verify renderAboveChatChips does not render any floating #T- chips above chat.
	chipTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		bv.renderAboveChatChips(c, bot.SlotContext{
			Node:     nodeID,
			CanWrite: true,
			Services: services,
			Contact:  bot.ContactView{Key: contactKey, Kind: "group", SessionID: sess},
		})
	}, 900, 200, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(chipTester.Close)
	chipTester.SetLocale("en")
	chipTester.Frame()
	if chipTester.HasText("#T-1") || chipTester.HasText("Implement auth") {
		t.Fatalf("renderAboveChatChips unexpectedly rendered floating task chips: %q", chipTester.Texts())
	}
	if !tester.HasText("Harbor API") {
		t.Fatal("Task details did not render real project name 'Harbor API'")
	}
	if tester.HasText(proj.String()) {
		t.Fatalf("UI leaked raw project UUID %q", proj.String())
	}
	// Clicking a task row opens the task detail panel via services.OpenPanelTab.
	if btn, ok := tester.AccessByRole(ui.RoleButton, "Refactor parser"); !ok {
		t.Fatal("missing clickable task row button 'Refactor parser'")
	} else {
		tester.ClickAt(btn.Bounds.Center())
		tester.Frame()
	}
	if len(openedTabs) == 0 || openedTabs[0].Kind != string(panelKindTaskDetail) || !openedTabs[0].OwnsInset {
		t.Fatalf("clicking task row did not open task detail panel: %+v", openedTabs)
	}
	if len(renderedStats) != 2 || renderedStats[1].Value != "1" {
		t.Fatalf("unexpected profile stats: %+v", renderedStats)
	}
	if renderedPrompts != 4 {
		t.Fatalf("prompt starters = %d, want 4", renderedPrompts)
	}
}

func TestEmptyBotTasksSectionReportsEmpty(t *testing.T) {
	store := service.NewStore(t.TempDir())
	bv, _ := boardViewFor(store)
	catalog := i18n.New(Locales)
	var sections []bot.InspectorSection
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		contact := bot.ContactView{Key: "role:" + protocol.NewRoleID().String(), Kind: "bot"}
		ui.Dynamic(func() { sections = bv.buildInspectorSections(c, bot.SlotContext{Contact: contact}) })
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tester.Close)
	tester.SetLocale("en")
	tester.Frame()

	if len(sections) != 3 || !sections[0].Empty || sections[1].GroupOnly || sections[2].GroupOnly {
		t.Fatalf("empty 1-on-1 bot should mark tasks Empty=true and show subscriptions and feedback, got %+v", sections)
	}
}

func TestSourceDialogLabels(t *testing.T) {
	store := service.NewStore(t.TempDir())
	proj := protocol.ProjectID{7, 8, 9}
	bv, _ := boardViewFor(store)
	bv.attachSlotContext(view.Services{
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: proj, Name: "Beacon Docs"}}}, true
		},
	}, nil)

	catalog := i18n.New(Locales, os.DirFS("testdata"))
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		if !sourcesDialogOf(c).open {
			bv.editSource(c, nil, service.LeadBot)
		}
		renderSourcesDialog(c, bv)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-CN")
	tester.Frame()

	zh := func(key string) string { return catalog.In("zh-CN", key) }
	for _, key := range []string{"tasks_subscription_add", "tasks_sources_add", "tasks_handling"} {
		want := zh(key)
		if !tester.HasText(want) {
			t.Errorf("sources dialog missing expected text %q", want)
		}
	}
	if !tester.HasText("Beacon Docs") {
		t.Errorf("sources dialog did not offer the live project")
	}

	// Verify engineering sources list excludes generic IM channels.
	for _, k := range engineeringSourceKinds {
		if k.Channel() {
			t.Fatalf("engineeringSourceKinds unexpectedly contains IM channel kind %q", k)
		}
	}
}

func TestParseTaskTokens(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want uint64
		ok   bool
	}{
		{"#T-1", 1, true},
		{"T-2", 2, true},
		{"3", 3, true},
		{"#t-42", 42, true},
		{"", 0, false},
		{"abc", 0, false},
	} {
		got, ok := parseTaskToken(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("parseTaskToken(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestPanelPickerResourcesScopeAndOrder(t *testing.T) {
	botState := &native.PanelState{Scope: "page/" + string(PageID) + "#bot:node-1:role:role-1"}
	groupState := &native.PanelState{Scope: "page/" + string(PageID) + "#bot:node-1:team:team-1"}
	otherState := &native.PanelState{Scope: "page/page:conversation"}

	if !isBotChatPanelScope(botState) || !isBotChatPanelScope(groupState) || isBotChatPanelScope(otherState) {
		t.Fatal("isBotChatPanelScope did not match bot/group scopes strictly")
	}
	if got := scopeContactKey(botState.Scope); got != "role:role-1" {
		t.Fatalf("scopeContactKey(bot) = %q, want role:role-1", got)
	}
	if got := scopeContactKey(groupState.Scope); got != "team:team-1" {
		t.Fatalf("scopeContactKey(group) = %q, want team:team-1", got)
	}
}

func TestOpenSessionEmbedsInRightPanelWithoutJumping(t *testing.T) {
	store := service.NewStore(t.TempDir())
	bv, router := boardViewFor(store)
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	sessID := protocol.SessionID{3}
	_, err := store.Create(service.Draft{
		Title:       "Fix seat race",
		Node:        nodeID,
		Project:     proj,
		Description: "`TestReserveSeat` fails intermittently.",
		Owner:       "role:bot-1",
		Session:     sessID,
	})
	if err != nil {
		t.Fatal(err)
	}

	var openedTabs []view.PanelTabSpec
	openSessionCalls := 0
	mountedCalls := 0
	bv.attachSlotContext(view.Services{
		Node:      nodeID,
		Connected: func() bool { return true },
		OpenPanelTab: func(spec view.PanelTabSpec) bool {
			openedTabs = append(openedTabs, spec)
			return true
		},
		OpenSession: func(protocol.NodeID, protocol.SessionID) {
			openSessionCalls++
		},
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			mountedCalls++
			return view.Conversation{
				Render: func(c *ui.Context) {
					ui.Text("Embedded session transcript").Key("mounted-session")
				},
				Close: func() {},
			}
		},
	}, nil)

	router.openSession(nodeID, sessID)
	if openSessionCalls != 0 {
		t.Fatalf("openSession jumped to full page (%d calls), want embedded panel tab", openSessionCalls)
	}
	if len(openedTabs) != 1 || openedTabs[0].Kind != string(panelKindSession) {
		t.Fatalf("openedTabs = %+v, want single embedded session tab", openedTabs)
	}

	cat := i18n.New(Locales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		openedTabs[0].Render(c)
	}, 420, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if mountedCalls != 1 || !tt.HasText("Embedded session transcript") {
		t.Fatalf("embedded session tab did not mount conversation: mounted=%d texts=%v", mountedCalls, tt.Texts())
	}

	// Verify Task Detail renders Markdown without raw backticks.
	ttDetail := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 460, 640)
	t.Cleanup(ttDetail.Close)
	ttDetail.SetLocale("en")
	ttDetail.Frame()
	if !ttDetail.HasText("TestReserveSeat") {
		t.Fatalf("task detail missing rendered Markdown code span: %v", ttDetail.Texts())
	}
	if ttDetail.HasText("`TestReserveSeat`") {
		t.Fatalf("task detail leaked raw Markdown backticks: %v", ttDetail.Texts())
	}
}

func TestTaskDetailCriteriaAndTimelineHaveNoCountsAndLocalizedRecords(t *testing.T) {
	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{
		Title:              "Fix booking race",
		Owner:              "role:demo",
		AcceptanceCriteria: []string{"Eliminate race window", "Add 64-goroutine test"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := store.Move(item.ID, item.Revision, service.InProgress); err != nil {
		t.Fatalf("Move: %v", err)
	}
	bv, router := boardViewFor(store)
	bv.records[item.ID] = &taskRecordCache{
		loaded: true,
		records: []service.TaskRecord{
			{ItemID: item.ID, Kind: service.RecordCreated, At: item.CreatedAt},
			{ItemID: item.ID, Kind: service.RecordNodeWork, Text: "Verified mutex boundary", At: item.UpdatedAt},
			{ItemID: item.ID, Kind: service.RecordEdited, At: item.UpdatedAt},
		},
	}
	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 460, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()

	for _, want := range []string{cat.In("zh-CN", "tasks_detail_criteria"), cat.In("zh-CN", "tasks_detail_timeline"), cat.In("zh-CN", "tasks_record_created"), cat.In("zh-CN", "tasks_record_execution"), cat.In("zh-CN", "tasks_record_edited"), "Verified mutex boundary"} {
		if !tt.HasText(want) {
			t.Errorf("task detail missing %q in %v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"created", "edited", "moved", "node_work"} {
		if tt.HasText(unwanted) {
			t.Errorf("task detail leaked raw record kind %q in %v", unwanted, tt.Texts())
		}
	}
	if _, ok := tt.AccessByRole(ui.RoleList, cat.In("zh-CN", "tasks_detail_timeline")); !ok {
		t.Fatalf("missing RoleList timeline: %+v", tt.AccessAll())
	}
}

func TestTaskDetailPinnedActionsAndSections(t *testing.T) {
	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{
		Title:              "Fix concurrent reservations",
		Owner:              "role:demo",
		Description:        "Repeated seat writes",
		AcceptanceCriteria: []string{"Check the transaction", "Run the race detector"},
	})
	if err != nil {
		t.Fatal(err)
	}
	item.Status = service.InReview
	item.PreReviewStatus = service.PreReviewPassed
	item.OwnerAsk = "Approve this change?"
	item.OwnerAction = service.OwnerActionConfirm
	item.Delivery = "Tests passed"
	b, r := boardViewFor(store)
	b.snapshot()
	b.state.Items = []service.Item{item}
	records := make([]service.TaskRecord, 16)
	for i := range records {
		records[i] = service.TaskRecord{ItemID: item.ID, Kind: service.RecordProgress, Text: fmt.Sprintf("Update %d", i)}
	}
	b.records[item.ID] = &taskRecordCache{loaded: true, records: records}
	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, b, r, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 320, 530, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	frame := func() {
		for range 3 {
			tt.Frame()
		}
	}
	frame()
	action := func() ui.Rect {
		t.Helper()
		btn, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_menu_confirm"))
		if !ok || btn.Offscreen || btn.Bounds.Y+btn.Bounds.H > 530 || btn.Bounds.Y < 450 {
			t.Fatalf("expected pinned action: %+v", btn)
		}
		return btn.Bounds
	}
	before := action()
	cancel, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_menu_cancel"))
	if !ok || cancel.Bounds.X <= 14 || before.W > 130 || before.H != 32 || cancel.Bounds.Y != before.Y || cancel.Bounds.X+cancel.Bounds.W+8 != before.X || before.X+before.W != 306 || !tt.HasText(cat.In("zh-CN", "tasks_detail_summary_ready")) {
		t.Fatalf("wrong footer or missing review status: %+v %v", before, tt.Texts())
	}
	for _, expanded := range []bool{true, false} {
		heading, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_detail_criteria"))
		if !ok || heading.Expanded != expanded || tt.HasText("Check the transaction") != expanded {
			t.Fatalf("criteria expanded=%v: %v", expanded, tt.Texts())
		}
		tt.ClickAt(ui.Point{X: heading.Bounds.X + 10, Y: heading.Bounds.Y + 10})
		frame()
	}
	for _, delta := range []float32{2000, -2000} {
		tt.Scroll(ui.Point{X: 120, Y: 300}, 0, delta)
		frame()
		if after := action(); after != before {
			t.Fatalf("action moved from %+v to %+v", before, after)
		}
		compact := false
		for _, n := range tt.AccessAll() {
			if n.Role == ui.RoleText && n.Name == item.Title && n.Bounds.Y >= 0 && n.Bounds.Y < 44 {
				compact = true
			}
		}
		if compact != (delta > 0) {
			t.Fatalf("unexpected compact title after scrolling by %v: %v", delta, tt.Texts())
		}
	}
}

func TestTaskDialogActions(t *testing.T) {
	for _, locale := range []string{"en", "zh-CN"} {
		for _, width := range []int{320, 960} {
			t.Run(fmt.Sprintf("%s/%d", locale, width), func(t *testing.T) {
				b, _ := boardViewFor(service.NewStore(t.TempDir()))
				b.snapshot()
				b.state.Items = []service.Item{{ID: 5, Owner: "role:demo", Title: "Review reservations", UpdatedAt: 1700000000000, AcceptanceCriteria: service.Criteria(strings.Repeat("Criterion\n", 19) + "Final criterion"), Status: service.InReview, PreReviewStatus: service.PreReviewPassed, OwnerAction: service.OwnerActionConfirm, OwnerAsk: "Approve this change?"}}
				b.records[5] = &taskRecordCache{loaded: true}
				v := &intakeWindow{b: b, modal: 5}
				cat := i18n.New(Locales)
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					i18n.Bind(c, cat)
					theme.Apply(c, "", theme.Dark)
					v.renderTaskDialog(c)
				}, float32(width), float32(500), ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
				t.Cleanup(tt.Close)
				tt.SetLocale(locale)
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				button := func(key string) ui.Rect {
					t.Helper()
					btn, ok := tt.AccessByRole(ui.RoleButton, cat.In(locale, key))
					if !ok || btn.Offscreen || btn.Disabled {
						t.Fatalf("missing %s: %+v", key, tt.AccessAll())
					}
					return btn.Bounds
				}
				closeBtn, cancel, confirm := button("close"), button("tasks_menu_cancel"), button("tasks_menu_confirm")
				var closeCount int
				for _, node := range tt.AccessAll() {
					if node.Role == ui.RoleButton && node.Name == cat.In(locale, "close") {
						closeCount++
					}
				}
				if closeBtn.W != 28 || closeBtn.Y > 45 || closeCount != 1 {
					t.Fatalf("expected only a top-right close icon: %v", closeBtn)
				}
				right := closeBtn.X + closeBtn.W - confirm.X - confirm.W
				adjacent := cancel.Y == confirm.Y && cancel.X+cancel.W+8 == confirm.X
				wrapped := cancel.Y+cancel.H+8 == confirm.Y && cancel.X+cancel.W == confirm.X+confirm.W
				if cancel.H != 32 || confirm.H != 32 || confirm.W > 180 || right < 0 || right > 8 ||
					confirm.Y < 420 || confirm.Y > 432 || cancel.X < 24 || !(adjacent || width == 320 && wrapped) {
					t.Fatalf("unexpected dialog buttons: close=%v cancel=%v confirm=%v", closeBtn, cancel, confirm)
				}
				if width == 960 {
					title := func() ui.Rect {
						t.Helper()
						var rect ui.Rect
						count := 0
						for _, n := range tt.AccessAll() {
							if n.Role == ui.RoleText && n.Name == "Review reservations" {
								count++
								rect = n.Bounds
							}
						}
						if count != 1 || rect.Y < closeBtn.Y+closeBtn.H || rect.Y > closeBtn.Y+70 {
							t.Fatalf("expected a single fixed title, got %d at %v", count, rect)
						}
						return rect
					}
					header := title()
					prop, ok := tt.AccessByRole(ui.RoleText, cat.In(locale, "tasks_queue_updated"))
					if !ok || prop.Offscreen || prop.Bounds.X < header.X+header.W {
						t.Fatalf("missing properties beside title: %+v", prop)
					}
					lastVisible := false
					for _, dy := range []float32{1000, -1000} {
						tt.Scroll(ui.Point{X: float32(width / 2), Y: 230}, 0, dy)
						tt.Frame()
						tt.Advance(time.Second)
						tt.Frame()
						if last, ok := tt.AccessByRole(ui.RoleText, "Final criterion"); ok && !last.Offscreen && last.Bounds.Y+last.Bounds.H <= confirm.Y {
							lastVisible = true
						}
						current, ok := tt.AccessByRole(ui.RoleText, cat.In(locale, "tasks_queue_updated"))
						if !ok || current.Bounds != prop.Bounds || title() != header || button("close") != closeBtn || button("tasks_menu_confirm") != confirm {
							t.Fatal("scroll moved the task header or footer")
						}
					}
					if !lastVisible {
						t.Fatal("last criterion was unreachable while scrolling")
					}
				}
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if v.modal != 0 {
					t.Fatal("Escape left the task open")
				}
			})
		}
	}
}

func TestTaskDetailReportSectionsCollapseAndExpand(t *testing.T) {
	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{
		Title: "Audit workspace",
		Owner: "role:reviewer",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatalf("Move: %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InReview)
	if err != nil {
		t.Fatalf("Move(InReview): %v", err)
	}
	if _, _, err := store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Summary", "done", "", []service.TaskSection{
		{
			Title:   "P0 | Build break",
			Desc:    "Short summary shown by default",
			Content: "Full markdown detail body",
		},
	}); err != nil {
		t.Fatalf("CompletePreReviewStructuredWithDelta: %v", err)
	}
	bv, router := boardViewFor(store)

	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 460, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()

	if !tt.HasText("P0 | Build break") || !tt.HasText("Short summary shown by default") {
		t.Fatalf("collapsed report section missing title/desc: %v", tt.Texts())
	}
	if tt.HasText("Full markdown detail body") {
		t.Fatalf("report section content should be collapsed by default: %v", tt.Texts())
	}

	btn, ok := tt.AccessByRole(ui.RoleButton, "P0 | Build break")
	if !ok {
		t.Fatalf("missing toggle button for report section: %+v", tt.AccessAll())
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if !tt.HasText("Full markdown detail body") {
		t.Fatalf("clicking report section did not expand content: %v", tt.Texts())
	}

	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if tt.HasText("Full markdown detail body") {
		t.Fatalf("clicking report section again did not collapse content: %v", tt.Texts())
	}
}

func TestTaskDetailCancelDoesNotAcceptOrFillBotComposer(t *testing.T) {
	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{
		Title:       "Merge fix",
		Owner:       "team:group-1",
		SourceGroup: "team:group-1",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatalf("Move(InProgress): %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InReview)
	if err != nil {
		t.Fatalf("Move(InReview): %v", err)
	}
	if _, _, err := store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Ready", service.OwnerActionMerge, "Approve merge?", nil); err != nil {
		t.Fatalf("CompletePreReviewStructuredWithDelta: %v", err)
	}
	bv, router := boardViewFor(store)
	bv.setFillContactPrompt(func(_ protocol.NodeID, _, _ string) bool {
		t.Fatal("task actions must not fill the Bot composer")
		return false
	})

	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
		// Match the shell's top toast placement. MyGo's standalone default covers the footer.
		ui.ToastViewportBase(func(viewport ui.Element) { viewport.Style(style.Justify(style.Start), style.Align(style.Center)) }, func(toast ui.ToastParts) { toast.Root.Children(func() { ui.Text(toast.Title) }) })
	}, 460, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()

	mergeBtn, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_menu_merge"))
	if !ok {
		t.Fatalf("missing merge button: %+v", tt.AccessAll())
	}
	tt.ClickAt(mergeBtn.Bounds.Center())
	tt.Frame()

	if !tt.HasText(cat.In("zh-CN", "tasks_merge_unavailable")) {
		t.Fatal("missing explanation for unavailable merge")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_merge_confirm")); ok {
		t.Fatal("cannot confirm a merge without a branch and commit")
	}
	latest, found, err := store.Item(item.ID)
	if err != nil || !found || latest.Status != service.InReview {
		t.Fatalf("incomplete merge must not mutate task, got status=%s err=%v", latest.Status, err)
	}

	// Cancellation sits in the task footer beside the primary review action.
	cancelBtn, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_menu_cancel"))
	if !ok {
		t.Fatalf("missing footer cancel button: %+v", tt.AccessAll())
	}
	if _, found := tt.AccessByRole(ui.RoleMenuButton, cat.In("zh-CN", "tasks_detail_more")); found {
		t.Fatal("unexpected task detail overflow menu")
	}
	tt.ClickAt(cancelBtn.Bounds.Center())
	tt.Frame()
	latest, found, err = store.Item(item.ID)
	if err != nil || !found || latest.Status != service.Cancelled {
		t.Fatalf("expected cancel button to cancel task directly, got status=%s err=%v", latest.Status, err)
	}
}

func TestFillTaskPromptNormalizesContactAndFallsBackToCharterLead(t *testing.T) {
	store := service.NewStore(t.TempDir())
	projID := protocol.ProjectID{9}
	teamKey := "team:" + (protocol.TeamID{1}).String()
	if _, err := store.SaveCharter(service.Charter{Project: projID, Lead: teamKey}, 0); err != nil {
		t.Fatalf("SaveCharter: %v", err)
	}
	bv, _ := boardViewFor(store)
	var gotKey string
	bv.setFillContactPrompt(func(_ protocol.NodeID, contactKey, _ string) bool {
		gotKey = contactKey
		return true
	})

	if !bv.fillTaskPrompt(service.Item{Owner: "sailry"}, "hi") || gotKey != service.LeadBot {
		t.Fatalf("sailry owner normalized to %q, want %q", gotKey, service.LeadBot)
	}
	if !bv.fillTaskPrompt(service.Item{Owner: "self", Project: projID}, "hi") || gotKey != teamKey {
		t.Fatalf("charter lead fallback resolved to %q, want %s", gotKey, teamKey)
	}
}

func TestOpenSessionSkipsEmptyMountCacheAndIsolatesScopes(t *testing.T) {
	store := service.NewStore(t.TempDir())
	bv, router := boardViewFor(store)
	nodeID := protocol.NodeID{1}
	sessID := protocol.SessionID{2}

	mountCalls := 0
	var openedSpecs []view.PanelTabSpec
	var closedCount int
	bv.attachSlotContext(view.Services{
		Node: nodeID,
		MountConversation: func(view.ConversationSpec) view.Conversation {
			mountCalls++
			if mountCalls == 1 {
				// Simulate transiently unavailable node returning empty Conversation{}.
				return view.Conversation{}
			}
			return view.Conversation{
				Render: func(*ui.Context) {},
				Close:  func() { closedCount++ },
			}
		},
		OpenPanelTab: func(spec view.PanelTabSpec) bool {
			openedSpecs = append(openedSpecs, spec)
			return true
		},
	}, nil)

	bv.setActiveContact("team:alpha")
	router.openSession(nodeID, sessID)
	if mountCalls != 1 {
		t.Fatalf("mountCalls = %d, want 1", mountCalls)
	}
	// Retry after reconnect must remount instead of reusing the failed empty mount.
	router.openSession(nodeID, sessID)
	if mountCalls != 2 {
		t.Fatalf("retry after empty mount had mountCalls = %d, want 2", mountCalls)
	}
	// Switching to another contact scope must mount an isolated session tab key.
	bv.setActiveContact("team:beta")
	router.openSession(nodeID, sessID)
	if mountCalls != 3 {
		t.Fatalf("different scope mountCalls = %d, want 3", mountCalls)
	}
	if openedSpecs[1].Key == openedSpecs[2].Key {
		t.Fatalf("expected distinct scoped tab keys, both were %q", openedSpecs[1].Key)
	}
	// Closing beta's tab must close only beta's mounted conversation, not alpha's.
	openedSpecs[2].OnClose()
	if closedCount != 1 {
		t.Fatalf("closedCount = %d, want 1", closedCount)
	}
	bv.setActiveContact("team:alpha")
	router.openSession(nodeID, sessID)
	if mountCalls != 3 {
		t.Fatalf("alpha cached mount was unexpectedly evicted when beta closed: mountCalls=%d", mountCalls)
	}
}

func TestWaitingTaskRowPlacesNoteOnOwnLineAboveMeta(t *testing.T) {
	store := service.NewStore(t.TempDir())
	projID := protocol.ProjectID{5}
	item, err := store.Create(service.Draft{
		Project:     projID,
		Title:       "Fix seven desktop review issues",
		Owner:       "team:group-1",
		SourceGroup: "team:group-1",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	item, _ = store.Move(item.ID, item.Revision, service.InProgress)
	item, _ = store.Move(item.ID, item.Revision, service.InReview)
	item, _, err = store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Ready", service.OwnerActionMerge, "Approve merging the isolated branch?", nil)
	if err != nil {
		t.Fatalf("pre-review: %v", err)
	}
	bv, router := boardViewFor(store)
	bv.attachSlotContext(view.Services{
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{
				Projects: []protocol.Project{{ID: projID, Name: "sailry-code-product"}},
				Teams:    []protocol.TeamProfile{{ID: protocol.TeamID{1}, Name: "Development"}},
			}, true
		},
	}, nil)

	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() {
			renderTaskGroups(c, bv, router, "team:group-1", []service.Item{item}, nil, nil, nil, nil, nil, false)
		})
	}, 320, 420, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-CN")
	tt.Frame()

	texts := tt.Texts()
	noteIdx, projIdx := -1, -1
	for i, s := range texts {
		if s == "Approve merging the isolated branch?" && noteIdx < 0 {
			noteIdx = i
		}
		if s == "sailry-code-product" && projIdx < 0 {
			projIdx = i
		}
	}
	if noteIdx < 0 || projIdx < 0 || noteIdx >= projIdx {
		t.Fatalf("expected dedicated note row before project metadata; noteIdx=%d projIdx=%d texts=%v", noteIdx, projIdx, texts)
	}
}

func TestPreReviewVisibilityInDetailPanelTabAndAboveChatBanner(t *testing.T) {
	store := service.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	projID := protocol.ProjectID{9}
	teamID := protocol.TeamID{2}
	contactKey := "team:" + teamID.String()

	item, err := store.Create(service.Draft{
		Project:     projID,
		Title:       "Fix cross-repo build",
		Owner:       contactKey,
		SourceGroup: contactKey,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatalf("Move InProgress: %v", err)
	}
	item, err = store.StartTurnReviewAtCommit(item.ID, item.Revision, "All tests passed.", "")
	if err != nil {
		t.Fatalf("StartTurnReviewAtCommit: %v", err)
	}
	if item.PreReviewStatus != service.PreReviewPending {
		t.Fatalf("PreReviewStatus = %q, want %q", item.PreReviewStatus, service.PreReviewPending)
	}

	bv, router := boardViewFor(store)
	var openedSpecs []view.PanelTabSpec
	services := view.Services{
		Node: nodeID,
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{
				Projects: []protocol.Project{{ID: projID, Name: "sailry-code-product"}},
				Teams:    []protocol.TeamProfile{{ID: teamID, Name: "Dev Squad"}},
			}, true
		},
		OpenPanelTab: func(spec view.PanelTabSpec) bool {
			openedSpecs = append(openedSpecs, spec)
			return true
		},
	}
	bv.attachSlotContext(services, nil)
	router.openTask(item.ID)
	if len(openedSpecs) != 1 || openedSpecs[0].BusyFunc == nil || !openedSpecs[0].BusyFunc() {
		t.Fatalf("expected task tab BusyFunc() == true during pre-review, got %+v", openedSpecs)
	}

	cat := i18n.New(Locales)
	detailTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", item.ID)})
	}, 520, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(detailTester.Close)
	detailTester.SetLocale("en")
	detailTester.Frame()

	if !detailTester.HasText("Wrapping up") || !detailTester.HasText("Wrapping up delivery") {
		t.Fatalf("expected Wrapping up status pill and alert box in task detail, got texts=%v", detailTester.Texts())
	}

	aboveTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		bv.renderAboveChatChips(c, bot.SlotContext{
			Node:     nodeID,
			CanWrite: true,
			Services: services,
			Contact:  bot.ContactView{Key: contactKey, Kind: "group"},
		})
	}, 720, 200, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(aboveTester.Close)
	aboveTester.SetLocale("en")
	aboveTester.Frame()

	wantBanner := fmt.Sprintf("Wrapping up #T-%d", item.ID)
	if !aboveTester.HasText(wantBanner) {
		t.Fatalf("expected pre-review banner %q above chat, got texts=%v", wantBanner, aboveTester.Texts())
	}

	// A summary can finish without a question. The owner still accepts it.
	item, _, err = store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Tests passed", service.OwnerActionConfirm, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	bv.invalidate()
	detailTester.Frame()
	if item.Status != service.InReview || detailTester.HasText("Wrapping up") || !detailTester.HasText("In review") {
		t.Fatalf("delivery not ready for review: %v", detailTester.Texts())
	}
	accept, ok := detailTester.AccessByRole(ui.RoleButton, "Confirm & accept")
	if !ok {
		t.Fatalf("delivery without owner question has no acceptance action: %v", detailTester.Texts())
	}
	detailTester.ClickAt(accept.Bounds.Center())
	detailTester.Frame()
	latest, found, err := store.Item(item.ID)
	if err != nil || !found || latest.Status != service.Done || latest.Revision <= item.Revision {
		t.Fatalf("acceptance did not complete delivery: %+v %v", latest, err)
	}
}

func TestStructuredNeedsInputAskButtonsAndMarkdownRendering(t *testing.T) {
	store := service.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	projID := protocol.ProjectID{10}
	teamID := protocol.TeamID{3}
	contactKey := "team:" + teamID.String()

	item, err := store.Create(service.Draft{
		Project:     projID,
		Title:       "Resolve permissions contract",
		Owner:       contactKey,
		SourceGroup: contactKey,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatalf("Move InProgress: %v", err)
	}
	opts := []string{"A (Recommended) Commit locally", "B Send upstream", "C Pause"}
	item, _, err = store.MarkNeedsInputWithOptionsDelta(item.ID, item.Revision, "[#T-1](sailry-task://1) choose how to proceed.", opts)
	if err != nil {
		t.Fatalf("MarkNeedsInputWithOptionsDelta: %v", err)
	}

	bv, router := boardViewFor(store)
	var answered []string
	base := storeBackedTestServices(store)
	services := view.Services{
		Node:    nodeID,
		Prepare: base.Prepare,
		Async:   base.Async,
		Post:    base.Post,
		Execute: func(ctx context.Context, req protocol.Request) (protocol.Output, error) {
			if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call != nil && call.Action == "card_answer" {
				var p struct {
					Answer string `json:"answer"`
				}
				_ = json.Unmarshal(call.Input, &p)
				answered = append(answered, p.Answer)
			}
			return base.Execute(ctx, req)
		},
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{
				Projects: []protocol.Project{{ID: projID, Name: "sailry-code-product"}},
				Teams:    []protocol.TeamProfile{{ID: teamID, Name: "Dev Squad"}},
			}, true
		},
	}
	bv.attachSlotContext(services, nil)

	cat := i18n.New(Locales)
	detailTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", item.ID)})
	}, 640, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(detailTester.Close)
	detailTester.SetLocale("en")
	detailTester.Frame()

	for i := range 4 {
		before := len(detailTester.Remakes())
		detailTester.Resize(640+float32(i), 720+float32(i))
		bv.notifyProjections(boardChange{})
		detailTester.Frame()
		for _, remake := range detailTester.Remakes()[before:] {
			if strings.Contains(remake.At, "/panels.go:") && remake.Retired > 0 {
				t.Fatalf("unchanged task detail replaced on resize or board publication: %+v", remake)
			}
		}
	}

	for _, txt := range detailTester.Texts() {
		if strings.Contains(txt, "sailry-task://1") {
			t.Fatalf("raw markdown URL leaked in NeedsInput decision box: %q", txt)
		}
	}
	if !detailTester.HasText("Waiting for reply") {
		t.Fatalf("expected Waiting for reply status in task detail, got %v", detailTester.Texts())
	}
	checkReply := func(tt *ui.Tester) {
		t.Helper()
		other, ok := tt.AccessByRole(ui.RoleButton, "Other")
		if !ok {
			t.Fatalf("missing Other: %v", tt.Texts())
		}
		tt.ClickAt(other.Bounds.Center())
		tt.Frame()
		input, ok := tt.AccessByRole(ui.RoleTextField, "Enter your reply")
		if !ok {
			t.Fatalf("missing reply input: %v", tt.Texts())
		}
		tt.ClickAt(input.Bounds.Center())
		tt.Type("first")
		tt.Frame()
		bv.invalidate()
		tt.Frame()
		tt.Type(" second")
		tt.Frame()
		input, ok = tt.AccessByRole(ui.RoleTextField, "Enter your reply")
		if !ok || !input.Focused || input.Value != "first second" {
			t.Fatalf("board refresh interrupted typing: focused=%v value=%q", input.Focused, input.Value)
		}
	}
	checkReply(detailTester)
	// Selecting an option row does not submit until Confirm is clicked.
	btn, ok := detailTester.AccessByRole(ui.RoleButton, opts[0])
	if !ok {
		t.Fatalf("missing structured option row %q in task detail", opts[0])
	}
	detailTester.ClickAt(btn.Bounds.Center())
	detailTester.Frame()
	if len(answered) != 0 {
		t.Fatalf("selecting option row should not submit before Confirm: %v", answered)
	}
	confirmBtn, ok := detailTester.AccessByRole(ui.RoleButton, "Confirm")
	if !ok {
		t.Fatalf("missing Confirm button in task detail: %v", detailTester.Texts())
	}
	detailTester.ClickAt(confirmBtn.Bounds.Center())
	detailTester.Frame()
	if len(answered) != 1 || answered[0] != opts[0] {
		t.Fatalf("detail Confirm submitted %v, want [%q]", answered, opts[0])
	}
	afterDetail, _, _ := store.Item(item.ID)
	if afterDetail.NeedsInput != "" {
		t.Fatalf("expected card_answer to clear NeedsInput, got %+v", afterDetail)
	}

	// Re-arm NeedsInput to test in-message sailry-task-ask card + Other inline input flow.
	item, _, err = store.MarkNeedsInputWithOptionsDelta(afterDetail.ID, afterDetail.Revision, "[#T-1](sailry-task://1) choose how to proceed.", opts)
	if err != nil {
		t.Fatalf("MarkNeedsInputWithOptionsDelta 2: %v", err)
	}
	bv.forceReload()
	bv.bindTaskContact(bot.SlotContext{
		Node:     nodeID,
		CanWrite: true,
		Services: services,
		Contact:  bot.ContactView{Key: contactKey, Kind: "group"},
	})
	askJSON := fmt.Sprintf(`{"item":%d,"revision":%d,"title":%q,"question":%q,"options":[%q,%q]}`, item.ID, item.Revision, item.Title, item.NeedsInput, opts[0], opts[1])

	cardTester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		if !renderTaskAskBlock(c, bv, router, nodeID, askJSON) {
			t.Fatal("renderTaskAskBlock returned false")
		}
	}, 760, 420, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(cardTester.Close)
	cardTester.SetLocale("en")
	cardTester.Frame()

	// Selecting Other reveals inline input; switching to option 1 and clicking Confirm submits directly.
	checkReply(cardTester)

	cardBtn, ok := cardTester.AccessByRole(ui.RoleButton, opts[1])
	if !ok {
		t.Fatalf("missing structured option row %q in sailry-task-ask in-message card", opts[1])
	}
	cardTester.ClickAt(cardBtn.Bounds.Center())
	cardTester.Frame()
	cardConfirm, ok := cardTester.AccessByRole(ui.RoleButton, "Confirm")
	if !ok {
		t.Fatalf("missing Confirm button in sailry-task-ask card: %v", cardTester.Texts())
	}
	// Access can change after the last frame, before the next click.
	bv.readOnly = true
	cardTester.ClickAt(cardConfirm.Bounds.Center())
	cardTester.Frame()
	if len(answered) != 1 {
		t.Fatal("stale confirmation submitted after access was revoked")
	}
	bv.readOnly = false
	cardTester.ClickAt(cardConfirm.Bounds.Center())
	cardTester.Frame()
	if len(answered) != 2 || answered[1] != opts[1] {
		t.Fatalf("in-message card Confirm submitted %v, want second [%q]", answered, opts[1])
	}
	// After confirming, the in-message card flips to read-only resolved state and store is cleared.
	if _, stillOpen := cardTester.AccessByRole(ui.RoleButton, opts[0]); stillOpen {
		t.Fatal("expected sailry-task-ask card to hide option rows after confirmation")
	}
	afterCard, _, _ := store.Item(item.ID)
	if afterCard.NeedsInput != "" {
		t.Fatalf("expected card_answer from in-message card to clear NeedsInput, got %+v", afterCard)
	}
}

func TestProcessCardLinkAndTabsUseTheSameExecutor(t *testing.T) {
	store := service.NewStore(t.TempDir())
	local, remote := protocol.NodeID{1}, protocol.NodeID{2}
	id := protocol.SessionID{3}
	work := protocol.ProjectTaskWork{ID: protocol.RequestID{1}, Project: protocol.ProjectID{2}, Session: &id, Role: &protocol.RoleReference{ID: [16]byte{4}, Revision: 1}, ExecutionNode: &remote, Title: "Routed review", Message: "Inspect", State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 110}
	_, item, _, err := store.ImportNodeWorkDetailed(local, work)
	if err != nil {
		t.Fatal(err)
	}
	b, r := boardViewFor(store)
	var specs, updates []view.PanelTabSpec
	var mounts []view.ConversationSpec
	changes := map[int]func(){}
	counter := 0
	snapshot := map[protocol.NodeID]*sdkproto.Snapshot{local: {Node: local, Sessions: []protocol.Session{{ID: id, Activity: protocol.ActivitySummary{Title: "Wrong local session", Background: 1}}}}}
	s := view.Services{Node: local, Snapshot: func(n protocol.NodeID) (*sdkproto.Snapshot, bool) { v, ok := snapshot[n]; return v, ok }, OpenPanelTab: func(spec view.PanelTabSpec) bool { specs = append(specs, spec); return true }, UpdatePanelTab: func(spec view.PanelTabSpec) bool { updates = append(updates, spec); return true }, MountConversation: func(spec view.ConversationSpec) view.Conversation {
		mounts = append(mounts, spec)
		return view.Conversation{Render: func(*ui.Context) {}}
	}, OnChange: func(f func()) func() {
		counter++
		id := counter
		changes[id] = f
		return func() { delete(changes, id) }
	}, Post: func(f func(*ui.Context)) bool { f(nil); return true }}
	b.attachSlotContext(s, nil)
	r.openTask(item.ID)
	if _, busy, known := b.sessionActivity(remote, id); known || busy {
		t.Fatal("missing executor used local activity")
	}
	if specs[0].Busy {
		t.Fatal("wrong node supplied task busy state")
	}
	cat := i18n.New(Locales)
	tt := ui.NewTesterWith(func() { c := ui.Current(); i18n.Bind(c, cat); theme.Apply(c, "", theme.Light); specs[0].Render(c) }, 600, 950, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Status unavailable") {
		t.Fatal("unknown executor displayed as idle")
	}
	btn, ok := tt.AccessByRole(ui.RoleButton, work.Title)
	if !ok {
		t.Fatal("missing process card")
	}
	tt.ClickAt(btn.Bounds.Center())
	tt.Frame()
	if len(mounts) != 1 || mounts[0].Node != remote || mounts[0].Session != id {
		t.Fatalf("card mount=%+v", mounts)
	}
	if err := r.handleSessionScheme(nil, native.LinkTarget{Node: local, URL: "sailry-session://" + id.String()}, native.LinkActions{}); err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 1 || specs[1].Key != specs[2].Key {
		t.Fatalf("link opened another process: %+v", mounts)
	}
	snapshot[remote] = &sdkproto.Snapshot{Node: remote, Sessions: []protocol.Session{{ID: id, Activity: protocol.ActivitySummary{Title: "Remote run", Queued: 1}}}}
	for _, f := range changes {
		f()
	}
	if len(updates) != 2 {
		t.Fatalf("expected task and session updates: %+v", updates)
	}
	for _, spec := range updates {
		if !spec.Busy || spec.Kind == string(panelKindSession) && spec.Title != "Remote run" {
			t.Fatalf("bad live metadata: %+v", spec)
		}
	}
	before := len(updates)
	for _, f := range changes {
		f()
	}
	if len(updates) != before {
		t.Fatal("unchanged state republished")
	}
	if _, err := store.Edit(item.ID, item.Revision, service.Draft{Title: "Renamed review", Owner: item.Owner, Project: item.Project, ExecutionNode: item.ExecutionNode}); err != nil {
		t.Fatal(err)
	}
	snapshot[remote].Sessions[0].Activity.Queued = 0
	for _, f := range changes {
		f()
	}
	if len(updates) != before+2 || len(mounts) != 1 {
		t.Fatalf("unexpected edit/idle refresh: %v mounts=%v", updates[before:], mounts)
	}
	for _, spec := range updates[before:] {
		if spec.Busy || spec.Kind == string(panelKindTaskDetail) && spec.Title != "#1 Renamed review" {
			t.Fatalf("stale metadata after edit: %+v", spec)
		}
	}
	specs[0].OnClose()
	specs[2].OnClose()
	if len(changes) != 0 {
		t.Fatal("tab listener leaked")
	}
}

func TestOwnerDecisionDetailAndContextMenu(t *testing.T) {
	for _, surface := range []string{"detail", "menu"} {
		for _, action := range []string{service.OwnerActionReply, service.OwnerActionConfirm, service.OwnerActionMerge, "late"} {
			t.Run(surface+"/"+action, func(t *testing.T) {
				node := protocol.NodeID{1}
				session := protocol.SessionID{2}
				owner := "team:" + (protocol.TeamID{4}).String()
				item := service.Item{ID: 1, Revision: 9, Node: node, Project: protocol.ProjectID{3}, Title: "Decision", Owner: owner, Status: service.InReview, OwnerAction: action, OwnerAsk: "Choose"}
				effective := action
				if action == "late" {
					// A completed card may still carry its previous merge instruction.
					item.Status, item.Delivery, item.PendingDelivery = service.Done, "Original delivery", "Updated delivery"
					item.OwnerAction, effective = service.OwnerActionMerge, service.OwnerActionConfirm
				}
				if action == service.OwnerActionMerge {
					item.ManagedWorktree, item.Branch, item.ReviewCommit = true, "task/one", strings.Repeat("a", 40)
				}
				b := newBoardView()
				r := newTaskLinkRouter(b)
				b.state.Items = []service.Item{item}
				b.pollInterval = time.Hour
				b.fetchedAt = time.Now()
				b.records[item.ID] = &taskRecordCache{loaded: true}
				var drafts []string
				var accepts int
				slot := bot.SlotContext{Node: node, Contact: bot.ContactView{Key: owner, SessionID: session}, Services: view.Services{
					Node: node,
					FillSessionDraft: func(n protocol.NodeID, id protocol.SessionID, txt string) bool {
						if n != node || id != session {
							t.Fatal("wrong draft target")
						}
						drafts = append(drafts, txt)
						return true
					},
					Prepare: func(cmd protocol.Command) protocol.Request { return protocol.NewRequest(node, cmd) },
					Async:   func(fn func()) bool { fn(); return true },
					Post:    func(fn func(*ui.Context)) bool { fn(nil); return true },
					Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
						call := req.Command.Data.(*protocol.NativeModuleCall)
						if call.Action == "command_center_list" || call.Action == "board_history" {
							return protocol.Output{}, errors.New("offline")
						}
						var input struct{ Item, Revision uint64 }
						if call.Action != "card_accept" || call.ReadOnly || call.ProjectID != item.Project || json.Unmarshal(call.Input, &input) != nil || input.Item != item.ID || input.Revision != item.Revision {
							t.Fatalf("unexpected mutation %+v", call)
						}
						accepts++
						updated := item
						updated.Revision++
						updated.Status, updated.PendingDelivery = service.Done, ""
						raw, _ := json.Marshal(updated)
						return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
					},
				}}
				var itemChanged revision
				canWrite := ui.NewSignal(false)
				cat := i18n.New(Locales)
				tt := ui.NewTesterWith(func() {
					c := ui.Current()
					i18n.Bind(c, cat)
					theme.Apply(c, "", theme.Light)
					ui.Dynamic(func() {
						itemChanged.read()
						slot.CanWrite = canWrite.Get()
						b.bindTaskContact(slot)
						if surface == "menu" {
							renderTaskGroups(c, b, r, owner, []service.Item{item}, nil, nil, nil, &slot, nil, false)
							return
						}
						renderTaskDetailPanel(c, b, r, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
					})
				}, 600, 950, ui.TesterOptions{})
				t.Cleanup(tt.Close)
				tt.SetLocale("en")
				tt.Frame()
				label := cat.In("en", "tasks_menu_"+effective)
				if effective != service.OwnerActionReply {
					if surface == "detail" {
						if _, ok := tt.AccessByRole(ui.RoleButton, label); ok {
							t.Fatal("read-only detail offered acceptance")
						}
					} else {
						row, _ := tt.AccessByRole(ui.RoleButton, item.Title)
						tt.RightClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
						if slices.Contains(tt.Menu(), label) {
							t.Fatal("read-only menu offered acceptance")
						}
						tt.Key(0, ui.KeyEscape)
					}
					canWrite.Set(true)
					tt.Frame()
				}
				if surface == "detail" && action == "late" && (!tt.HasText(item.Delivery) || !tt.HasText(item.PendingDelivery)) {
					t.Fatal("missing original or pending delivery")
				}
				click := func(label string) {
					t.Helper()
					btn, ok := tt.AccessByRole(ui.RoleButton, label)
					if !ok {
						t.Fatalf("missing %s button, got %v", label, tt.Texts())
					}
					tt.ClickAt(btn.Bounds.Center())
					tt.Frame()
				}
				choose := func() {
					t.Helper()
					if surface == "detail" {
						click(label)
						return
					}
					row, ok := tt.AccessByRole(ui.RoleButton, item.Title)
					if !ok {
						t.Fatal("missing task row")
					}
					tt.RightClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
					if action == "late" && (slices.Contains(tt.Menu(), cat.In("en", "tasks_menu_rework")) || slices.Contains(tt.Menu(), cat.In("en", "tasks_menu_merge"))) {
						t.Fatalf("unsafe late menu %v", tt.Menu())
					}
					if err := tt.ChooseMenuItem(label); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
				}
				if surface == "menu" && effective == service.OwnerActionConfirm {
					row, _ := tt.AccessByRole(ui.RoleButton, item.Title)
					tt.RightClickAt(row.Bounds.Center())
					b.readOnly = true
					if err := tt.ChooseMenuItem(label); err != nil {
						t.Fatal(err)
					}
					tt.Frame()
					if accepts != 0 {
						t.Fatal("open menu accepted after access was revoked")
					}
					b.readOnly = false
				}
				choose()
				switch effective {
				case service.OwnerActionReply:
					want := cat.In("en", "tasks_prompt_reply", "id", item.ID)
					if !slices.Equal(drafts, []string{want}) || accepts != 0 {
						t.Fatalf("read-only reply drafts=%q accepts=%d", drafts, accepts)
					}
					canWrite.Set(true)
					tt.Frame()
					choose()
					if !slices.Equal(drafts, []string{want, want}) || accepts != 0 {
						t.Fatalf("reply drafts=%q accepts=%d", drafts, accepts)
					}
					return
				case service.OwnerActionMerge:
					text := strings.Join(tt.Texts(), " ")
					if accepts != 0 || !strings.Contains(text, item.Branch) || !strings.Contains(text, item.ReviewCommit) {
						t.Fatalf("expected pending confirmation, accepts=%d texts=%q", accepts, text)
					}
					click("Cancel")
					if accepts != 0 {
						t.Fatal("cancelled merge accepted task")
					}
					choose()
					b.readOnly = true
					click("Confirm merge")
					if accepts != 0 {
						t.Fatal("merge accepted after access was revoked")
					}
					b.readOnly = false
					for _, change := range []func(){
						func() { item.Revision++ },
						func() { item.ReviewCommit = strings.Repeat("b", 40) },
					} {
						choose()
						change()
						b.state.Items[0] = item
						itemChanged.bump()
						tt.Frame()
						if _, ok := tt.AccessByRole(ui.RoleButton, "Confirm merge"); ok || accepts != 0 {
							t.Fatal("stale confirmation survived a delivery change")
						}
					}
					choose()
					click("Confirm merge")
				}
				latest, _ := b.item(item.ID)
				if len(drafts) != 0 || accepts != 1 || latest.Status != service.Done || latest.PendingDelivery != "" {
					t.Fatalf("drafts=%q accepts=%d latest=%+v", drafts, accepts, latest)
				}
			})
		}
	}
}

func TestAskOptionsCancelAndBrandNewContactDraftFallback(t *testing.T) {
	cat := i18n.New(Locales)
	node := protocol.NodeID{41}
	project := protocol.ProjectID{42}
	roleID := protocol.RoleID{43}
	roleKey := "role:" + roleID.String()

	store := service.NewStore(t.TempDir())
	item, err := store.Create(service.Draft{Node: node, Project: project, Title: "Need decision", Owner: roleKey})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Move(item.ID, item.Revision, service.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	item, _, err = store.MarkNeedsInputWithOptionsDelta(item.ID, item.Revision, "Pick an option", []string{"Option A", "Option B"})
	if err != nil {
		t.Fatal(err)
	}

	var staged []string
	var cancelled bool
	bv, r := boardViewFor(store)
	var answered []string
	services := view.Services{
		Node: node,
		FillSessionDraft: func(protocol.NodeID, protocol.SessionID, string) bool {
			return false
		},
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.NewRequest(node, cmd)
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			if call, ok := req.Command.Data.(*protocol.NativeModuleCall); ok && call != nil {
				switch call.Action {
				case "card_cancel":
					cancelled = true
				case "card_answer":
					var p struct {
						Answer string `json:"answer"`
					}
					_ = json.Unmarshal(call.Input, &p)
					answered = append(answered, p.Answer)
					raw, _ := json.Marshal(item)
					return protocol.Output{Kind: "native_module_result", Data: protocol.NativeModuleResult{Output: raw}}, nil
				}
			}
			return protocol.Output{}, nil
		},
		Async: func(fn func()) bool { fn(); return true },
		Post:  func(fn func(*ui.Context)) bool { fn(nil); return true },
	}
	bv.attachSlotContext(services, nil)
	bv.mu.Lock()
	bv.state.Items = []service.Item{item}
	bv.mu.Unlock()

	// Brand-new contact has SessionID == zero while FillSessionDraft != nil:
	// bindTaskContact must fall back to FillContactPrompt cleanly.
	bv.bindTaskContact(bot.SlotContext{
		Node:     node,
		CanWrite: true,
		Contact:  bot.ContactView{Key: roleKey},
		Services: services,
		FillContactPrompt: func(_ protocol.NodeID, _ string, text string) bool {
			staged = append(staged, text)
			return true
		},
	})
	if !bv.fillTaskPrompt(item, "Option A") || len(staged) != 1 || staged[0] != "Option A" {
		t.Fatalf("expected brand-new contact FillContactPrompt fallback, got %q", staged)
	}

	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderTaskDetailPanel(c, bv, r, native.PanelTab{Kind: panelKindTaskDetail, ID: fmt.Sprintf("task:%d", item.ID)})
	}, 640, 820, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()

	optBtn, ok := tt.AccessByRole(ui.RoleButton, "Option A")
	if !ok {
		t.Fatal("missing Option A option row")
	}
	tt.ClickAt(optBtn.Bounds.Center())
	tt.Frame()
	confirmBtn, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_ask_confirm"))
	if !ok {
		t.Fatal("missing Confirm button in structured ask-options decision box")
	}
	tt.ClickAt(confirmBtn.Bounds.Center())
	tt.Frame()
	if len(answered) != 1 || answered[0] != "Option A" {
		t.Fatalf("expected Option A submitted via card_answer, got %q", answered)
	}

	cancelBtn, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "tasks_menu_cancel"))
	if !ok {
		t.Fatal("missing Cancel task button in structured ask-options decision box")
	}
	tt.ClickAt(cancelBtn.Bounds.Center())
	tt.Frame()
	if !cancelled {
		t.Fatal("clicking Cancel task in structured ask-options did not invoke card_cancel")
	}
}

func TestSourcesDialogRefreshesConnectorAccountsAfterAdding(t *testing.T) {
	bv := newBoardView()
	reopen := ui.NewSignal(true)
	ghID := protocol.ConnectorAccountID{0x11}
	sentryID := protocol.ConnectorAccountID{0x22}

	var (
		accounts      []connectorAccountOption
		accountsCalls int
		failNext      bool
		saveCalls     int
	)
	bv.services = view.Services{
		Prepare: func(cmd protocol.Command) protocol.Request {
			return protocol.Request{Command: cmd}
		},
		Execute: func(_ context.Context, req protocol.Request) (protocol.Output, error) {
			call, ok := req.Command.Data.(*protocol.NativeModuleCall)
			if !ok {
				return protocol.Output{}, errors.New("unexpected command")
			}
			switch call.Action {
			case "source_accounts":
				accountsCalls++
				if failNext {
					failNext = false
					return protocol.Output{}, errors.New("transient rpc error")
				}
				raw, err := json.Marshal(struct {
					Accounts []connectorAccountOption `json:"accounts"`
				}{Accounts: accounts})
				if err != nil {
					return protocol.Output{}, err
				}
				return protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil
			case "source_save":
				saveCalls++
				return protocol.Output{}, nil
			default:
				return protocol.Output{}, errors.New("unexpected action: " + call.Action)
			}
		},
		Async: func(fn func()) bool {
			fn()
			return true
		},
		Post: func(fn func(*ui.Context)) bool {
			fn(nil)
			return true
		},
	}

	// Transient error must NOT latch sourceAccountsLoaded or sourceAccountsBusy.
	failNext = true
	if got := bv.connectorAccounts(true); len(got) != 0 {
		t.Fatalf("expected empty accounts on transient error, got %+v", got)
	}
	if bv.sourceAccountsLoaded || bv.sourceAccountsBusy {
		t.Fatalf("transient error latched state: loaded=%v busy=%v", bv.sourceAccountsLoaded, bv.sourceAccountsBusy)
	}

	cat := i18n.New(native.Assemble(Module(boardForTestStore(service.NewStore(t.TempDir())))).Locales...)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Watch(reopen.Get, func(show, _ bool) {
			if show {
				bv.editSource(c, nil, service.LeadBot)
				reopen.Set(false)
			}
		})
		renderSourcesDialog(c, bv)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tester.Close)
	tester.SetLocale("zh-CN")

	// 1. Open dialog before any connector is configured.
	tester.Frame()
	noAccMsg := cat.In("zh-CN", "tasks_sources_no_account")
	if !tester.HasText(noAccMsg) {
		t.Fatalf("expected %q when no connector exists, got %q", noAccMsg, tester.Texts())
	}

	// Saving with no connector must be blocked locally without calling source_save.
	targetLabel := cat.In("zh-CN", "tasks_sources_target")
	for _, n := range tester.AccessAll() {
		if n.Name == targetLabel && n.Role != ui.RoleText && n.Bounds.W > 0 {
			tester.ClickAt(n.Bounds.Center())
			tester.Type("sailry/sailry-harness")
			tester.Frame()
			break
		}
	}
	if saveBtn, ok := tester.AccessByRole(ui.RoleButton, cat.In("zh-CN", "tasks_sources_add")); ok {
		tester.ClickAt(saveBtn.Bounds.Center())
		tester.Frame()
	} else {
		t.Fatal("missing add source button")
	}
	if saveCalls != 0 {
		t.Fatalf("expected local validation to block source_save when connector is missing, got %d calls", saveCalls)
	}

	// 2. User adds GitHub and Sentry connectors in Settings, then reopens the dialog.
	accounts = []connectorAccountOption{
		{ID: ghID, Kind: "github", Label: "GitHub", Account: "octocat"},
		{ID: sentryID, Kind: "sentry", Label: "Sentry"},
	}
	callsBefore := accountsCalls
	reopen.Set(true)
	tester.Frame()
	if accountsCalls <= callsBefore {
		t.Fatalf("expected editSource to refresh source_accounts (before=%d after=%d)", callsBefore, accountsCalls)
	}
	if tester.HasText(noAccMsg) {
		t.Fatalf("stale empty connector cache persisted after adding GitHub connector: %q", tester.Texts())
	}
	if !tester.HasText("GitHub") {
		t.Fatalf("expected refreshed GitHub connector label in dialog, got %q", tester.Texts())
	}
}
