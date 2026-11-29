package desktop

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const testBotID = "0123456789abcdef0123456789abcdef"

func TestCatalogListsOwnerBotsAfterTheBuiltInOne(t *testing.T) {
	c := catalog{recipients: []recipient{
		{recipientRow: recipientRow{Key: sailry, nameKey: assistantBotNameKey}},
		{recipientRow: recipientRow{Key: "group:x", Group: groupRecipientKind}},
	}}
	c.addBots([]service.Bot{{ID: service.DefaultBotID, Name: "Chief"}, {ID: testBotID, Name: "Web lead"}})
	if len(c.recipients) != 3 || c.recipients[1].Key != "bot:"+testBotID || c.recipients[1].Group != botRecipientKind {
		t.Fatalf("recipients = %+v", c.recipients)
	}
	if c.recipients[0].Name != "Chief" || c.recipients[0].nameKey != "" {
		t.Fatalf("the renamed built-in Bot keeps its default name: %+v", c.recipients[0])
	}
	if b, ok := c.bot("bot:" + testBotID); !ok || b.Name != "Web lead" {
		t.Fatalf("bot lookup = %+v, %v", b, ok)
	}
	if b, ok := c.bot(sailry); !ok || b.ID != service.DefaultBotID {
		t.Fatalf("the built-in Bot lookup = %+v, %v", b, ok)
	}
	own := view.Session{Association: &view.ConversationAssociation{Namespace: assistantNamespace, Kind: botAssociationKind, ID: "bot:" + testBotID}}
	if !isOwnerBotSession(own) || associatedRecipient(own) != "bot:"+testBotID {
		t.Fatal("an owner Bot's chat is not attributed to it")
	}
}

func botScreen() screen {
	return screen{
		View: viewRecipient, Selected: "bot:" + testBotID, CanWrite: true,
		Recipients: []recipientRow{
			{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey},
			{Key: "bot:" + testBotID, ID: testBotID, Name: "Web lead", Group: botRecipientKind},
		},
		Bots: []service.Bot{{ID: service.DefaultBotID}, {ID: testBotID, Revision: 3, Name: "Web lead", Instructions: "Small PRs."}},
	}
}

func TestBotsNavigationSectionOpensChatsAndEditor(t *testing.T) {
	cat := i18n.New(Locales)
	s := botScreen()
	var selected, edited []string
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column(c.Key("root")).Width(240).Height(600).Children(func() {
			renderNavigation(c.Key("nav"), s, screenActions{
				Select:        func(key string) { selected = append(selected, key) },
				OpenBotDialog: func(id string) { edited = append(edited, id) },
			})
		})
	}, 260, 640)
	tester.SetLocale("en")
	tester.Frame()

	if _, ok := tester.AccessByRole(ui.RoleDisclosure, "Bots"); !ok {
		t.Fatal("the Bots section is missing")
	}
	if tester.HasText("Sailry Group Chat") {
		t.Fatal("the built-in row shows the group chat's name")
	}
	click := func(name string) {
		t.Helper()
		e, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("missing button %q", name)
		}
		tester.ClickAt(e.Bounds.X+e.Bounds.W/2, e.Bounds.Y+e.Bounds.H/2)
		tester.Frame()
	}
	click("Bot")
	click("Web lead")
	click("New Bot")
	if len(selected) != 2 || selected[0] != sailry || selected[1] != "bot:"+testBotID {
		t.Fatalf("selected = %v", selected)
	}
	if len(edited) != 1 || edited[0] != "" {
		t.Fatalf("edited = %v", edited)
	}
}

func TestBotDialogSavesAndDeletes(t *testing.T) {
	cat := i18n.New(Locales)
	s := botScreen()
	type save struct {
		bot service.Bot
		rev uint64
	}
	var saves []save
	var deleted []string
	var selected string
	actions := screenActions{
		Select: func(key string) { selected = key },
		SaveBot: func(b service.Bot, rev uint64, done func(service.Bot, error)) {
			saves = append(saves, save{b, rev})
			if b.ID == "" {
				b.ID = "fedcba9876543210fedcba9876543210"
			}
			done(b, nil)
		},
		DeleteBot: func(id string, rev uint64, done func(error)) {
			deleted = append(deleted, id)
			done(nil)
		},
	}
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		renderBotDialog(c, s, actions)
	}, 900, 700)
	tester.SetLocale("en")
	click := func(name string) {
		t.Helper()
		e, ok := tester.AccessByRole(ui.RoleButton, name)
		if !ok {
			t.Fatalf("missing button %q in %q", name, tester.Texts())
		}
		tester.ClickAt(e.Bounds.X+e.Bounds.W/2, e.Bounds.Y+e.Bounds.H/2)
		tester.Frame()
	}

	// New Bot: a name is required, then the saved Bot opens its chat.
	s.BotDialog = botDialogRequest{seq: 1}
	tester.Frame()
	click("Save")
	if len(saves) != 0 || !tester.HasText("Enter a name.") {
		t.Fatal("a Bot without a name was saved")
	}
	field, ok := tester.AccessByRole(ui.RoleTextField, "Name")
	if !ok {
		t.Fatal("missing the name field")
	}
	tester.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tester.Type("Docs lead")
	tester.Frame()
	click("Save")
	if len(saves) != 1 || saves[0].bot.Name != "Docs lead" || saves[0].bot.ID != "" || saves[0].rev != 0 {
		t.Fatalf("saves = %+v", saves)
	}
	if selected != "bot:fedcba9876543210fedcba9876543210" || tester.HasText("New Bot") {
		t.Fatalf("after create: selected %q, dialog open %v", selected, tester.HasText("New Bot"))
	}

	// Editing keeps the revision and instructions; Delete asks twice.
	s.BotDialog = botDialogRequest{seq: 2, id: testBotID}
	tester.Frame()
	click("Save")
	if got := saves[1]; got.bot.ID != testBotID || got.rev != 3 || got.bot.Instructions != "Small PRs." {
		t.Fatalf("edit save = %+v", got)
	}
	s.BotDialog = botDialogRequest{seq: 3, id: testBotID}
	tester.Frame()
	click("Delete")
	if len(deleted) != 0 {
		t.Fatal("Delete removed the Bot without confirming")
	}
	click("Delete Bot")
	if len(deleted) != 1 || deleted[0] != testBotID {
		t.Fatalf("deleted = %v", deleted)
	}

	// The built-in Bot and a Bot that leads a project cannot be deleted.
	s.BotDialog = botDialogRequest{seq: 4, id: service.DefaultBotID}
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Delete"); ok {
		t.Fatal("the built-in Bot offers Delete")
	}
	click("Cancel")
	s.Charters = []service.Charter{{Lead: service.BotLead(testBotID)}}
	s.BotDialog = botDialogRequest{seq: 5, id: testBotID}
	tester.Frame()
	if !tester.HasText("Leads 1 projects. Choose another lead before deleting.") {
		t.Fatalf("no lead notice in %q", tester.Texts())
	}
	click("Delete")
	if len(deleted) != 1 {
		t.Fatal("a leading Bot was deleted")
	}
}

