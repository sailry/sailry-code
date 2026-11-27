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

func independentWork(t *testing.T, id byte, project protocol.ProjectID, source view.Session, status testprotocol.ConversationStatus) view.Session {
	t.Helper()
	s := activityRun(assignmentParent(id, "", &project), status)
	s.Activity.Title = "Review migrations"
	s.Activity.Run.Turn = testprotocol.TurnID{id}
	sourceTurn := testprotocol.TurnID{source.ID[0], 1}
	origin := fmt.Sprintf(`{"source":%q,"source_turn":%q,"turn":%q}`, source.ID.String(), sourceTurn.String(), s.Activity.Run.Turn.String())
	if err := json.Unmarshal([]byte(origin), &s.ProjectTask); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAssignedWorkUsesNodeProjectTaskAndExactSource(t *testing.T) {
	node, otherNode, project := protocol.NodeID{1}, protocol.NodeID{2}, protocol.ProjectID{3}
	const team = "team:ced03a9e-efee-4ac2-acfa-0fbca9217046"
	const role = "role:50f83600-9bbe-4f98-95e8-3b9c26aecea2"
	for i, target := range []string{sailry, team, role} {
		source := assignmentParent(byte(i+4), target, nil)
		work := independentWork(t, byte(i+7), project, source, "completed")
		work.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: "role:1d8f0703-a18d-45cf-b592-175b221dd953"}
		sessions := []view.Session{source, work}
		origins := discussionOrigins(node, sessions, nil)
		assignments := assignedWork(node, sessions, origins)
		want := service.Assignment{Node: node, Project: project, Session: source.ID, Child: work.ID, Target: target, Title: work.Activity.Title}
		if len(assignments) != 1 || assignments[work.ID] != want {
			t.Fatalf("%s: project work did not use its source and destination: %+v", target, assignments)
		}
		if got := assignedWork(otherNode, sessions, origins); len(got) != 0 {
			t.Fatalf("foreign Node claimed the work: %+v", got)
		}
	}

	delegation := assignmentChild(t, 12, assignmentParent(10, sailry, nil), "Internal work", 12).Delegation
	for _, tc := range []struct {
		name string
		edit func(*view.Session, *view.Session)
	}{
		{"no provenance", func(_, w *view.Session) { w.ProjectTask = nil }},
		{"no project", func(_, w *view.Session) { w.Project = nil }},
		{"not independent", func(_, w *view.Session) { w.Delegation = delegation }},
		{"missing source", func(p, _ *view.Session) { p.ID = protocol.SessionID{99} }},
		{"unowned source", func(p, _ *view.Session) { p.Association = nil }},
		{"itself as source", func(_, w *view.Session) { w.ProjectTask.Source = w.ID }},
		{"no source turn", func(_, w *view.Session) { w.ProjectTask.SourceTurn = testprotocol.TurnID{} }},
		{"no task turn", func(_, w *view.Session) { w.ProjectTask.Turn = testprotocol.TurnID{} }},
		{"same source and task turn", func(_, w *view.Session) { w.ProjectTask.SourceTurn = w.ProjectTask.Turn }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := assignmentParent(10, sailry, nil)
			work := independentWork(t, 11, project, source, "completed")
			work.Association = source.Association
			tc.edit(&source, &work)
			sessions := []view.Session{source, work}
			bindings := []service.Binding{{Scope: service.Scope{Node: node, Target: "group:009dc909904e4f93959d514e03e56228"}, Session: source.ID, Ready: true}}
			if got := assignedWork(node, sessions, discussionOrigins(node, sessions, bindings)); len(got) != 0 {
				t.Fatalf("admitted work without an exact source and task: %+v", got)
			}
		})
	}
}

