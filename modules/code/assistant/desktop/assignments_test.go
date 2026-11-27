package desktop

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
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

func TestInternalRunsRemainDiscussionHistoryAcrossConversations(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	const team = "team:ced03a9e-efee-4ac2-acfa-0fbca9217046"
	const role = "role:50f83600-9bbe-4f98-95e8-3b9c26aecea2"
	older := assignmentParent(1, team, &project)
	older.Archived = true
	newer := assignmentParent(2, team, &project)
	legacy := assignmentParent(3, "", nil)
	bot := assignmentParent(4, sailry, nil)
	first := assignmentChild(t, 9, older, "Inspect replica", 3)
	first.Archived = true
	second := assignmentChild(t, 7, newer, "Review query", 8)
	third := assignmentChild(t, 8, legacy, "Check indexes", 8)
	fourth := assignmentChild(t, 6, bot, "Summarize findings", 10)
	var draft view.ConversationDraft
	draft.Role[0] = 5
	(*first.Delegation).Role = &draft.Role
	bindings := []service.Binding{
		{Scope: service.Scope{Node: node, Project: project, Target: sailry}, Session: newer.ID, Ready: true},
		{Scope: service.Scope{Node: node, Target: role}, Session: legacy.ID, Ready: true},
	}
	sessions := []view.Session{fourth, third, newer, first, older, second, legacy, bot}
	want := []struct {
		child    view.Session
		owner    service.Scope
		assignee string
	}{
		{first, service.Scope{Node: node, Project: project, Target: team}, "role:" + draft.Role.String()},
		{second, service.Scope{Node: node, Project: project, Target: team}, team},
		{third, service.Scope{Node: node, Target: role}, role},
		{fourth, service.Scope{Node: node, Target: sailry}, sailry},
	}
	for range 2 {
		origins := discussionOrigins(node, sessions, bindings)
		for _, tc := range want {
			owner, assignee, ok := discussionChild(tc.child, origins)
			if !ok || owner != tc.owner || assignee != tc.assignee {
				t.Fatalf("discussion history lost the exact parent or internal role: %+v, %q", owner, assignee)
			}
		}
		if got := assignedWork(node, sessions, origins); len(got) != 0 {
			t.Fatalf("internal runs were imported as board work: %+v", got)
		}
		slices.Reverse(sessions)
	}
}

func TestAssignedWorkDoesNotInferDispatchFromMentionOrProjectConversation(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	group := assignmentParent(5, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	addressed := assignmentChild(t, 6, group, "Review project at /work/project", 1)
	mismatched := assignmentChild(t, 7, group, "Review project", 2)
	mismatched.Project = &project
	ordinaryProject := assignmentParent(12, sailry, &project)
	ordinaryProject.Activity.Title = addressed.Activity.Title
	sessions := []view.Session{group, addressed, mismatched, ordinaryProject}
	if got := assignedWork(node, sessions, discussionOrigins(node, sessions, nil)); len(got) != 0 {
		t.Fatalf("conversation, title or project membership was mistaken for dispatch: %+v", got)
	}
}

func TestSnapshotDoesNotImportSpawnedAgentsOrRewriteLegacyCards(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	parent := assignmentParent(3, sailry, &project)
	legacy := assignmentChild(t, 4, parent, "Existing child", 4)
	spawned := assignmentChild(t, 5, parent, "New child", 5)
	snap := &testprotocol.Snapshot{Sessions: []view.Session{parent, legacy, spawned}}
	store := service.NewStore(t.TempDir())
	if err := store.ImportAssignments([]service.Assignment{{Node: node, Project: project, Session: parent.ID, Child: legacy.ID, Title: "Kept board card", Target: sailry}}); err != nil {
		t.Fatal(err)
	}
	before, err := store.List()
	if err != nil || len(before) != 1 {
		t.Fatalf("legacy fixture: %+v, %v", before, err)
	}
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return snap, true },
		Async:    func(f func()) bool { f(); return true },
		Post:     func(f func(*ui.Context)) bool { f(nil); return true },
	}
	p := workbench{services: services, store: store, loaded: true, active: true, items: before, data: readCatalog(services, nil)}
	p.importAssignments()
	after, err := store.List()
	if err != nil || !slices.Equal(after, before) {
		t.Fatalf("reading sessions changed the board: %+v (was %+v), %v", after, before, err)
	}
	if source := p.cardSource(after[0]); source == nil || source.ID != legacy.ID {
		t.Fatalf("legacy card no longer opens its own execution: %+v", source)
	}
}

func TestConflictingLegacyBindingsDoNotEstablishDiscussionOwnership(t *testing.T) {
	node := protocol.NodeID{1}
	parent := assignmentParent(1, "", nil)
	child := assignmentChild(t, 2, parent, "Review status", 2)
	sessions := []view.Session{parent, child}
	bindings := []service.Binding{
		{Scope: service.Scope{Node: node, Target: sailry}, Session: parent.ID, Ready: true},
		{Scope: service.Scope{Node: node, Target: "team:ced03a9e-efee-4ac2-acfa-0fbca9217046"}, Session: parent.ID, Ready: true},
	}
	for range 2 {
		if owner, _, ok := discussionChild(child, discussionOrigins(node, sessions, bindings)); ok {
			t.Fatalf("ambiguous parent was assigned to a recipient: %+v", owner)
		}
		slices.Reverse(bindings)
	}
}

func TestDiscussionChildRequiresQualifyingOrigin(t *testing.T) {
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
		{"no admitted child", func(p, c *view.Session, b *service.Binding) { c.Delegation = nil }},
		{"origin cleared", func(p, c *view.Session, b *service.Binding) { *c.Delegation = nil }},
		{"nested delegation", func(p, c *view.Session, b *service.Binding) { p.Delegation = c.Delegation }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := assignmentParent(1, sailry, &project)
			child := assignmentChild(t, 2, parent, "Check indexes", 2)
			binding := service.Binding{Scope: service.Scope{Node: node, Project: project, Target: sailry}, Session: parent.ID, Ready: true}
			tc.change(&parent, &child, &binding)
			sessions := []view.Session{child, parent}
			if owner, _, ok := discussionChild(child, discussionOrigins(node, sessions, []service.Binding{binding})); ok {
				t.Fatalf("unexpected discussion owner %+v", owner)
			}
		})
	}
}
