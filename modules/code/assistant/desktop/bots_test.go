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

}

func TestChatSidebarPinsSailryAtopBotsWithRosterActions(t *testing.T) {
	node := protocol.NodeID{1}
	var editors []string
	p := &workbench{loaded: true, services: view.Services{Node: node, OpenRosterEditor: func(n protocol.NodeID, kind, id string) bool {
		if n != node || id != "" {
			t.Errorf("wrong editor target: %v %s", n, id)
		}
		editors = append(editors, kind)
		return true
	}}}
	p.data = readCatalog(p.services, nil)
	p.data.addBots([]service.Bot{{ID: testBotID, Name: "Retired"}})
	p.projection = screen{Selected: sailry, View: viewRecipient, Host: node, BoardActiveCount: 2, OpenInboxCount: 3}
	var sections []native.SidebarSection
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		sections = p.chatSidebarSections(c, screenActions{})
	}, 320, 280)
	tester.SetLocale("en")
	tester.Frame()
	if len(sections) != 3 || !sections[0].Top || sections[1].Top || sections[1].Empty != nil || len(sections[1].AddMenu) != 3 {
		t.Fatalf("unexpected sections %+v", sections)
	}
	titles := func(sec native.SidebarSection) (out []string) {
		for _, row := range sec.Rows {
			out = append(out, row.Title)
		}
		return out
	}
	// Sailry is no longer pinned in Bots; Bots holds only user roles and caps at 5 before Show more.
	if got := titles(sections[0]); !slices.Equal(got, []string{"Board", "Inbox"}) {
		t.Fatalf("navigation rows %q", got)
	}
	if got := titles(sections[1]); len(got) != 0 || sections[1].Title != "Bots" || sections[1].Limit != 5 {
		t.Fatalf("Bots section %q limit=%d rows=%q", sections[1].Title, sections[1].Limit, got)
	}
	for _, entry := range sections[1].AddMenu {
		entry.Run()
	}
	if !slices.Equal(editors, []string{"bot", "group", "bot"}) {
		t.Fatalf("roster editors = %v", editors)
	}
}

func TestChatSidebarOrdersContactActivityAndProjectsWorkStatus(t *testing.T) {
	node := protocol.NodeID{1}
	roles := []protocol.RoleProfile{{ID: protocol.RoleID{2}, Name: "Zulu"}, {ID: protocol.RoleID{3}, Name: "Alpha"}, {ID: protocol.RoleID{4}, Name: "Recent"}}
	desk := view.Session{ID: protocol.SessionID{1}, Association: &view.ConversationAssociation{Namespace: assistantNamespace, Kind: service.BotDeskAssociation, ID: roles[2].ID.String()}}
	desk.Roles.Profiles = roles[2:]
	at := int64(1000)
	desk.Activity.Run = &protocol.ConversationRun{StartedMs: &at}
	p := &workbench{services: view.Services{Node: node}, data: catalog{roleDetails: make(map[string]roleMeta), teamDetails: make(map[string]teamMeta)}}
	p.data.addRoster(roles, nil)
	p.data.contacts = projectContacts(node, p.data.recipients, []view.Session{desk})
	for _, status := range []service.Status{service.InProgress, service.InReview} {
		p.items = append(p.items, service.Item{Node: node, Owner: "role:" + roles[2].ID.String(), Status: status})
	}
	rows := p.sidebarContacts()
	if len(rows) != 3 || rows[0].Name != "Recent" || rows[1].Name != "Alpha" || rows[2].Name != "Zulu" || rows[0].LastActivity != at || !rows[0].Waiting || !rows[0].Running || rows[1].Chatted {
		t.Fatalf("sidebar projection = %+v", rows)
	}
}

func TestChatSidebarListsSquadsApartFromBots(t *testing.T) {
	p := &workbench{loaded: true, services: view.Services{Node: protocol.NodeID{1}}}
	p.projection = screen{Contacts: []contactRow{
		{recipientRow: recipientRow{Key: "role:ada", Name: "Ada", Group: "role"}},
		{recipientRow: recipientRow{Key: "team:ship", Name: "Ship", Group: "team"}},
	}}
	var sections []native.SidebarSection
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, i18n.New(Locales))
		sections = p.chatSidebarSections(c, screenActions{})
	}, 320, 200)
	tester.SetLocale("en")
	tester.Frame()
	if len(sections) != 3 || sections[2].Title != "Groups" || sections[2].Add == nil {
		t.Fatalf("sections = %+v", sections)
	}
	if bots, squads := sections[1].Rows, sections[2].Rows; len(bots) != 1 || bots[0].Title != "Ada" || len(squads) != 1 || squads[0].Title != "Ship" {
		t.Fatalf("Bots %+v, group chats %+v", bots, squads)
	}
	// Even when empty, the group chats section stays visible with its add entry.
	p.projection.Contacts = p.projection.Contacts[:1]
	tester.Frame()
	if len(sections) != 3 || len(sections[2].Rows) != 0 || sections[2].Add == nil {
		t.Fatalf("empty group chats section missing or malformed: %+v", sections)
	}
}

