package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func assignmentParent(id byte, target string, project *protocol.ProjectID) view.Session {
	s := view.Session{ID: protocol.SessionID{id}, Project: project}
	if target != "" {
		s.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: target}
	}
	return s
}

func assignmentChild(t *testing.T, id byte, parent view.Session, title string, order uint64) view.Session {
	t.Helper()
	s := view.Session{ID: protocol.SessionID{id}, Project: parent.Project, CreationOrder: order}
	s.Activity.Title = title
	// Delegation is a protocol type carried by the public view.Session facade.
	origin := fmt.Sprintf(`{"session":%q,"turn":"8306ec3b-43ec-47cc-8890-d6e001943370","entry":"delegate","index":0,"role":null}`, parent.ID.String())
	if err := json.Unmarshal([]byte(origin), &s.Delegation); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAssignedWorkUsesAdmittedChildrenAcrossConversationHistory(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	const team = "team:ced03a9e-efee-4ac2-acfa-0fbca9217046"
	const role = "role:50f83600-9bbe-4f98-95e8-3b9c26aecea2"
	older := assignmentParent(1, team, &project)
	older.Archived = true
	newer := assignmentParent(2, team, &project)
	newer.CreationOrder = 7
	legacy := assignmentParent(3, "", nil)
	defaultParent := assignmentParent(4, sailry, nil)
	first := assignmentChild(t, 9, older, "Inspect replica", 3)
	first.Archived = true
	// A later run's start is not the original dispatch timestamp.
	first.Activity.Run = &testprotocol.ConversationRun{StartedMs: new(int64(3000)), Sequence: 42}
	second := assignmentChild(t, 7, newer, "Review query", 8)
	third := assignmentChild(t, 8, legacy, "Check indexes", 8)
	fourth := assignmentChild(t, 6, defaultParent, "Summarize findings", 10)
	var draft view.ConversationDraft
	draft.Role[0] = 5
	(*first.Delegation).Role = &draft.Role
	bindings := []service.Binding{
		{Scope: service.Scope{Node: node, Project: project, Target: sailry}, Session: newer.ID, Ready: true},
		{Scope: service.Scope{Node: node, Target: role}, Session: legacy.ID, Ready: true},
	}
	sessions := []view.Session{fourth, third, newer, first, older, second, legacy, defaultParent}
	want := []service.Assignment{
		{Node: node, Project: project, Session: older.ID, Child: first.ID, Title: first.Activity.Title, Target: "role:" + draft.Role.String()},
		{Node: node, Project: project, Session: newer.ID, Child: second.ID, Title: second.Activity.Title, Target: team},
		{Node: node, Session: legacy.ID, Child: third.ID, Title: third.Activity.Title, Target: role},
		{Node: node, Session: defaultParent.ID, Child: fourth.ID, Title: fourth.Activity.Title, Target: sailry},
	}
	for range 2 {
		if got := assignedWork(node, sessions, bindings); !slices.Equal(got, want) {
			t.Fatalf("assigned work = %+v, want %+v", got, want)
		}
		slices.Reverse(sessions)
	}
}

func TestAssignedWorkExcludesGlobalGroupDiscussion(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	var draft view.ConversationDraft
	draft.Role[0], draft.Team[0] = 3, 4
	role, team := "role:"+draft.Role.String(), "team:"+draft.Team.String()
	group := assignmentParent(5, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	addressed := assignmentChild(t, 6, group, "Review project at /work/project", 1)
	(*addressed.Delegation).Role = &draft.Role
	mismatched := assignmentChild(t, 7, group, "Review project", 2)
	mismatched.Project = &project
	roleChat, teamChat := assignmentParent(8, role, nil), assignmentParent(9, team, nil)
	roleTask := assignmentChild(t, 10, roleChat, "Review query", 3)
	teamTask := assignmentChild(t, 11, teamChat, "Check indexes", 4)
	got := assignedWork(node, []view.Session{group, addressed, mismatched, roleChat, roleTask, teamChat, teamTask}, nil)
	want := []service.Assignment{
		{Node: node, Session: roleChat.ID, Child: roleTask.ID, Title: roleTask.Activity.Title, Target: role},
		{Node: node, Session: teamChat.ID, Child: teamTask.ID, Title: teamTask.Activity.Title, Target: team},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("assigned work = %+v, want only explicit role and team assignments %+v", got, want)
	}
}

func TestAssignedWorkRequiresQualifyingOrigin(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	otherProject := protocol.ProjectID{3}
	for _, tc := range []struct {
		name   string
		change func(*view.Session, *view.Session, *service.Binding)
	}{
		{"unbound ordinary conversation", func(p, c *view.Session, b *service.Binding) { p.Association = nil; b.Ready = false }},
		{"foreign association with ready binding", func(p, c *view.Session, b *service.Binding) { p.Association.Namespace = "another-product" }},
		{"different association kind", func(p, c *view.Session, b *service.Binding) { p.Association.Kind = "board" }},
		{"malformed team ID", func(p, c *view.Session, b *service.Binding) { p.Association.ID = "team:bad" }},
		{"nil role ID", func(p, c *view.Session, b *service.Binding) {
			p.Association.ID = "role:00000000-0000-0000-0000-000000000000"
		}},
		{"wrong legacy node", func(p, c *view.Session, b *service.Binding) { p.Association = nil; b.Node = protocol.NodeID{8} }},
		{"wrong legacy project", func(p, c *view.Session, b *service.Binding) { p.Association = nil; b.Project = otherProject }},
		{"wrong legacy target", func(p, c *view.Session, b *service.Binding) { p.Association = nil; b.Target = "unknown" }},
		{"removed parent", func(p, c *view.Session, b *service.Binding) { p.ID = protocol.SessionID{99} }},
		{"different child project", func(p, c *view.Session, b *service.Binding) { c.Project = &otherProject }},
		{"child missing project", func(p, c *view.Session, b *service.Binding) { c.Project = nil }},
		{"no child title yet", func(p, c *view.Session, b *service.Binding) { c.Activity.Title = " \t " }},
		{"no admitted child", func(p, c *view.Session, b *service.Binding) {
			c.Delegation = nil
			p.Activity.Title = "delegation failed"
		}},
		{"origin cleared", func(p, c *view.Session, b *service.Binding) { *c.Delegation = nil }},
		{"nested delegation", func(p, c *view.Session, b *service.Binding) { p.Delegation = c.Delegation }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := assignmentParent(1, sailry, &project)
			child := assignmentChild(t, 2, parent, "Check indexes", 2)
			binding := service.Binding{Scope: service.Scope{Node: node, Project: project, Target: sailry}, Session: parent.ID, Ready: true}
			tc.change(&parent, &child, &binding)
			if got := assignedWork(node, []view.Session{child, parent}, []service.Binding{binding}); len(got) != 0 {
				t.Fatalf("unexpected assigned work %+v", got)
			}
		})
	}
}
