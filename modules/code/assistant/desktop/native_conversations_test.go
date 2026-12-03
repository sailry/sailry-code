package desktop

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

const testBotID = "test-bot-1"

func managerTestSession(id byte) view.Session {
	return view.Session{
		ID: protocol.SessionID{id},
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace,
			Kind:      view.GroupChatAssociationKind,
			ID:        sailry,
		},
	}
}

func TestBotAndSquadDeskAllowMultipleActiveSessions(t *testing.T) {
	node := protocol.NodeID{1}
	roleID := protocol.RoleID{2}
	teamID := protocol.TeamID{3}
	cases := []struct {
		name   string
		target string
		kind   string
		id     string
		roles  testprotocol.RoleSnapshot
	}{
		{
			name:   "bot_desk",
			target: "role:" + roleID.String(),
			kind:   service.BotDeskAssociation,
			id:     roleID.String(),
			roles:  testprotocol.RoleSnapshot{Profiles: []protocol.RoleProfile{{ID: roleID, Name: "Helper"}}},
		},
		{
			name:   "squad_desk",
			target: "team:" + teamID.String(),
			kind:   service.SquadDeskAssociation,
			id:     teamID.String(),
			roles:  testprotocol.RoleSnapshot{Team: &protocol.TeamReference{ID: teamID, Revision: 1}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assoc := &view.ConversationAssociation{Namespace: assistantNamespace, Kind: tc.kind, ID: tc.id}
			s0 := view.Session{ID: protocol.SessionID{10}, Association: assoc, Roles: tc.roles, Archived: true}
			s1 := view.Session{ID: protocol.SessionID{11}, Association: assoc, Roles: tc.roles}
			s2 := view.Session{ID: protocol.SessionID{12}, Association: assoc, Roles: tc.roles}
			var spec view.ConversationSpec
			p := workbench{
				ctx: t.Context(), active: true, visible: func() bool { return true }, loaded: true,
				selected: tc.target, conversations: make(map[service.Scope]view.Conversation),
				services: view.Services{
					Node: node,
					MountConversation: func(s view.ConversationSpec) view.Conversation {
						spec = s
						return view.Conversation{
							Render: func(*ui.Context) {}, Close: func() {},
							SelectedSession: func() protocol.SessionID { return s1.ID },
						}
					},
				},
				data: catalog{
					connected:   true,
					teamDetails: make(map[string]teamMeta),
					roleDetails: make(map[string]roleMeta),
					associated: map[service.Scope]protocol.SessionID{
						{Node: node, Target: tc.target}: s1.ID,
					},
					sessions: map[protocol.SessionID]view.Session{s0.ID: s0, s1.ID: s1},
				},
			}
			p.data.addRoster([]protocol.RoleProfile{{ID: roleID, Name: "Helper"}}, []protocol.TeamProfile{{ID: teamID, Name: "Squad", Members: []protocol.RoleID{roleID}, Lead: &roleID}})
			p.projectScreen()
			if !spec.Match(s2) || spec.ReadOnlyHistory(s2) {
				t.Fatalf("newly created session s2 did not match writable scope: match=%v ro=%v", spec.Match(s2), spec.ReadOnlyHistory(s2))
			}
			if !spec.Match(s1) || spec.ReadOnlyHistory(s1) {
				t.Fatalf("existing active session s1 lost writable match: match=%v ro=%v", spec.Match(s1), spec.ReadOnlyHistory(s1))
			}
			if spec.Match(s0) || !spec.ReadOnlyHistory(s0) {
				t.Fatalf("archived session s0 was not read-only history: match=%v ro=%v", spec.Match(s0), spec.ReadOnlyHistory(s0))
			}
		})
	}
}

