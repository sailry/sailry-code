package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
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
	for _, kind := range []native.PanelKind{panelKindTaskDetail, panelKindTimeline, panelKindFeedback, panelKindSession} {
		if !assembly.HasPanelResource(kind) {
			t.Fatalf("missing panel resource %q", kind)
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
		} {
			if got := catalog.In(lang, key); got == key {
				t.Errorf("locale %s missing key %q", lang, key)
			}
		}
	}
}

func TestBotSlotsReflectLiveTaskStore(t *testing.T) {
	store := service.NewStore(t.TempDir())
	proj := protocol.ProjectID{1}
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

	bv := newBoardView(store)
	badge := bv.decorateSidebarItem(nil, bot.ContactView{Key: contactKey, SessionID: sess})
	if !badge.Running || badge.Failed || badge.WaitingCount != 0 {
		t.Fatalf("unexpected sidebar badge: %+v", badge)
	}

	if opts := BotOptions(store); len(opts) == 0 {
		t.Fatal("BotOptions returned empty slice")
	}

	// Verify slots and markdown block render cleanly inside a headless MyGo ui.Tester.
	catalog := i18n.New(Locales)
	var renderedSections []bot.InspectorSection
	var renderedStats []bot.ProfileStat
	var renderedPrompts int
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		sctx := bot.SlotContext{
			Contact: bot.ContactView{Key: contactKey, SessionID: sess},
		}
		ui.Column(c.Key("root")).Fill().Children(func() {
			bv.renderAboveChatChips(c, sctx)
			renderedSections = bv.buildInspectorSections(c, sctx)
			for _, sec := range renderedSections {
				sec.Render(c, func() {})
			}
			renderedStats = bv.buildProfileStats(c, sctx)
			renderedPrompts = len(bv.buildPromptStarters(c, sctx.Contact))
			if !renderTasksMarkdownBlock(c, bv, nil, "#T-1") {
				t.Error("renderTasksMarkdownBlock returned false for #T-1")
			}
			renderTaskDetailPanel(c, bv, native.PanelTab{Kind: panelKindTaskDetail, ID: "task:1"})
		})
	}, 640, 480, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tester.SetLocale("en")
	tester.Frame()

	if len(renderedSections) != 2 {
		t.Fatalf("inspector sections = %d, want 2 (Tasks + Projects)", len(renderedSections))
	}
	if renderedSections[0].Badge != 1 || renderedSections[1].Badge != 1 {
		t.Fatalf("unexpected section badges: tasks=%d projects=%d", renderedSections[0].Badge, renderedSections[1].Badge)
	}
	if len(renderedStats) != 2 || renderedStats[1].Value != "1" {
		t.Fatalf("unexpected profile stats: %+v", renderedStats)
	}
	if renderedPrompts != 4 {
		t.Fatalf("prompt starters = %d, want 4", renderedPrompts)
	}
	_ = item
}

func TestParseTaskTokens(t *testing.T) {
	got := parseTaskBlockIDs("#T-1, T-2\n3 #t-2")
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("parseTaskBlockIDs = %v, want [1 2 3]", got)
	}
}