func TestChatSidebarContextMenuAndEmptyGroupDescription(t *testing.T) {
	node := protocol.NodeID{1}
	var opened []string
	p := &workbench{loaded: true, services: view.Services{Node: node, OpenRosterEditor: func(n protocol.NodeID, kind, id string) bool {
		if n != node {
			t.Errorf("unexpected node %v", n)
		}
		opened = append(opened, kind+":"+id)
		return true
	}}}
	p.projection = screen{Contacts: []contactRow{
		{Node: node, recipientRow: recipientRow{Key: "role:ada", ID: "ada", Name: "Ada", Group: "role"}},
		{Node: node, recipientRow: recipientRow{Key: "team:ship", ID: "ship", Name: "Ship", Group: "team"}},
	}}
	var sections []native.SidebarSection
	cat := i18n.New(Locales)
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		sections = p.chatSidebarSections(c, screenActions{})
		renderContactInspector(c, p.projection, recipientInfo{
			Identity: recipientRow{Key: "team:ship", ID: "ship", Name: "Ship", Group: "team"},
			Contact:  &contactInfo{},
		}, screenActions{})
	}, 420, 320)
	tester.SetLocale("zh-CN")
	tester.Frame()
	if !tester.HasText("暂无该群组描述") {
		t.Fatalf("expected fallback group description, got %q", tester.Texts())
	}
	botMenu := sections[1].Rows[0].Menu
	groupMenu := sections[2].Rows[0].Menu
	if len(botMenu) != 2 || len(groupMenu) != 2 || !botMenu[1].Danger || !groupMenu[1].Danger {
		t.Fatalf("unexpected context menus: bot=%+v group=%+v", botMenu, groupMenu)
	}
	for _, entry := range append(botMenu, groupMenu...) {
		entry.Run()
	}
	if !slices.Equal(opened, []string{"bot:ada", "delete-bot:ada", "group:ship", "delete-group:ship"}) {
		t.Fatalf("context menu actions = %v", opened)
	}
}

func TestContactInspectorScopesWorkAndShowsRecentCompletions(t *testing.T) {
	node := protocol.NodeID{8}
	bot := recipientRow{Key: "role:active", Group: "role", Name: "Active"}
	p := workbench{services: view.Services{Node: node}, view: viewRecipient, data: catalog{roleDetails: map[string]roleMeta{bot.Key: {Model: "preferred", Description: "Checks work"}}}}
	for i := 1; i <= 8; i++ {
		p.items = append(p.items, service.Item{ID: uint64(i), Node: node, Owner: bot.Key, Status: service.Done, UpdatedAt: int64(i)})
	}
	p.items = append(p.items, service.Item{ID: 12, Node: node, Owner: bot.Key, Status: service.InReview}, service.Item{ID: 13, Node: node, Owner: "role:elsewhere", Status: service.InProgress})
	waiting := inboxRow{InboxItem: service.InboxItem{ID: 1, Item: 12, Kind: service.InboxReview}}
	other := inboxRow{InboxItem: service.InboxItem{ID: 2, Item: 13, Kind: service.InboxBlocked}}
	info := p.buildRecipientInfo(screen{Identity: bot, Inbox: []inboxRow{waiting, other}}).Contact
	if info == nil || info.Work.Total != 1 || info.Work.Waiting[0].ID != 1 {
		t.Fatalf("owner's open items on the contact's tasks = %+v", info.Work)
	}
	if len(info.Active) != 1 || info.Active[0].ID != 12 || len(info.Done) != 5 || info.Done[0].ID != 8 || info.Done[4].ID != 4 || info.Role.Model != "preferred" {
		t.Fatalf("inspector = %+v", info)
	}
}

