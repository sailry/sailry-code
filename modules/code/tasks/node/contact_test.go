package tasksnode

import (
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestGroupObserverReadsExistingTasksWithoutDispatchTools(t *testing.T) {
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Key: "writer", Name: "Writer"}
	// A lead change after enqueue must never promote an observer to the acting speaker.
	team := protocol.TeamProfile{ID: protocol.NewTeamID(), Members: []protocol.RoleID{role.ID}, Lead: &role.ID}
	host := &stage2ToolHost{}
	host.teams = []protocol.TeamProfile{team}
	host.roles = []protocol.RoleProfile{role}
	host.svc = &BoardService{host: host, store: assistant.NewStore(t.TempDir())}
	inv := &native.AgentInvocation{}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: team.ID.String()}
	inv.Turn.Roles.Team = &protocol.TeamReference{ID: team.ID}
	inv.Turn.Roles.SelectedRole = role.ID
	inv.Turn.Roles.ReplySpeaker = role.Name
	inv.Turn.Roles.GroupObserver = true
	tools, err := (module{}).ToolsForTurn(t.Context(), host, inv)
	if err != nil || len(tools) != 1 || tools[0].Definition.Name != "list_project_tasks" {
		t.Fatalf("observer tools: %v, %v", tools, err)
	}
	if !strings.Contains(tools[0].TurnInstruction.Text, groupObserverInstructions) {
		t.Fatalf("observer instructions: %s", tools[0].TurnInstruction.Text)
	}
	identity, err := liveContact(t.Context(), host, inv)
	if err != nil || identity.ownsTask(assistant.Item{SourceGroup: "team:" + team.ID.String(), Owner: "role:" + role.ID.String()}) {
		t.Fatalf("observer could act on its group assignment: %+v, %v", identity, err)
	}
	board := taskBoard{svc: host.svc, contact: identity}
	project := protocol.ProjectID{1}
	if _, err := board.CreateTodo(t.Context(), native.ProjectTaskBoardScope{Project: project}, protocol.CreateProjectTodoInput{Project: project, Title: "Proposal", Message: "Create a task"}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("observer created a task card directly: %v", err)
	}
}

func TestGroupAssignmentPolicy(t *testing.T) {
	lead := protocol.RoleReference{ID: protocol.RoleID{1}, Revision: 2}
	member := protocol.RoleReference{ID: protocol.RoleID{2}, Revision: 5}
	outsider := protocol.RoleReference{ID: protocol.RoleID{3}, Revision: 1}
	team := protocol.TeamSelection{ID: protocol.TeamID{9}}
	base := native.GroupTaskAssignment{
		Team:    team,
		Lead:    lead.ID,
		Members: []protocol.RoleReference{lead, member},
	}

	// Coordinator can assign to any live member and refreshes stale revision.
	a := base
	a.Speaker = &lead
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &protocol.RoleReference{ID: member.ID, Revision: 1}}
	got, err := groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.ID != member.ID || got.Role.Revision != member.Revision {
		t.Fatalf("coordinator assign member: %+v, %v", got, err)
	}

	// Empty request from coordinator defaults to current group (team execution);
	// from an @mentioned member defaults to that member.
	a.Requested = protocol.ProjectTaskOwnerSelection{}
	got, err = groupAssignment(a)
	if err != nil || got.Team == nil || got.Team.ID != team.ID {
		t.Fatalf("default lead execution: %+v, %v", got, err)
	}
	// Coordinator can also explicitly request current group team execution.
	a.Requested = protocol.ProjectTaskOwnerSelection{Team: &team}
	got, err = groupAssignment(a)
	if err != nil || got.Team == nil || got.Team.ID != team.ID {
		t.Fatalf("explicit team execution: %+v, %v", got, err)
	}
	a.Speaker = &member
	a.Requested = protocol.ProjectTaskOwnerSelection{}
	got, err = groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.ID != member.ID {
		t.Fatalf("default member owner: %+v, %v", got, err)
	}

	// Non-coordinator member can only assign to self (and not to team).
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &lead}
	if _, err := groupAssignment(a); err == nil {
		t.Fatal("member should not assign to coordinator")
	}
	a.Requested = protocol.ProjectTaskOwnerSelection{Team: &team}
	if _, err := groupAssignment(a); err == nil {
		t.Fatal("non-lead member should not assign team execution")
	}

	// Rejects human, foreign teams, and non-members.
	otherTeam := protocol.TeamSelection{ID: protocol.TeamID{10}}
	a.Speaker = &lead
	for _, bad := range []protocol.ProjectTaskOwnerSelection{
		{Human: true},
		{Team: &otherTeam},
		{Role: &outsider},
	} {
		a.Requested = bad
		if _, err := groupAssignment(a); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}

	// Approval phase (Speaker == nil) still validates current membership.
	a.Speaker = nil
	a.Requested = protocol.ProjectTaskOwnerSelection{Role: &member}
	got, err = groupAssignment(a)
	if err != nil || got.Role == nil || got.Role.Revision != member.Revision {
		t.Fatalf("approval check failed: %+v, %v", got, err)
	}
}

