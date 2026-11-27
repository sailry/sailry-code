package desktop

import (
	"context"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestSailryGroupDraftStaysProjectlessAcrossWorkspaceSelections(t *testing.T) {
	node, first, second := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	var roleDraft, teamDraft view.ConversationDraft
	roleDraft.Role[0], teamDraft.Team[0] = 4, 5
	role, team := "role:"+roleDraft.Role.String(), "team:"+teamDraft.Team.String()
	var mounts []view.ConversationSpec
	p := workbench{
		ctx: t.Context(), active: true, visible: func() bool { return true }, loaded: true,
		selected: sailry, project: first, conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{Node: node, MountConversation: func(spec view.ConversationSpec) view.Conversation {
			mounts = append(mounts, spec)
			return view.Conversation{
				Render: func(*ui.Context) {}, Close: func() {},
				SelectedSession: func() protocol.SessionID { return protocol.SessionID{} },
				HasDraft:        func() bool { return spec.Draft.Association.ID == sailry },
			}
		}},
		data: catalog{
			connected: true,
			projects:  []projectEntry{{}, {projectRow{Key: first.String()}, first}, {projectRow{Key: second.String()}, second}},
			recipients: []recipient{
				{recipientRow: recipientRow{Key: sailry}},
				{recipientRow{Key: role, Group: "role"}, roleDraft},
				{recipientRow{Key: team, Group: "team"}, teamDraft},
			},
		},
	}
	p.projectScreen()
	if len(mounts) != 1 {
		t.Fatalf("bot mounts = %d, want 1", len(mounts))
	}
	bot := mounts[0]
	var empty view.ConversationDraft
	if bot.Draft.Project != empty.Project || bot.Draft.Role != empty.Role || bot.Draft.Team != empty.Team {
		t.Fatalf("group draft inherited a project or roster: %+v", bot.Draft)
	}
	wantGroup := view.ConversationAssociation{Namespace: "sailry-code", Kind: view.GroupChatAssociationKind, ID: "sailry"}
	if got := bot.Draft.Association; got == nil || *got != wantGroup {
		t.Fatalf("Sailry draft association = %+v, want %+v", got, wantGroup)
	}
	admitted := view.Session{ID: protocol.SessionID{6}, Association: &wantGroup}
	if !bot.Match(admitted) || bot.ReadOnlyHistory(admitted) {
		t.Fatal("the group mount did not adopt its projectless admission")
	}
	if bot.SelectWorkspaceProject != nil || len(p.projection.Projects) != 0 || !bot.CanSend() {
		t.Fatal("bot should have a writable projectless composer without a project control")
	}
	p.selectProject(second.String())
	if p.project != first {
		t.Fatal("a stale project action changed the workspace while on the bot")
	}

	p.selectRecipient(role)
	p.projectScreen()
	if len(mounts) != 2 {
		t.Fatalf("mounts after selecting role = %d, want 2", len(mounts))
	}
	roleMount := mounts[1]
	if roleMount.Draft.Role != roleDraft.Role || roleMount.Draft.Project != first || roleMount.SelectWorkspaceProject == nil || roleMount.ReadOnlyHistory != nil || bot.CanSend() {
		t.Fatal("role mount lost its project or did not suspend the group draft")
	}
	if got := roleMount.Draft.Association; got == nil || *got != (view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: role}) {
		t.Fatalf("role chat association = %+v", got)
	}
	roleMount.SelectWorkspaceProject(second)
	p.selectRecipient(team)
	p.projectScreen()
	if len(mounts) != 3 {
		t.Fatalf("mounts after selecting team = %d, want 3", len(mounts))
	}
	teamMount := mounts[2]
	if teamMount.Draft.Team != teamDraft.Team || teamMount.Draft.Project != second || teamMount.SelectWorkspaceProject == nil || teamMount.ReadOnlyHistory != nil {
		t.Fatal("team mount lost its project")
	}
	if got := teamMount.Draft.Association; got == nil || *got != (view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: team}) {
		t.Fatalf("team chat association = %+v", got)
	}

	p.selectRecipient(sailry)
	p.projectScreen()
	if len(mounts) != 3 || !bot.CanSend() || p.project != second || p.scope().Project != (protocol.ProjectID{}) {
		t.Fatal("switching recipients or projects moved or replaced the bot draft")
	}
}