func TestContactInspectorAlwaysRendersWaitingSectionWhenEmpty(t *testing.T) {
	node := protocol.NodeID{8}
	cat := i18n.New(Locales)
	for _, tc := range []struct {
		name    string
		row     recipientRow
		members []contactMember
	}{
		{"bot", recipientRow{Key: "role:ada", Group: "role", Name: "Ada"}, nil},
		{"group", recipientRow{Key: "team:eng", Group: "team", Name: "Engineering"}, []contactMember{{Row: recipientRow{Key: "role:ada", Group: "role", Name: "Ada"}, Description: "Builds things"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := workbench{services: view.Services{Node: node}, view: viewRecipient}
			s := screen{Identity: tc.row}
			info := p.buildRecipientInfo(s)
			if info == nil || info.Contact == nil || info.Contact.Work.Total != 0 {
				t.Fatalf("expected empty waiting info, got %+v", info)
			}
			info.Contact.Members = tc.members
			s.Inspector = info
			tester := ui.NewTester(func(c *ui.Context) {
				i18n.Bind(c, cat)
				theme.Apply(c, "", theme.Dark)
				renderChatInspector(c, s, screenActions{})
			}, 360, 960)
			tester.SetLocale("zh-CN")
			tester.Frame()
			if !tester.HasText(cat.In("zh-CN", "assistant_bot_waiting")) {
				t.Fatalf("missing waiting section heading in %q", tester.Texts())
			}
			if !tester.HasText(cat.In("zh-CN", "assistant_bot_waiting_empty")) {
				t.Fatalf("missing empty waiting message in %q", tester.Texts())
			}
			for _, key := range []string{"assistant_group_projects", "assistant_contact_channels", "assistant_channel_plugins_empty"} {
				if shown := tester.HasText(cat.In("zh-CN", key)); shown != (tc.row.Group == "team") {
					t.Errorf("group control %s visible in %s = %t", key, tc.name, shown)
				}
			}
			if _, ok := tester.AccessByRole(ui.RoleButton, cat.In("zh-CN", "assistant_channel_add")); ok != (tc.row.Group == "team") {
				t.Errorf("group channel add button visible in %s = %t", tc.name, ok)
			}
			if _, ok := tester.AccessByRole(ui.RoleMenuButton, cat.In("zh-CN", "assistant_group_bind_project")); ok != (tc.row.Group == "team") {
				t.Errorf("group project add button visible in %s = %t", tc.name, ok)
			}
			if len(tc.members) > 0 {
				membersBounds, okM := tester.Find(cat.In("zh-CN", "assistant_contact_members"))
				activeBounds, okA := tester.Find(cat.In("zh-CN", "assistant_contact_active"))
				waitingBounds, okW := tester.Find(cat.In("zh-CN", "assistant_bot_waiting"))
				if !okM || !okA || !okW || membersBounds.Y >= activeBounds.Y || membersBounds.Y >= waitingBounds.Y {
					t.Fatalf("expected members (%+v) above active (%+v) and waiting (%+v)", membersBounds, activeBounds, waitingBounds)
				}
			}
		})
	}
}

func TestArchivedContactActivityKeepsItsDateAndClearsWaiting(t *testing.T) {
	role := protocol.RoleProfile{ID: protocol.RoleID{7}, Name: "Old contact"}
	last := int64(450)
	seen := view.Session{Archived: true, ID: protocol.SessionID{9}, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: service.BotDeskAssociation, ID: role.ID.String()}}
	seen.Roles.Profiles = []protocol.RoleProfile{role}
	seen.Activity.Run = &protocol.ConversationRun{FinishedMs: &last}
	wait := protocol.ActivityWaitingApproval
	seen.Activity.Waiting = &wait
	rows := projectContacts(protocol.NodeID{1}, []recipient{{recipientRow: recipientRow{Key: "role:" + role.ID.String(), Group: "role"}}}, []view.Session{seen})
	if len(rows) != 1 || !rows[0].Chatted || rows[0].LastActivity != last || rows[0].Waiting {
		t.Fatalf("archived activity = %+v", rows)
	}
}

func TestOrdinaryConversationKeepsOnlyTheContactSidebarMounted(t *testing.T) {
	node := protocol.NodeID{2}
	p := workbench{view: viewInbox, loaded: true, visible: func() bool { return false }, services: view.Services{Node: node}, items: []service.Item{{Node: node, ID: 1, Status: service.InProgress}}}
	p.projectScreen()
	if p.projection.BoardActiveCount != 1 || p.projection.ProjectActivity != nil || p.projection.Items != nil || p.projection.Conversation.Render != nil {
		t.Fatalf("sidebar unexpectedly projected page content: %+v", p.projection)
	}
}