func TestAnswerableTaskGroupScopeAndCancelled(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store}
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	teamID := protocol.TeamID{9}
	groupKey := "team:" + teamID.String()
	member := protocol.RoleReference{ID: protocol.RoleID{4}, Revision: 1}
	memberKey := "role:" + member.ID.String()

	groupSource := protocol.SessionID{10}
	groupExec := protocol.SessionID{11}
	_, groupItem, _, err := store.ImportNodeWorkDetailed(node, protocol.ProjectTaskWork{
		ID:          protocol.RequestID{20},
		Revision:    1,
		Project:     project,
		Title:       "Group member task",
		State:       protocol.ProjectTaskWorkNeedsInput,
		Detail:      "Which cache TTL?",
		Source:      &groupSource,
		Session:     &groupExec,
		Role:        &member,
		SourceGroup: &teamID,
		UpdatedAt:   1000,
	})
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed(group) failed: %v", err)
	}

	dmSource := protocol.SessionID{12}
	dmExec := protocol.SessionID{13}
	if _, _, _, err := store.ImportNodeWorkDetailed(node, protocol.ProjectTaskWork{
		ID:        protocol.RequestID{21},
		Revision:  1,
		Project:   project,
		Title:     "Private DM task",
		State:     protocol.ProjectTaskWorkNeedsInput,
		Detail:    "Confirm schema?",
		Source:    &dmSource,
		Session:   &dmExec,
		Role:      &member,
		UpdatedAt: 1000,
	}); err != nil {
		t.Fatalf("ImportNodeWorkDetailed(dm) failed: %v", err)
	}

	// Group coordinator can answer a member task originated in the group.
	leadContact := contactIdentity{key: groupKey, speaker: "role:" + protocol.RoleID{1}.String(), isGroupLead: true}
	otherMemberContact := contactIdentity{key: groupKey, speaker: "role:" + protocol.RoleID{5}.String(), isGroupLead: false}
	ownMemberContact := contactIdentity{key: groupKey, speaker: memberKey, isGroupLead: false}
	dmContact := contactIdentity{key: memberKey, speaker: memberKey}

	if got, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, leadContact); err != nil || got.ID != groupItem.ID {
		t.Fatalf("group lead answerableTask = (%+v, %v), want item %d", got, err, groupItem.ID)
	}
	// Non-lead member can answer its own task in the group, but NOT another member's task.
	if got, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, ownMemberContact); err != nil || got.ID != groupItem.ID {
		t.Fatalf("member own group answerableTask = (%+v, %v), want item %d", got, err, groupItem.ID)
	}
	if _, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, otherMemberContact); err == nil {
		t.Fatal("non-lead member should not answer another member's group task")
	}
	// A private conversation cannot take over the same Bot's group assignment.
	if _, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, dmContact); err == nil {
		t.Fatal("private Bot answered a group question")
	}
	if _, err := answerableTask(svc, node, dmExec, protocol.ProjectID{}, dmContact); err != nil {
		t.Fatalf("private Bot answering its own task: %v", err)
	}
	// Group lead cannot answer a member's private DM task.
	if _, err := answerableTask(svc, node, dmExec, protocol.ProjectID{}, leadContact); err == nil {
		t.Fatal("group should not answer a member's private DM task")
	}

	// Cancelled tasks are never answerable.
	if _, err := store.Move(groupItem.ID, groupItem.Revision, assistant.Cancelled); err != nil {
		t.Fatalf("Move(Cancelled) failed: %v", err)
	}
	if _, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, leadContact); err == nil {
		t.Fatal("cancelled task should not be answerable by group")
	}
	if _, err := answerableTask(svc, node, groupExec, protocol.ProjectID{}, contactIdentity{}); err == nil {
		t.Fatal("cancelled task should not be answerable by Sailry")
	}
}