func TestSailryHistoryRequiresExplicitOwnershipAndFocusesExactSession(t *testing.T) {
	node, workspace, old := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	global, associated := assignmentParent(4, sailry, nil), assignmentParent(5, sailry, &old)
	group := assignmentParent(11, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	bound, unrelated := assignmentParent(6, "", &old), assignmentParent(7, "", &old)
	associated.Activity.Title, bound.Activity.Title = "Same title", "Same title"
	archived := assignmentParent(8, sailry, &old)
	archived.Archived = true
	delegated := assignmentChild(t, 9, associated, "Assignment", 12)
	delegated.Association = associated.Association
	snap := testprotocol.Snapshot{Sessions: []view.Session{global, associated, bound, unrelated, archived, delegated, group}}
	legacy := service.Binding{Scope: service.Scope{Node: node, Project: old, Target: sailry}, Session: bound.ID, Ready: true}
	wrongNode := service.Binding{Scope: service.Scope{Node: protocol.NodeID{10}, Project: old, Target: sailry}, Session: unrelated.ID, Ready: true}
	var spec view.ConversationSpec
	var selected, unavailable protocol.SessionID
	p := workbench{
		active: true, visible: func() bool { return true }, loaded: true,
		selected: "role:current", project: workspace, store: service.NewStore(t.TempDir()),
		conversations: make(map[service.Scope]view.Conversation), bindings: []service.Binding{legacy, wrongNode},
		items: []service.Item{{ID: 1, Node: node, Project: old, Session: bound.ID}},
		services: view.Services{
			Node: node, Connected: func() bool { return true },
			Snapshot:    func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
			OpenSession: func(protocol.NodeID, protocol.SessionID) { t.Fatal("legacy Bot history escaped its read-only mount") },
		},
	}
	p.services.MountConversation = func(s view.ConversationSpec) view.Conversation {
		spec = s
		return view.Conversation{
			Render: func(*ui.Context) {}, Close: func() {},
			SelectedSession: func() protocol.SessionID { return selected },
			FocusSession: func(id protocol.SessionID) bool {
				session := p.data.sessions[id]
				if id == unavailable || !(s.Match(session) || s.ReadOnlyHistory(session)) {
					return false
				}
				selected = id
				return true
			},
		}
	}
	p.data = readCatalog(p.services, p.scope().Project, p.bindings)
	if _, ok := p.conversationSession(legacy.Scope); ok {
		t.Fatal("an old ready binding became a project-scoped default")
	}

	for _, history := range []view.Session{associated, bound} {
		p.openSession(node, history.ID)
		p.projectScreen()
		if p.selected != sailry || p.project != workspace || p.projection.Session != history.ID || !p.projection.ReadOnly || p.projection.CanLink || spec.CanSend() {
			t.Fatalf("history %v changed scope, selected the wrong session, or allowed writes: %+v", history.ID, p.projection)
		}
		if spec.Match(history) || !spec.ReadOnlyHistory(history) {
			t.Fatalf("history %v was not isolated from default/admission matching", history.ID)
		}
	}
	if len(p.projection.Linked) != 1 || p.projection.Linked[0].Session != bound.ID {
		t.Fatal("the exact historical board reference was lost")
	}
	wrongProject := bound
	wrongProject.Project = &workspace
	foreignAssociation := bound
	foreignAssociation.Association = &view.ConversationAssociation{Namespace: "other", Kind: assistantAssociation, ID: sailry}
	for _, session := range []view.Session{global, group, unrelated, archived, delegated, wrongProject, foreignAssociation} {
		if spec.ReadOnlyHistory(session) {
			t.Fatalf("unrelated or unavailable session %v matched legacy history", session.ID)
		}
	}

	unavailable = associated.ID
	p.openSession(node, associated.ID)
	if selected != bound.ID || p.opened == nil || *p.opened != bound.ID {
		t.Fatal("a failed exact history focus replaced the current conversation")
	}
	p.openSession(node, global.ID)
	p.projectScreen()
	if !spec.Match(global) || !spec.CanSend() || !p.projection.CanLink || p.projection.Identity.nameKey != sailryBotNameKey || global.Association.Kind != assistantAssociation {
		t.Fatal("projectless Bot history lost its original type or write access")
	}
	p.openSession(node, group.ID)
	p.projectScreen()
	if selected != group.ID || p.project != workspace || !spec.CanSend() || p.projection.Identity.nameKey != sailryGroupChatNameKey {
		t.Fatal("global group chat could not be opened by its exact activity ID")
	}
}

func TestSailryGroupChatRequiresExactAssociationAndNoProject(t *testing.T) {
	project := protocol.ProjectID{2}
	group := assignmentParent(1, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	if associatedRecipient(group) != sailry {
		t.Fatal("group chat is not owned by the global recipient")
	}
	for _, tc := range []struct {
		name    string
		project *protocol.ProjectID
		assoc   view.ConversationAssociation
	}{
		{"project", &project, *group.Association},
		{"namespace", nil, view.ConversationAssociation{Namespace: "other", Kind: view.GroupChatAssociationKind, ID: sailry}},
		{"role", nil, view.ConversationAssociation{Namespace: assistantNamespace, Kind: view.GroupChatAssociationKind, ID: "role:other"}},
		{"team", nil, view.ConversationAssociation{Namespace: assistantNamespace, Kind: view.GroupChatAssociationKind, ID: "team:other"}},
	} {
		session := group
		session.Project, session.Association = tc.project, &tc.assoc
		if got := associatedRecipient(session); got != "" {
			t.Errorf("%s: invalid group chat was claimed by %q", tc.name, got)
		}
	}
}

func TestSailryNavigationAndWelcomeUseLocalizedIdentity(t *testing.T) {
	catalog := i18n.New(Locales)
	legacy := assignmentParent(1, sailry, nil)
	snap := testprotocol.Snapshot{Sessions: []view.Session{legacy}}
	var selected protocol.SessionID
	var welcome string
	p := workbench{
		selected: sailry, loaded: true, conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{
			Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
			MountConversation: func(spec view.ConversationSpec) view.Conversation {
				return view.Conversation{
					Render: func(_ *ui.Context) { welcome = spec.Identity().Name }, Close: func() {},
					SelectedSession: func() protocol.SessionID { return selected },
				}
			},
		},
	}
	p.data = readCatalog(p.services, protocol.ProjectID{}, nil)
	p.projectScreen()
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Row(c).Fill().Children(func() {
			ui.Column(c.Key("sidebar")).Width(180).FillHeight().Children(func() {
				renderNavigation(c.Key("navigation"), p.projection, screenActions{})
			})
			ui.Column(c.Key("main")).Grow(1).Children(func() {
				renderTitle(c.Key("header"), p.projection, screenActions{})
				p.projection.Conversation.Render(c.Key("welcome"))
			})
		})
	}, 400, 300)
	for _, tc := range []struct{ locale, group, bot string }{
		{"en", "Sailry Group Chat", "Sailry Bot"}, {"zh-CN", "Sailry 群聊", "Sailry 助手"},
	} {
		tester.SetLocale(tc.locale)
		selected = protocol.SessionID{}
		p.projectScreen()
		tester.Frame()
		if _, ok := tester.AccessByRole(ui.RoleButton, tc.group); !ok || welcome != tc.group {
			t.Fatalf("%s: group navigation or welcome missing (welcome %q)", tc.locale, welcome)
		}
		selected = legacy.ID
		p.projectScreen()
		tester.Frame()
		if _, ok := tester.AccessByRole(ui.RoleButton, tc.group); !ok || welcome != tc.bot || !tester.HasText(tc.bot) {
			t.Fatalf("%s: private history changed the navigation title or lost its own title (welcome %q)", tc.locale, welcome)
		}
	}
}