func TestRecipientDraftsStayProjectlessAcrossBoardFilters(t *testing.T) {
	node, first, second := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	var roleDraft, teamDraft view.ConversationDraft
	roleDraft.Role[0], teamDraft.Team[0] = 4, 5
	role, team := "role:"+roleDraft.Role.String(), "team:"+teamDraft.Team.String()
	group := service.Group{ID: "009dc909904e4f93959d514e03e56228", Name: "Release Sync"}
	groupKey := group.Key()
	var mounts []view.ConversationSpec
	p := workbench{
		ctx: t.Context(), active: true, visible: func() bool { return true }, loaded: true,
		selected: sailry, view: viewRecords, conversations: make(map[service.Scope]view.Conversation),
		items: []service.Item{{ID: 1, Node: node, Project: first}, {ID: 2, Node: node, Project: second}, {ID: 3, Node: node}},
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
			groups:    map[string]service.Group{groupKey: group},
			projects:  []projectEntry{{}, {projectRow{Key: first.String()}, first}, {projectRow{Key: second.String()}, second}},
			recipients: []recipient{
				{recipientRow: recipientRow{Key: sailry}},
				{recipientRow: recipientRow{Key: groupKey, Name: group.Name, Group: groupRecipientKind}},
				{recipientRow{Key: role, Group: "role"}, roleDraft},
				{recipientRow{Key: team, Group: "team"}, teamDraft},
			},
		},
	}
	p.projectScreen()
	if len(p.projection.Items) != 3 || len(p.projection.Projects) != 3 || len(mounts) != 0 {
		t.Fatalf("records view lost its items/projects or mounted a recipient: %+v", p.projection)
	}
	p.selectRecipient(sailry)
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
	if bot.SelectWorkspaceProject != nil || !bot.ProjectMentions || len(p.projection.Projects) != 3 || !bot.CanSend() {
		t.Fatal("bot should offer project references, not a project picker")
	}

	for _, cc := range []struct {
		target, kind, id, directory string
	}{
		{role, service.BotDeskAssociation, roleDraft.Role.String(), "role"},
		{team, service.SquadDeskAssociation, teamDraft.Team.String(), "team"},
	} {
		p.selectRecipient(cc.target)
		p.projectScreen()
		desk := mounts[len(mounts)-1]
		wantExecMentions := cc.kind != service.SquadDeskAssociation
		if p.selected != cc.target || !desk.CanSend() || desk.Draft.Project != (protocol.ProjectID{}) ||
			desk.Draft.Association.Kind != cc.kind || desk.Draft.Association.ID != cc.id || desk.Draft.Association.RequestedDirectory != cc.directory ||
			!desk.ProjectMentions || !desk.HideWelcomeShortcuts || !desk.HideNewSession || !desk.HideHistory || desk.ExecutorMentions != wantExecMentions || bot.CanSend() {
			t.Fatalf("incorrect contact desk %s: %+v", cc.target, desk.Draft)
		}
	}
	p.selectRecipient(groupKey)
	p.projectScreen()
	if len(mounts) != 3 || p.selected != team {
		t.Fatal("a retired group changed the active desk")
	}
	p.selectRecipient(sailry)
	p.projectScreen()
	if len(p.projection.Items) != 3 || !bot.CanSend() || bot.Draft.Project != empty.Project {
		t.Fatal("switching back to Sailry altered its draft")
	}
	p.showRecords("")
	p.projectScreen()
	if got := p.projection.Items; len(got) != 3 {
		t.Fatalf("records items = %+v", got)
	}
	for i, mount := range mounts {
		if !mount.HideModeControls || !mount.HideTurnMenus {
			t.Fatalf("Bot chat mount %d offers mode/permission controls or turn menus", i)
		}
	}

	p.selectRecipient(sailry)
	p.projectScreen()
	if len(mounts) != 3 || !bot.CanSend() || p.scope().Project != (protocol.ProjectID{}) {
		t.Fatal("switching recipients or views moved or replaced the bot draft")
	}
}