func TestIndependentProjectWorkImportsAndOpensInsideSourceGroup(t *testing.T) {
	node, otherNode, project := protocol.NodeID{1}, protocol.NodeID{2}, protocol.ProjectID{3}
	group := service.Group{ID: "009dc909904e4f93959d514e03e56228", Name: "Reviewers"}
	otherGroup := service.Group{ID: "98d8d337477b42c69830a94f8761bca1", Name: group.Name}
	var member view.ConversationDraft
	member.Role[0] = 5
	source := assignmentParent(4, group.Key(), nil)
	source.Archived = true
	source.Association.Kind = view.NamedGroupChatAssociationKind
	source.Association.Members = &view.GroupChatMembers{}
	source.Association.Members.Roles = append(source.Association.Members.Roles, member.Role)
	work := independentWork(t, 6, project, source, "queued")
	work.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: assistantAssociation, ID: sailry}
	lookalike := assignmentParent(7, sailry, &project)
	lookalike.Activity.Title = work.Activity.Title
	internal := assignmentChild(t, 8, source, work.Activity.Title, 8)
	snap := testprotocol.Snapshot{
		Sessions: []view.Session{source, work, lookalike, internal},
		Projects: []protocol.Project{{ID: project, Name: "Atlas"}},
	}
	var fixed view.ConversationSpec
	mounts := 0
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot:    func(got protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, got == node },
		Async:       func(f func()) bool { f(); return true },
		Post:        func(f func(*ui.Context)) bool { f(nil); return true },
		OpenSession: func(protocol.NodeID, protocol.SessionID) { t.Fatal("project work left the assistant") },
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			if spec.Session != (protocol.SessionID{}) {
				fixed = spec
				mounts++
			}
			return view.Conversation{Render: func(*ui.Context) {}, Close: func() {}}
		},
	}
	var draft protocol.SessionID
	p := workbench{
		services: services, store: service.NewStore(t.TempDir()), selected: group.Key(), opened: &draft,
		loaded: true, active: true, visible: func() bool { return true },
		data: readCatalog(services, nil, group, otherGroup), conversations: make(map[service.Scope]view.Conversation),
	}
	p.importAssignments()
	p.importAssignments()
	items, err := p.store.List()
	if err != nil || len(items) != 1 || p.err != nil {
		t.Fatalf("wanted one admitted work item, got %+v, %v (workspace: %v)", items, err, p.err)
	}
	item := items[0]
	if item.Node != node || item.Project != project || item.Session != source.ID || item.Assignment != work.ID || item.Title != work.Activity.Title || item.Target != group.Key() || item.Status != service.Todo {
		t.Fatalf("stored card did not preserve exact provenance: %+v", item)
	}
	if linked := p.cardSource(item); linked == nil || linked.ID != work.ID {
		t.Fatalf("board card did not resolve the independent project session: %+v", linked)
	}
	if meta := p.cardMetadata(item); len(meta.People) != 1 || meta.People[0].Key != group.Key() {
		t.Fatalf("board displayed the work session association rather than its source: %+v", meta.People)
	}
	foreign := item
	foreign.Node = otherNode
	if p.cardSource(foreign) != nil || matchesCardSource(item, lookalike) || matchesCardSource(item, source) {
		t.Fatal("board resolved a foreign card or an unrelated conversation")
	}

	p.projectScreen()
	if rows := p.projection.Activities; len(rows) != 1 || rows[0].group() != activityRunning || rows[0].Kind != "queued" || rows[0].ItemID != item.ID {
		t.Fatalf("queued project work was not projected under the source group: %+v", rows)
	}
	work.Activity.Run.Status = "running"
	if err := json.Unmarshal([]byte(`"approval"`), &work.Activity.Waiting); err != nil {
		t.Fatal(err)
	}
	snap.Sessions[1] = work
	p.data = readCatalog(services, nil, group, otherGroup)
	p.projectScreen()
	if rows := p.projection.Activities; len(rows) != 1 || rows[0].group() != activityWaiting {
		t.Fatalf("project work lost its pending approval: %+v", rows)
	}
	if rows := remoteAttention(otherNode, "Remote", snap.Projects, []view.Session{work}); len(rows) != 0 {
		t.Fatalf("scoped project work leaked into unowned remote attention: %+v", rows)
	}
	work.Activity.Run.Status, work.Activity.Waiting = "completed", nil
	work.Activity.Title = "Migration review results" // The source of activity titles is the Node, not persisted card copy.
	snap.Sessions[1] = work
	p.data = readCatalog(services, nil, group, otherGroup)
	p.importAssignments()
	replayed, err := p.store.List()
	if err != nil || !slices.Equal(items, replayed) {
		t.Fatalf("replaying the Node work rewrote its card: %+v, %v", replayed, err)
	}
	for _, target := range []string{sailry, otherGroup.Key()} {
		p.selected = target
		p.projectScreen()
		if rows := p.projection.Activities; slices.ContainsFunc(rows, func(row activityEntry) bool { return row.target.session == work.ID }) {
			t.Fatalf("project work leaked to %s: %+v", target, rows)
		}
	}
	p.selected = group.Key()
	p.projectScreen()
	rows := p.projection.Activities
	if len(rows) != 1 || rows[0].group() != activityResults || rows[0].Kind != "completed" || rows[0].ContextKey != "assistant_activity_project_work" ||
		rows[0].Project != "Atlas" || rows[0].Person.Key != group.Key() || rows[0].Title != work.Activity.Title {
		t.Fatalf("project work lost its exact result, project, title or recipient: %+v", rows)
	}
	p.openActivity(rows[0].Key)
	p.projectScreen()
	if p.projection.ActivityView == nil || p.projection.Session != draft || p.selected != group.Key() {
		t.Fatalf("opening project work altered the main discussion or draft: %+v", p.projection)
	}
	ui.NewTester(func(c *ui.Context) { p.renderActivityConversation(c, *p.projection.ActivityView) }, 400, 300).Frame()
	if mounts != 1 || fixed.Session != work.ID || fixed.Draft != nil || !fixed.Match(work) || fixed.Match(source) || fixed.Match(lookalike) {
		t.Fatalf("mounted conversation is not the exact independent work session: %+v", fixed)
	}
	updatedOrigin := *work.ProjectTask
	updatedOrigin.SourceTurn = testprotocol.TurnID{99}
	wrongDispatch := work
	wrongDispatch.ProjectTask = &updatedOrigin
	if fixed.Match(wrongDispatch) {
		t.Fatal("mount accepted a different dispatch under the same session ID")
	}

	work.Activity.Run.Turn = testprotocol.TurnID{98}
	snap.Sessions[1] = work
	p.data = readCatalog(services, nil, group, otherGroup)
	p.projectScreen()
	if rows := p.projection.Activities; len(rows) != 1 || rows[0].group() != activityFollowUp || rows[0].ItemID != item.ID {
		t.Fatalf("a different turn was mistaken for an outcome of the dispatched task: %+v", rows)
	}
}