func TestContactTasksAcrossConversationsStayInTheirDesk(t *testing.T) {
	project, other := protocol.ProjectID{4}, protocol.ProjectID{5}
	host, svc, store := newWorkHost(t, map[protocol.ProjectID]string{project: "Allowed"})
	node := host.LocalNodeID()
	member := "role:" + protocol.RoleID{1}.String()
	peer := "role:" + protocol.RoleID{2}.String()
	group := "team:" + protocol.TeamID{3}.String()
	otherGroup := "team:" + protocol.TeamID{4}.String()
	add := func(title, owner, source string, project protocol.ProjectID) assistant.Item {
		t.Helper()
		item, err := store.Create(assistant.Draft{Title: title, Project: project, Node: node, Owner: owner, SourceGroup: source})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	dm := add("private work", member, "", project)
	grouped := add("first squad", member, group, project)
	sibling := add("peer assignment", peer, group, project)
	add("second squad", member, otherGroup, project)
	add("restricted project", member, "", other)
	add("restricted group", member, group, other)
	scope := native.ProjectTaskBoardScope{Node: node, Project: project}
	private := taskBoard{svc: svc, contact: contactIdentity{key: member, speaker: member}}
	page, err := private.readCards(t.Context(), scope, protocol.ReadProjectTaskInput{})
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].Item != dm.ID || page.NextBefore != nil {
		t.Fatalf("private list: %+v %v", page, err)
	}
	if _, err := private.ReadProject(t.Context(), scope, protocol.ReadProjectTaskInput{Item: &grouped.ID}); err == nil {
		t.Fatal("read group card by ID")
	}
	if _, err := private.CheckCardStart(t.Context(), scope, grouped.ID, grouped.Revision, nil); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("start group card: %v", err)
	}
	if _, err := private.AssignOwner(t.Context(), scope, protocol.AssignProjectTaskOwnerInput{Item: grouped.ID, Revision: grouped.Revision}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("assign group card: %v", err)
	}
	team := taskBoard{svc: svc, contact: contactIdentity{key: group, speaker: member}}
	if err := team.checkContactCard(scope, grouped.ID); err != nil {
		t.Fatal(err)
	}
	if err := team.checkContactCard(scope, sibling.ID); err == nil {
		t.Fatal("member took over a teammate's assignment")
	}
	team.contact.isGroupLead = true
	if err := team.checkContactCard(scope, sibling.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		contact bot.ContactInfo
		want    []string
	}{
		{bot.ContactInfo{Key: member, Speaker: member}, []string{"private work"}},
		{bot.ContactInfo{Key: group, Speaker: member}, []string{"first squad"}},
		{bot.ContactInfo{Key: group, Speaker: peer, IsGroupLead: true}, []string{"first squad", "peer assignment"}},
		{bot.ContactInfo{Key: group, GroupObserver: true}, nil},
	} {
		for _, sid := range []protocol.SessionID{{11}, {12}} {
			inv := &native.AgentInvocation{Session: protocol.Session{ID: sid}}
			parts, err := taskPromptContributor(t.Context(), host, inv, tc.contact)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(parts, "\n")
			if strings.Count(got, "sailry-task://") != len(tc.want) {
				t.Fatalf("%s summary: %s", tc.contact.Key, got)
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q in %s", want, got)
				}
			}
		}
	}
}

func TestBuiltInGroupContactAndTaskScope(t *testing.T) {
	ctx := t.Context()
	host := &stage2ToolHost{}
	role := protocol.RoleProfile{ID: protocol.NewRoleID(), Name: "Writer", Revision: 1}
	host.roles = []protocol.RoleProfile{role}
	inv := &native.AgentInvocation{}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: assistant.SquadDeskAssociation, ID: "default"}
	inv.Turn.Roles.Execution = protocol.ConversationExecutionTeam
	inv.Turn.Roles.SelectedRole = role.ID
	contact, err := liveContact(ctx, host, inv)
	if err != nil || contact.key != assistant.LeadDefaultGroup || !contact.isGroupLead {
		t.Fatalf("default group: %+v, %v", contact, err)
	}
	scope := native.ProjectTaskBoardScope{ProfileDir: t.TempDir(), Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}}
	board := taskBoard{contact: contact}
	src, exec := protocol.SessionID{3}, protocol.SessionID{4}
	work := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: scope.Project, Revision: 1, Title: "Review", State: protocol.ProjectTaskWorkQueued, Source: &src, Session: &exec}
	id, _, err := board.RecordStartedWorkItem(ctx, scope, work)
	if err != nil {
		t.Fatal(err)
	}
	store := board.storeFor(scope)
	work.Revision++
	work.State = protocol.ProjectTaskWorkInProgress
	_, item, _, err := store.ImportNodeWorkDetailed(scope.Node, work)
	if err != nil || item.ID != id || !contact.ownsTask(item) || item.BelongsToBot(contact.speaker) {
		t.Fatalf("group assignment: %+v, %v", item, err)
	}
	inv.Turn.Roles.GroupObserver = true
	observer, err := liveContact(ctx, host, inv)
	if err != nil || observer.ownsTask(item) {
		t.Fatalf("observer access: %+v, %v", observer, err)
	}
	host.roles = nil
	if _, err := liveContact(ctx, host, inv); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("removed speaker: %v", err)
	}
}