func TestGroupReadinessBlocksSendUntilCoordinatorOrMembersSet(t *testing.T) {
	node := protocol.NodeID{1}
	leadID := protocol.RoleID{2}
	memberID := protocol.RoleID{3}
	emptyTeam := protocol.TeamProfile{ID: protocol.TeamID{4}, Name: "Empty"}
	multiNoLead := protocol.TeamProfile{ID: protocol.TeamID{5}, Name: "Multi", Members: []protocol.RoleID{leadID, memberID}}
	multiNoModel := protocol.TeamProfile{ID: protocol.TeamID{7}, Name: "NoModel", Members: []protocol.RoleID{leadID, memberID}, Lead: &leadID}
	multiWithLead := protocol.TeamProfile{ID: protocol.TeamID{6}, Name: "Ready", Members: []protocol.RoleID{leadID, memberID}, Lead: &leadID, MemberModels: map[protocol.RoleID]protocol.RoleModel{leadID: {Model: "claude-sonnet"}}}
	unconfiguredBotID := protocol.RoleID{8}

	var mounts []view.ConversationSpec
	var opened []string
	p := workbench{
		ctx: t.Context(), active: true, visible: func() bool { return true }, loaded: true,
		selected: sailry, conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{
			Node: node,
			OpenRosterEditor: func(_ protocol.NodeID, kind, id string) bool {
				opened = append(opened, kind+":"+id)
				return true
			},
			MountConversation: func(spec view.ConversationSpec) view.Conversation {
				mounts = append(mounts, spec)
				return view.Conversation{
					Render: func(*ui.Context) {}, Close: func() {},
					SelectedSession: func() protocol.SessionID { return protocol.SessionID{} },
				}
			},
		},
		data: catalog{connected: true, teamDetails: make(map[string]teamMeta), roleDetails: make(map[string]roleMeta)},
	}
	p.data.addRoster([]protocol.RoleProfile{{ID: leadID, Name: "Lead"}, {ID: memberID, Name: "Member"}, {ID: unconfiguredBotID, Name: "NoModelBot"}}, []protocol.TeamProfile{emptyTeam, multiNoLead, multiNoModel, multiWithLead})

	p.selectRecipient("team:" + emptyTeam.ID.String())
	p.projectScreen()
	if mounts[0].CanSend() {
		t.Fatal("empty group chat should disable sending")
	}
	cat := i18n.New(Locales)
	var emptyNotice *view.ComposerNotice
	testerEmpty := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		emptyNotice = mounts[0].ComposerNotice(c)
	}, 600, 120, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	testerEmpty.SetLocale("en")
	testerEmpty.Frame()
	if emptyNotice == nil || !emptyNotice.Warning || emptyNotice.Text != cat.In("en", "assistant_group_members_needed") || emptyNotice.ActionLabel != cat.In("en", "assistant_card_group_settings") || emptyNotice.OnAction == nil {
		t.Fatalf("unexpected empty group notice: %+v", emptyNotice)
	}

	p.selectRecipient("team:" + multiNoLead.ID.String())
	p.projectScreen()
	specNoLead := mounts[1]
	if specNoLead.CanSend() {
		t.Fatal("multi-member group without coordinator should disable sending")
	}
	if specNoLead.ComposerTop != nil || specNoLead.ComposerNotice == nil {
		t.Fatalf("expected coordinator prompt via ComposerNotice instead of ComposerTop")
	}
	var notice *view.ComposerNotice
	tester := ui.NewTesterWith(func(c *ui.Context) {
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		notice = specNoLead.ComposerNotice(c)
	}, 600, 120, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	tester.SetLocale("en")
	tester.Frame()
	if notice == nil || !notice.Warning || notice.Text != cat.In("en", "assistant_group_lead_needed") || notice.ActionLabel != cat.In("en", "assistant_group_choose_lead") || notice.OnAction == nil {
		t.Fatalf("unexpected coordinator notice: %+v", notice)
	}
	notice.OnAction()
	if !slices.Equal(opened, []string{"group:" + multiNoLead.ID.String()}) {
		t.Fatalf("choose coordinator opened %v", opened)
	}

	p.selectRecipient("team:" + multiNoModel.ID.String())
	p.projectScreen()
	specNoModel := mounts[2]
	if specNoModel.CanSend() {
		t.Fatal("group without a configured model should disable sending")
	}
	var groupModelNotice *view.ComposerNotice
	testerNoModel := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		groupModelNotice = specNoModel.ComposerNotice(c)
	}, 400, 100)
	testerNoModel.SetLocale("en")
	testerNoModel.Frame()
	if groupModelNotice == nil || !groupModelNotice.Warning || groupModelNotice.Text != cat.In("en", "assistant_group_model_needed") || groupModelNotice.ActionLabel != cat.In("en", "assistant_choose_model") || groupModelNotice.OnAction == nil {
		t.Fatalf("unexpected group model notice: %+v", groupModelNotice)
	}
	opened = nil
	groupModelNotice.OnAction()
	if !slices.Equal(opened, []string{"group:" + multiNoModel.ID.String()}) {
		t.Fatalf("choose group model opened %v", opened)
	}

	p.selectRecipient("role:" + unconfiguredBotID.String())
	p.projectScreen()
	specBotNoModel := mounts[3]
	if specBotNoModel.CanSend() {
		t.Fatal("Bot without a configured model should disable sending")
	}
	var botModelNotice *view.ComposerNotice
	testerBotNoModel := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		botModelNotice = specBotNoModel.ComposerNotice(c)
	}, 400, 100)
	testerBotNoModel.SetLocale("en")
	testerBotNoModel.Frame()
	if botModelNotice == nil || !botModelNotice.Warning || botModelNotice.Text != cat.In("en", "assistant_bot_model_needed") || botModelNotice.ActionLabel != cat.In("en", "assistant_choose_model") || botModelNotice.OnAction == nil {
		t.Fatalf("unexpected Bot model notice: %+v", botModelNotice)
	}
	opened = nil
	botModelNotice.OnAction()
	if !slices.Equal(opened, []string{"bot:" + unconfiguredBotID.String()}) {
		t.Fatalf("choose Bot model opened %v", opened)
	}

	p.selectRecipient("team:" + multiWithLead.ID.String())
	p.projectScreen()
	if !mounts[4].CanSend() {
		t.Fatal("group with coordinator and model should allow sending")
	}
	var readyNotice *view.ComposerNotice
	testerReady := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, cat)
		readyNotice = mounts[4].ComposerNotice(c)
	}, 300, 80)
	testerReady.SetLocale("en")
	testerReady.Frame()
	if readyNotice != nil {
		t.Fatalf("ready group should not emit ComposerNotice: %+v", readyNotice)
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
	snap := testprotocol.Snapshot{Sessions: []view.Session{global, associated, bound, unrelated, archived, delegated, group}, Projects: []protocol.Project{{ID: workspace}, {ID: old}}}
	legacy := service.Binding{Scope: service.Scope{Node: node, Project: old, Target: sailry}, Session: bound.ID, Ready: true}
	wrongNode := service.Binding{Scope: service.Scope{Node: protocol.NodeID{10}, Project: old, Target: sailry}, Session: unrelated.ID, Ready: true}
	var spec view.ConversationSpec
	var selected, unavailable protocol.SessionID
	p := workbench{
		active: true, visible: func() bool { return true }, loaded: true,
		selected: "role:current", store: service.NewStore(t.TempDir()),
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
				if id == unavailable {
					selected = protocol.SessionID{}
					return false
				}
				if !(s.Match(session) || s.ReadOnlyHistory(session)) {
					return false
				}
				selected = id
				return true
			},
		}
	}
	p.data = readCatalog(p.services, p.bindings)
	if _, ok := p.conversationSession(legacy.Scope); ok {
		t.Fatal("an old ready binding became a project-scoped default")
	}

	for _, history := range []view.Session{archived, associated, bound} {
		p.openSession(node, history.ID)
		p.projectScreen()
		if p.selected != sailry || p.projection.Session != history.ID || !p.projection.ReadOnly || spec.CanSend() {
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
	for _, session := range []view.Session{global, group, unrelated, delegated, wrongProject, foreignAssociation} {
		if spec.ReadOnlyHistory(session) {
			t.Fatalf("unrelated or unavailable session %v matched legacy history", session.ID)
		}
	}

	unavailable = associated.ID
	p.openSession(node, associated.ID)
	if selected != (protocol.SessionID{}) || p.opened == nil || *p.opened != selected {
		t.Fatal("missing history did not select a fresh draft")
	}
	p.openSession(node, global.ID)
	p.projectScreen()
	if !spec.Match(global) || !spec.CanSend() || p.projection.ReadOnly || p.projection.Identity.nameKey != assistantBotNameKey || global.Association.Kind != assistantAssociation {
		t.Fatal("projectless Bot history lost its original type or write access")
	}
	p.openSession(node, group.ID)
	p.projectScreen()
	if selected != group.ID || !spec.CanSend() || p.projection.Identity.nameKey != assistantBotNameKey {
		t.Fatal("global group chat could not be opened by its exact activity ID")
	}
}

func TestRoleAndTeamProjectHistoryRequiresExactOwnership(t *testing.T) {
	for _, group := range []string{"role", "team"} {
		t.Run(group, func(t *testing.T) {
			node, project, other := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
			var draft view.ConversationDraft
			var snap testprotocol.Snapshot
			var target string
			if group == "role" {
				draft.Role[0] = 4
				target = "role:" + draft.Role.String()
				snap.Roles = slices.Grow(snap.Roles, 1)[:1]
				snap.Roles[0].ID = draft.Role
			} else {
				draft.Team[0] = 4
				target = "team:" + draft.Team.String()
				snap.Teams = slices.Grow(snap.Teams, 1)[:1]
				snap.Teams[0].ID = draft.Team
			}
			chat := func(id byte, key string, project *protocol.ProjectID) view.Session {
				s := assignmentParent(id, key, project)
				s.Activity.Title = "Same title"
				if group == "role" {
					s.Roles.Profiles = slices.Grow(s.Roles.Profiles, 1)[:1]
					s.Roles.Profiles[0].ID = draft.Role
				} else {
					s.Roles.Team = &protocol.TeamReference{ID: draft.Team}
				}
				return s
			}
			associated, bound, ordinary := chat(5, target, &project), chat(6, "", &other), chat(7, "", &project)
			snap.Projects = []protocol.Project{{ID: project}}
			snap.Sessions = []view.Session{associated, bound, ordinary}
			legacyScope := service.Scope{Node: node, Project: other, Target: target}
			var spec view.ConversationSpec
			var selected, unavailable protocol.SessionID
			var openedOutside bool
			p := workbench{
				active: true, visible: func() bool { return true }, loaded: true, selected: sailry,
				store:         service.NewStore(t.TempDir()),
				conversations: make(map[service.Scope]view.Conversation),
				bindings:      []service.Binding{{Scope: legacyScope, Session: bound.ID, Ready: true}},
				items:         []service.Item{{ID: 1, Node: node, Project: other, Session: bound.ID}},
				services: view.Services{
					Node: node, Connected: func() bool { return true },
					Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
					OpenSession: func(gotNode protocol.NodeID, id protocol.SessionID) {
						if gotNode != node || id != ordinary.ID {
							t.Fatalf("unexpected project-page route: %v/%v", gotNode, id)
						}
						openedOutside = true
					},
				},
			}
			p.services.MountConversation = func(s view.ConversationSpec) view.Conversation {
				spec = s
				return view.Conversation{
					Render: func(*ui.Context) {}, Close: func() {},
					SelectedSession: func() protocol.SessionID { return selected },
					FocusSession: func(id protocol.SessionID) bool {
						session := p.data.sessions[id]
						if id == unavailable {
							selected = protocol.SessionID{}
							return false
						}
						if !(s.Match(session) || s.ReadOnlyHistory(session)) {
							return false
						}
						selected = id
						return true
					},
				}
			}
			p.data = readCatalog(p.services, p.bindings)
			p.projectScreen()
			if p.projection.Session != (protocol.SessionID{}) || !spec.CanSend() {
				t.Fatal("project history displaced the writable Sailry draft")
			}
			p.openSession(node, associated.ID)
			p.projectScreen()
			if p.projection.Session != associated.ID || !spec.ReadOnlyHistory(associated) || spec.Match(associated) || spec.CanSend() {
				t.Fatalf("associated history was not opened by exact ID as read-only: %+v", p.projection)
			}
			p.openSession(node, bound.ID)
			p.projectScreen()
			if p.projection.Session != bound.ID || !spec.ReadOnlyHistory(bound) || spec.Match(bound) || spec.CanSend() || !p.projection.ReadOnly {
				t.Fatalf("bound history did not retain its original project or stay read-only: %+v", p.projection)
			}
			if links := p.projection.Linked; len(links) != 1 || links[0].Project != other || links[0].Session != bound.ID {
				t.Fatalf("stored board reference was lost: %+v", links)
			}
			wrongProject, wrongRoster := bound, associated
			wrongProject.Project = &project
			wrongRoster.Roles = testprotocol.RoleSnapshot{}
			if spec.ReadOnlyHistory(ordinary) || spec.ReadOnlyHistory(wrongProject) || spec.ReadOnlyHistory(wrongRoster) {
				t.Fatal("history accepted an unbound session, a different project, or a different roster")
			}
			unavailable = associated.ID
			p.openSession(node, associated.ID)
			if selected != (protocol.SessionID{}) || p.opened == nil || *p.opened != selected {
				t.Fatal("missing history did not select a fresh draft")
			}
			p.openSession(node, ordinary.ID)
			if !openedOutside || selected != (protocol.SessionID{}) {
				t.Fatal("ordinary project chat was claimed by its matching role or team")
			}
			if admitted := chat(8, target, nil); spec.Match(admitted) || !spec.ReadOnlyHistory(admitted) {
				t.Fatal("retired projectless conversation entered the writable scope")
			}
		})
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
	p.data = readCatalog(p.services, nil)
	p.projectScreen()
	tester := ui.NewTester(func(c *ui.Context) {
		i18n.Bind(c, catalog)
		theme.Apply(c, "", theme.Light)
		ui.Row(c).Fill().Children(func() {
			ui.Column(c.Key("sidebar")).Width(180).FillHeight().Children(func() {
				if rows := p.chatSidebarSections(c, screenActions{})[1].Rows; len(rows) != 0 {
					t.Errorf("expected no built-in Sailry row in Bots sidebar, got %+v", rows)
				}
			})
			ui.Column(c.Key("main")).Grow(1).Children(func() {
				renderTitle(c.Key("header"), p.projection)
				p.projection.Conversation.Render(c.Key("welcome"))
			})
		})
	}, 400, 300)
	for _, tc := range []struct{ locale, group, bot string }{
		{"en", "Sailry", "Sailry"}, {"zh-CN", "Sailry", "Sailry"},
	} {
		tester.SetLocale(tc.locale)
		selected = protocol.SessionID{}
		p.projectScreen()
		tester.Frame()
		if welcome != tc.group {
			t.Fatalf("%s: Bot welcome missing (welcome %q)", tc.locale, welcome)
		}
		selected = legacy.ID
		p.projectScreen()
		tester.Frame()
		if welcome != tc.bot || !tester.HasText(tc.bot) {
			t.Fatalf("%s: private history lost its own title (welcome %q)", tc.locale, welcome)
		}
	}
}

func TestRecipientsDoNotRecoverProjectBoundLegacyCreation(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	command, err := nodeCommand("create_session", map[string]any{"project": project, "config": nil})
	if err != nil {
		t.Fatal(err)
	}
	var draft view.ConversationDraft
	draft.Role[0], draft.Team[0] = 4, 5
	for _, target := range []string{sailry, "role:" + draft.Role.String(), "team:" + draft.Team.String()} {
		t.Run(target, func(t *testing.T) {
			store := service.NewStore(t.TempDir())
			scope := service.Scope{Node: node, Project: project, Target: target}
			pending := service.Binding{Scope: scope, Pending: &protocol.Request{ID: protocol.RequestID{3}, Target: node, Command: command}}
			if err := store.SaveBinding(service.Binding{Scope: scope}, pending); err != nil {
				t.Fatal(err)
			}
			p := workbench{
				selected: target, store: store, active: true, loaded: true,
				bindings: []service.Binding{pending}, readContext: t.Context(),
				data: catalog{connected: true, recipients: []recipient{{recipientRow: recipientRow{Key: target}}}},
				services: view.Services{
					Node: node, Async: func(f func()) bool { f(); return true }, Post: func(f func(*ui.Context)) bool { f(nil); return true },
					Resolve: func(context.Context, protocol.Request) (view.Receipt, error) {
						t.Fatal("recipient selection inspected a project-bound request")
						return view.Receipt{}, nil
					},
				},
			}
			p.recoverLegacyBinding()
			_, bindings, err := store.Read()
			if err != nil || len(bindings) != 1 || bindings[0].Scope != scope || bindings[0].Pending == nil || bindings[0].Pending.ID != pending.Pending.ID {
				t.Fatalf("project-bound request was changed: %+v, %v", bindings, err)
			}
		})
	}
}

func TestArchivedBotAndGroupKeepReadOnlyHistoryAndOriginalSpeaker(t *testing.T) {
	node := protocol.NodeID{1}
	old := view.Session{ID: protocol.SessionID{2}, Archived: true, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: botAssociationKind, ID: service.BotLead(testBotID),
	}}
	current := managerTestSession(3)
	group := view.Session{ID: protocol.SessionID{4}, Archived: true, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: view.NamedGroupChatAssociationKind,
		ID: "group:009dc909904e4f93959d514e03e56228", Members: &view.GroupChatMembers{},
	}}
	role := protocol.RoleProfile{ID: protocol.RoleID{5}, Name: "Renamed in Settings"}
	project := protocol.ProjectID{6}
	lead := view.Session{ID: protocol.SessionID{7}, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: view.ProjectLeadAssociationKind, ID: "project:" + project.String(),
	}}
	roleLead := lead
	roleLead.ID = protocol.SessionID{8}
	roleLead.Roles.Profiles = []protocol.RoleProfile{{ID: role.ID, Name: "Captured role name"}}
	projectChat := view.Session{ID: protocol.SessionID{9}, Project: &project, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: assistantAssociation, ID: sailry,
	}}
	snap := testprotocol.Snapshot{Roles: []protocol.RoleProfile{role}, Sessions: []view.Session{old, current, group, lead, roleLead, projectChat}}
	var spec view.ConversationSpec
	var selected protocol.SessionID
	p := workbench{
		active: true, visible: func() bool { return true }, loaded: true, selected: sailry,
		store:         service.NewStore(t.TempDir()),
		conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{Node: node, Connected: func() bool { return true },
			Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		},
	}
	p.services.MountConversation = func(s view.ConversationSpec) view.Conversation {
		spec = s
		return view.Conversation{Render: func(*ui.Context) {}, Close: func() {},
			SelectedSession: func() protocol.SessionID { return selected },
			FocusSession: func(id protocol.SessionID) bool {
				selected = id
				return true
			},
			ResumeConversation: func() { selected = current.ID },
		}
	}
	p.data = readCatalog(p.services, nil)
	p.data.addBots([]service.Bot{{ID: service.DefaultBotID, Name: "Original Sailry", Avatar: "bot-cat-blue"}})
	p.setHistoryBots(map[string]service.HistoricalBotIdentity{testBotID: {
		Name: "Original manager", Avatar: "bot-cat-coral", Role: role.ID, ProjectSessions: []protocol.SessionID{lead.ID},
	}})
	for _, tc := range []struct {
		session    view.Session
		name, icon string
	}{
		{old, "Original manager", "bot-cat-coral"},
		{group, "Original Sailry", "bot-cat-blue"},
		{lead, "Original manager", "bot-cat-coral"},
		{roleLead, "Captured role name", ""},
		{projectChat, "Original Sailry", "bot-cat-blue"},
	} {
		legacy := tc.session
		p.openSession(node, legacy.ID)
		p.projectScreen()
		if selected != legacy.ID || !p.projection.ReadOnly || !spec.ReadOnlyHistory(legacy) || spec.Match(legacy) || spec.CanSend() {
			t.Fatalf("archived identity acquired a writable conversation: %+v", legacy.Association)
		}
		if got := spec.DefaultSpeaker().Name; got != tc.name {
			t.Fatalf("historical default speaker = %q, want %q", got, tc.name)
		}
		if row, ok := p.speakerRow(legacy); !ok || row.Icon != tc.icon {
			t.Fatalf("historical avatar = %q, want %q", row.Icon, tc.icon)
		}
	}
	foreign := old
	foreign.Association = &view.ConversationAssociation{Namespace: "another-product", Kind: botAssociationKind, ID: old.Association.ID}
	if spec.Match(foreign) || spec.ReadOnlyHistory(foreign) {
		t.Fatal("Work claimed another product's transcript")
	}
	p.selectRecipient(sailry)
	p.projectScreen()
	if len(p.conversations) != 1 || p.projection.Session != current.ID || p.projection.ReadOnly || !spec.CanSend() {
		t.Fatal("reopening Sailry did not resume the writable conversation")
	}
	if got := spec.DefaultSpeaker().Name; got != "Sailry" {
		t.Fatalf("live manager name = %q", got)
	}
}