func TestChatSidebarContributesBots(t *testing.T) {
	cat := i18n.New(Locales)
	p := &workbench{loaded: true, projection: botScreen()}
	var opened, edited []string
	actions := screenActions{
		Select:        func(key string) { opened = append(opened, key) },
		OpenBotDialog: func(id string) { edited = append(edited, id) },
	}
	var sections []native.SidebarSection
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		sections = p.chatSidebarSections(c, actions)
	}, 200, 200)
	tester.SetLocale("en")
	tester.Frame()

	if len(sections) != 1 || sections[0].Title != "Bots" || sections[0].Add == nil {
		t.Fatalf("sections = %+v", sections)
	}
	rows := sections[0].Rows
	if len(rows) != 2 || rows[0].Title != "Bot" || rows[1].Title != "Web lead" || rows[0].Selected || !rows[1].Selected {
		t.Fatalf("rows = %+v", rows)
	}
	rows[1].Open()
	sections[0].Add()
	if len(opened) != 1 || opened[0] != "bot:"+testBotID || len(edited) != 1 || edited[0] != "" {
		t.Fatalf("opened %v, edited %v", opened, edited)
	}

	// A read-only page offers no "+".
	p.projection.CanWrite = false
	tester.Frame()
	if sections[0].Add != nil {
		t.Fatal("a read-only page still offers New Bot")
	}
}

func TestOwnerBotLeadMatchesModelLeadSessions(t *testing.T) {
	var model view.Session
	model.Roles.Execution = protocol.ConversationExecutionModel
	for _, lead := range []string{service.LeadBot, "bot:" + testBotID} {
		if !matchesLeadRoster(model, lead) {
			t.Errorf("a model lead session does not match %q", lead)
		}
	}
	if matchesLeadRoster(model, "team:x") || matchesLeadRoster(model, "bot:") {
		t.Fatal("a model session matches a team or malformed lead")
	}
	p := &workbench{}
	if row := p.leadRecipientRow("bot:" + testBotID); row.nameKey != leadRemovedNameKey {
		t.Fatalf("a deleted Bot lead reads as %+v", row)
	}
}

func TestChatSidebarShowsBotBeforeThePageLoads(t *testing.T) {
	cat := i18n.New(Locales)
	p := &workbench{}
	var sections []native.SidebarSection
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		sections = p.chatSidebarSections(c, screenActions{Select: p.selectRecipient})
	}, 200, 200)
	tester.SetLocale("en")
	tester.Frame()
	if len(sections) != 1 || len(sections[0].Rows) != 1 || sections[0].Rows[0].Title != "Bot" || sections[0].Add != nil {
		t.Fatalf("sections before load = %+v", sections)
	}
	sections[0].Rows[0].Open()
	if p.selected != sailry || p.view != viewRecipient || p.board {
		t.Fatalf("choosing the Bot before load did not select its chat: %q %v %v", p.selected, p.view, p.board)
	}
}

func TestChatSidebarListsEveryHostsBotsWhileThePageIsHidden(t *testing.T) {
	cat := i18n.New(Locales)
	local, peer := protocol.NodeID{1}, protocol.NodeID{2}
	p := &workbench{services: view.Services{Node: local}}
	p.peek = sidebarPeek{
		hosts: []hostInfo{{Node: local, Label: "Mac", Local: true}, {Node: peer, Label: "Studio"}},
		bots: map[protocol.NodeID][]service.Bot{
			local: {{ID: service.DefaultBotID, Avatar: "avatar-abc"}, {ID: "ux", Name: "UX Lead"}},
			peer:  {{ID: service.DefaultBotID}, {ID: "ops", Name: "Ops"}},
		},
	}
	var sections []native.SidebarSection
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		sections = p.chatSidebarSections(c, screenActions{Select: p.selectRecipient, SelectOn: func(protocol.NodeID, string) {}})
	}, 200, 200)
	tester.SetLocale("en")
	tester.Frame()
	if len(sections) != 1 {
		t.Fatalf("sections = %+v", sections)
	}
	var titles []string
	for _, row := range sections[0].Rows {
		titles = append(titles, row.Title)
	}
	if !slices.Equal(titles, []string{"Bot", "UX Lead", "Ops"}) {
		t.Fatalf("the hidden page's sidebar lists %q", titles)
	}
}