func TestContactWorkFollowsTheExecutorAcrossBoardReassignment(t *testing.T) {
	node := protocol.NodeID{1}
	builder := recipientRow{Key: "role:builder", Group: "role", Name: "Builder"}
	squad := recipientRow{Key: "team:release", Group: "team", Name: "Release"}
	p := workbench{
		services: view.Services{Node: node}, view: viewRecipient,
		data: catalog{contacts: []contactRow{{recipientRow: builder, Node: node}, {recipientRow: squad, Node: node}}},
		items: []service.Item{
			{ID: 1, Node: node, Owner: builder.Key, WorkExecutor: squad.Key, Assignment: protocol.SessionID{1}, Status: service.InProgress},
			{ID: 2, Node: node, Owner: builder.Key, WorkExecutor: squad.Key, Assignment: protocol.SessionID{2}, Status: service.InReview},
			{ID: 3, Node: node, Owner: builder.Key, WorkExecutor: squad.Key, Assignment: protocol.SessionID{3}, Status: service.Done},
			{ID: 4, Node: node, Owner: builder.Key, Assignment: protocol.SessionID{4}, Status: service.InProgress},
			{ID: 5, Node: node, Owner: builder.Key, Status: service.Todo},
			{ID: 6, Node: node, Owner: builder.Key, Status: service.Done},
		},
	}
	rows := p.sidebarContacts()
	if len(rows) != 2 || rows[0].Key != builder.Key || rows[0].Running || rows[0].Waiting || rows[1].Key != squad.Key || !rows[1].Running || !rows[1].Waiting {
		t.Fatalf("reassigned and legacy work gave the wrong contact a badge: %+v", rows)
	}
	info := p.buildRecipientInfo(screen{Identity: squad}).Contact
	if len(info.Active) != 2 || info.Active[0].ID != 1 || info.Active[1].ID != 2 || len(info.Done) != 1 || info.Done[0].ID != 3 {
		t.Fatalf("the original squad lost its work: %+v", info)
	}
	other := p.buildRecipientInfo(screen{Identity: builder}).Contact
	if len(other.Active) != 1 || other.Active[0].ID != 5 || len(other.Done) != 1 || other.Done[0].ID != 6 {
		t.Fatalf("the reassigned owner received execution history: %+v", other)
	}
}

func TestGroupInspectorIsolatesTasksBySourceGroupAndExcludesMemberDM(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	alice := recipientRow{Key: "role:alice", Group: "role", Name: "Alice"}
	groupA := recipientRow{Key: "team:alpha", Group: "team", Name: "Alpha Group"}
	groupB := recipientRow{Key: "team:beta", Group: "team", Name: "Beta Group"}

	p := workbench{
		services: view.Services{Node: node}, view: viewRecipient,
		data: catalog{contacts: []contactRow{
			{recipientRow: alice, Node: node},
			{recipientRow: groupA, Node: node},
			{recipientRow: groupB, Node: node},
		}},
		items: []service.Item{
			{ID: 1, Node: node, Project: proj, Title: "Alpha task by Alice", Owner: groupA.Key, WorkExecutor: alice.Key, SourceGroup: groupA.Key, Assignment: protocol.SessionID{1}, Status: service.InProgress},
			{ID: 2, Node: node, Project: proj, Title: "Beta task by Alice", Owner: groupB.Key, WorkExecutor: alice.Key, SourceGroup: groupB.Key, Assignment: protocol.SessionID{2}, Status: service.InProgress},
			{ID: 3, Node: node, Project: proj, Title: "Alice private DM", Owner: alice.Key, WorkExecutor: alice.Key, Assignment: protocol.SessionID{3}, Status: service.InProgress},
		},
	}

	s := screen{
		Identity:   groupA,
		Recipients: []recipientRow{alice, groupA, groupB},
	}
	infoA := p.buildRecipientInfo(s).Contact
	if len(infoA.Active) != 1 || infoA.Active[0].ID != 1 {
		t.Fatalf("Group A inspector active = %+v, want only ID 1 (excluding Beta and DM)", infoA.Active)
	}
	if got := groupTaskAssigneeName(nil, s, infoA, infoA.Active[0]); got != "Alice" {
		t.Fatalf("groupTaskAssigneeName = %q, want Alice", got)
	}
	infoB := p.buildRecipientInfo(screen{Identity: groupB, Recipients: s.Recipients}).Contact
	if len(infoB.Active) != 1 || infoB.Active[0].ID != 2 {
		t.Fatalf("Group B inspector active = %+v, want only ID 2", infoB.Active)
	}
	infoDM := p.buildRecipientInfo(screen{Identity: alice, Recipients: s.Recipients}).Contact
	if len(infoDM.Active) != 3 {
		t.Fatalf("Alice executor active count = %d, want 3 executed tasks", len(infoDM.Active))
	}
}