func TestContactHistoryUsesTheOriginalSessionAfterDeletion(t *testing.T) {
	node := protocol.NodeID{1}
	role := protocol.RoleProfile{ID: protocol.RoleID{2}, Name: "Review", Model: &protocol.RoleModel{Model: "claude-sonnet"}}
	key := "role:" + role.ID.String()
	session := view.Session{ID: protocol.SessionID{3}, Association: &view.ConversationAssociation{
		Namespace: assistantNamespace, Kind: service.BotDeskAssociation, ID: role.ID.String(),
	}}
	session.Roles.Profiles = []protocol.RoleProfile{role}
	snap := testprotocol.Snapshot{Roles: []protocol.RoleProfile{role}, Sessions: []view.Session{session}}
	var selected protocol.SessionID
	var spec view.ConversationSpec
	p := workbench{active: true, loaded: true, visible: func() bool { return true }, selected: key,
		conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{Node: node, Connected: func() bool { return true },
			Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
			MountConversation: func(s view.ConversationSpec) view.Conversation {
				spec = s
				return view.Conversation{Render: func(*ui.Context) {}, Close: func() {},
					FocusSession:    func(id protocol.SessionID) bool { selected = id; return true },
					SelectedSession: func() protocol.SessionID { return selected },
				}
			},
		},
	}
	p.data = readCatalog(p.services, nil)
	p.selectRecipient(key)
	p.projectScreen()
	if selected != session.ID || !spec.Match(session) || !spec.CanSend() {
		t.Fatal("returning to the contact did not resume its own conversation")
	}
	snap.Roles = nil
	p.data = readCatalog(p.services, nil)
	p.openSession(node, session.ID)
	p.projectScreen()
	if selected != session.ID || !p.projection.ReadOnly || !spec.ReadOnlyHistory(session) || spec.CanSend() || spec.Match(session) {
		t.Fatal("a link to a deleted contact did not open the original read-only conversation")
	}
	if got := spec.DefaultSpeaker(); got.Name != role.Name {
		t.Fatalf("the deleted contact's historical name = %q", got.Name)
	}
}

