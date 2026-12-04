package desktop

import (
	"io/fs"
	"strings"
	"testing"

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
	assembly := native.Assemble(Module(store))

	if PageID != bot.PageID {
		t.Fatalf("PageID = %q, want %q", PageID, bot.PageID)
	}
	if len(assembly.WorkspacePages) != 0 {
		t.Fatalf("tasks module should not register a duplicate workspace page, got %d", len(assembly.WorkspacePages))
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
	catalog := i18n.New(assembly.Locales...)
	for _, lang := range []string{"en", "zh-CN"} {
		for _, key := range []string{
			"tasks_composer_placeholder",
			"tasks_tab_tasks",
			"tasks_tab_projects",
			"tasks_waiting",
			"tasks_running",
			"tasks_prompt_today",
			"tasks_charter_title",
			"tasks_sources_title",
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

	if opts := BotOptions(store); len(opts) == 0 {
		t.Fatal("BotOptions returned empty slice")
	}

	catalog := i18n.New(Locales)
	var renderedSections []bot.InspectorSection
	var renderedStats []bot.ProfileStat
	var renderedMeta *bot.OverviewMeta
	var renderedPrompts int
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		sctx := bot.SlotContext{
			Node:     nodeID,
			CanWrite: true,
			Services: services,
			Contact:  bot.ContactView{Key: contactKey, Kind: "group", SessionID: sess},
		}
		ui.Column(c.Key("root")).Fill().Children(func() {
			renderedMeta = bv.buildOverviewMeta(c, sctx)
			bv.renderAboveChatChips(c, sctx)
			renderedSections = bv.buildInspectorSections(c, sctx)
			for _, sec := range renderedSections {
				sec.Render(c, func() {})
			}
			renderedStats = bv.buildProfileStats(c, sctx)
			renderedPrompts = len(bv.buildPromptStarters(c, sctx.Contact))
			renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
		})
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tester.SetLocale("en")
	tester.Frame()

	// OverviewMeta uses icons.Tasks and reflects active running task.
	if renderedMeta == nil || renderedMeta.Icon != icons.Tasks || !renderedMeta.Active || renderedMeta.Badge != 1 {
		t.Fatalf("unexpected OverviewMeta: %+v", renderedMeta)
	}
	// Inspector sections: Tasks (Order 10, GroupOnly false) + Projects (Order 30, GroupOnly true).
	if len(renderedSections) != 2 {
		t.Fatalf("inspector sections = %d, want 2", len(renderedSections))
	}
	if renderedSections[0].Order != 10 || renderedSections[0].GroupOnly || renderedSections[0].Empty {
		t.Fatalf("unexpected tasks section metadata: %+v", renderedSections[0])
	}
	if renderedSections[1].Order != 30 || !renderedSections[1].GroupOnly || renderedSections[1].Badge != 1 {
		t.Fatalf("unexpected projects section metadata: %+v", renderedSections[1])
	}
	// Real project name must render, never raw UUID!
	// Also verify renderAboveChatChips does not render any floating #T- chips above chat.
	chipTester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		bv.renderAboveChatChips(c, bot.SlotContext{
			Node:     nodeID,
			CanWrite: true,
			Services: services,
			Contact:  bot.ContactView{Key: contactKey, Kind: "group", SessionID: sess},
		})
	}, 900, 200, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	chipTester.SetLocale("en")
	chipTester.Frame()
	if chipTester.HasText("#T-1") || chipTester.HasText("Implement auth") {
		t.Fatalf("renderAboveChatChips unexpectedly rendered floating task chips: %q", chipTester.Texts())
	}
	if !tester.HasText("Harbor API") {
		t.Fatal("Projects tab did not render real project name 'Harbor API'")
	}
	if tester.HasText(proj.String()) {
		t.Fatalf("UI leaked raw project UUID %q", proj.String())
	}
	// Clicking a task row opens the task detail panel via services.OpenPanelTab.
	if btn, ok := tester.AccessByRole(ui.RoleButton, "Refactor parser"); !ok {
		t.Fatal("missing clickable task row button 'Refactor parser'")
	} else {
		tester.ClickAt(btn.Bounds.X+btn.Bounds.W/2, btn.Bounds.Y+btn.Bounds.H/2)
		tester.Frame()
	}
	if len(openedTabs) == 0 || openedTabs[0].Kind != string(panelKindTaskDetail) {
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
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		sections = bv.buildInspectorSections(c, bot.SlotContext{
			Contact: bot.ContactView{Key: "role:" + protocol.NewRoleID().String(), Kind: "bot"},
		})
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tester.SetLocale("en")
	tester.Frame()

	if len(sections) != 2 || !sections[0].Empty || !sections[1].GroupOnly {
		t.Fatalf("empty 1-on-1 bot should mark tasks Empty=true and projects GroupOnly=true, got %+v", sections)
	}
}

func TestCharterAndSourcesDialogsRenderLabelsAndSaveButton(t *testing.T) {
	store := service.NewStore(t.TempDir())
	proj := protocol.ProjectID{7, 8, 9}
	bv, _ := boardViewFor(store)
	bv.attachSlotContext(view.Services{
		Snapshot: func(protocol.NodeID) (*sdkproto.Snapshot, bool) {
			return &sdkproto.Snapshot{Projects: []protocol.Project{{ID: proj, Name: "Beacon Docs"}}}, true
		},
	}, nil)
	bv.openCharterDialog(proj)

	catalog := i18n.New(Locales)
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		renderCharterDialog(c, bv, true)
		renderSourcesDialog(c, bv, true)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tester.SetLocale("zh-CN")
	tester.Frame()

	for _, want := range []string{"项目报告", "定时简报", "定时巡检", "保存"} {
		if !tester.HasText(want) {
			t.Errorf("report dialog missing expected text %q", want)
		}
	}
	for _, unwanted := range []string{"Beacon Docs", "项目目标", "自主级别"} {
		if tester.HasText(unwanted) {
			t.Errorf("report dialog unexpectedly rendered %q", unwanted)
		}
	}

	bv.openSourcesDialog(proj)
	tester.Frame()
	for _, want := range []string{"外部来源", "添加来源"} {
		if !tester.HasText(want) {
			t.Errorf("sources dialog missing expected text %q", want)
		}
	}
	if tester.HasText("Beacon Docs") {
		t.Errorf("sources dialog unexpectedly rendered project subtitle")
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
	if isGroupChatPanelScope(botState) {
		t.Fatal("isGroupChatPanelScope must be false for 1-on-1 bot chat")
	}
	if !isGroupChatPanelScope(groupState) {
		t.Fatal("isGroupChatPanelScope must be true for group chat")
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
					ui.Text(c.Key("mounted-session"), "Embedded session transcript")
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
	tt := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		openedTabs[0].Render(c)
	}, 420, 600)
	tt.SetLocale("en")
	tt.Frame()
	if mountedCalls != 1 || !tt.HasText("Embedded session transcript") {
		t.Fatalf("embedded session tab did not mount conversation: mounted=%d texts=%v", mountedCalls, tt.Texts())
	}

	// Verify Task Detail renders Markdown without raw backticks.
	ttDetail := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		renderTaskDetailPanel(c, bv, router, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
	}, 460, 640)
	ttDetail.SetLocale("en")
	ttDetail.Frame()
	if !ttDetail.HasText("TestReserveSeat") {
		t.Fatalf("task detail missing rendered Markdown code span: %v", ttDetail.Texts())
	}
	if ttDetail.HasText("`TestReserveSeat`") {
		t.Fatalf("task detail leaked raw Markdown backticks: %v", ttDetail.Texts())
	}
}