func TestSailryDoesNotRecoverProjectBoundLegacyCreation(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	store := service.NewStore(t.TempDir())
	scope := service.Scope{Node: node, Project: project, Target: sailry}
	command, err := nodeCommand("create_session", map[string]any{"project": project, "config": nil})
	if err != nil {
		t.Fatal(err)
	}
	pending := service.Binding{Scope: scope, Pending: &protocol.Request{ID: protocol.RequestID{3}, Target: node, Command: command}}
	if err := store.SaveBinding(service.Binding{Scope: scope}, pending); err != nil {
		t.Fatal(err)
	}
	p := workbench{
		selected: sailry, project: project, store: store, active: true, loaded: true,
		bindings: []service.Binding{pending}, readContext: t.Context(),
		data: catalog{connected: true, recipients: []recipient{{recipientRow: recipientRow{Key: sailry}}}},
		services: view.Services{
			Node: node, Async: func(f func()) bool { f(); return true }, Post: func(f func(*ui.Context)) bool { f(nil); return true },
			Resolve: func(context.Context, protocol.Request) (view.Receipt, error) {
				t.Fatal("global Bot selection inspected a project-bound request")
				return view.Receipt{}, nil
			},
		},
	}
	p.recoverLegacyBinding()
	_, bindings, err := store.Read()
	if err != nil || len(bindings) != 1 || bindings[0].Scope != scope || bindings[0].Pending == nil || bindings[0].Pending.ID != pending.Pending.ID {
		t.Fatalf("project-bound request was changed: %+v, %v", bindings, err)
	}
}