func TestContactDraftOpensWhenBoardReadFails(t *testing.T) {
	node := protocol.NodeID{1}
	role := protocol.RoleID{2}
	team := protocol.TeamID{3}
	snap := testprotocol.Snapshot{
		Roles: []protocol.RoleProfile{{ID: role, Name: "Helper", Model: &protocol.RoleModel{Model: "claude-sonnet"}}},
		Teams: []protocol.TeamProfile{{ID: team, Name: "Squad", Members: []protocol.RoleID{role}, Lead: &role}},
	}
	readErr := errors.New("board read failed")
	var spec view.ConversationSpec
	p := workbench{
		ctx: t.Context(), active: true, visible: func() bool { return true },
		conversations: make(map[service.Scope]view.Conversation),
		services: view.Services{
			Node:      node,
			Connected: func() bool { return true },
			Snapshot:  func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
			Prepare:   func(c protocol.Command) protocol.Request { return protocol.NewRequest(node, c) },
			Execute:   func(context.Context, protocol.Request) (protocol.Output, error) { return protocol.Output{}, readErr },
			Async:     func(f func()) bool { f(); return true },
			Post:      func(f func(*ui.Context)) bool { f(nil); return true },
			MountConversation: func(s view.ConversationSpec) view.Conversation {
				spec = s
				return view.Conversation{Render: func(*ui.Context) {}, Close: func() {}, SelectedSession: func() protocol.SessionID { return protocol.SessionID{} }}
			},
		},
	}
	p.data = readCatalog(p.services, nil)
	p.reload()
	for _, target := range []string{sailry, "role:" + role.String(), "team:" + team.String()} {
		p.selectRecipient(target)
		p.projectScreen()
		if p.projection.Selected != target || p.projection.Error != "" || p.projection.Conversation.Render == nil || !spec.CanSend() || p.projection.ReadOnly {
			t.Fatalf("board read blocked %s draft: %+v", target, p.projection)
		}
	}
	p.showRecords("")
	p.projectScreen()
	if p.projection.Error != readErr.Error() || p.projection.CanWrite {
		t.Fatalf("board lost its read failure: %+v", p.projection)
	}
}
