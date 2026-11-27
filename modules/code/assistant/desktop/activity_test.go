package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func activityRun(session view.Session, status testprotocol.ConversationStatus) view.Session {
	session.Activity.Run = &testprotocol.ConversationRun{Session: session.ID, Status: status}
	return session
}

func TestActivityIsScopedToExactDiscussionAndKeepsLegacyCardHistory(t *testing.T) {
	node, project, otherProject := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
	var a, b view.ConversationDraft
	a.Team[0], b.Team[0], a.Role[0], b.Role[0] = 4, 5, 6, 7
	teamA, teamB := "team:"+a.Team.String(), "team:"+b.Team.String()
	roleA, roleB := "role:"+a.Role.String(), "role:"+b.Role.String()
	pastA := assignmentParent(1, teamA, &project)
	pastA.Archived = true
	currentA := assignmentParent(2, teamA, nil)
	currentA.Activity.Background = 1
	parentB := assignmentParent(3, teamB, &project)
	pastBot := assignmentParent(4, sailry, nil)
	group := assignmentParent(5, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	unowned := assignmentParent(6, "", &project)
	unowned.Roles.Team = &protocol.TeamReference{ID: a.Team}

	result := activityRun(assignmentChild(t, 10, pastA, "Review migration", 10), "completed")
	(*result.Delegation).Role = &a.Role
	waiting := activityRun(assignmentChild(t, 11, pastA, "Approve migration", 11), "running")
	if err := json.Unmarshal([]byte(`"approval"`), &waiting.Activity.Waiting); err != nil {
		t.Fatal(err)
	}
	queued := activityRun(assignmentChild(t, 12, parentB, result.Activity.Title, 12), "queued")
	(*queued.Delegation).Role = &b.Role
	bot := activityRun(assignmentChild(t, 13, pastBot, "Atlas investigation", 13), "failed")
	addressed := activityRun(assignmentChild(t, 14, group, "Atlas summary", 14), "completed")
	wrongProject := activityRun(assignmentChild(t, 15, pastA, "Foreign project", 15), "completed")
	wrongProject.Project = &otherProject
	lookalike := activityRun(assignmentChild(t, 16, unowned, "Unrelated runner", 16), "completed")
	(*lookalike.Delegation).Role = &a.Role
	manual := activityRun(assignmentParent(17, "", &project), "completed")

	snap := testprotocol.Snapshot{
		Sessions: []view.Session{pastA, currentA, parentB, pastBot, group, unowned, result, waiting, queued, bot, addressed, wrongProject, lookalike, manual},
		Projects: []protocol.Project{{ID: project, Name: "Atlas"}, {ID: otherProject, Name: "Atlas"}},
	}
	snap.Teams = slices.Grow(snap.Teams, 2)[:2]
	snap.Teams[0].ID, snap.Teams[1].ID = a.Team, b.Team
	snap.Teams[0].Name, snap.Teams[1].Name = "Engineering", "Engineering"
	snap.Roles = slices.Grow(snap.Roles, 2)[:2]
	snap.Roles[0].ID, snap.Roles[1].ID = a.Role, b.Role
	snap.Roles[0].Name, snap.Roles[1].Name = "Reviewer", "Reviewer"
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
	}
	p := workbench{services: services, data: readCatalog(services, nil), items: []service.Item{
		{ID: 1, Node: node, Project: project, Session: pastA.ID, Assignment: result.ID, Target: roleA, Title: "Migration review", Status: service.Done},
		{ID: 2, Node: node, Project: project, Session: pastA.ID, Assignment: waiting.ID, Target: teamA, Title: "Approval", Status: service.Todo},
		{ID: 3, Node: node, Project: project, Session: manual.ID, Target: teamA, Title: "Review notes", Status: service.InReview},
		{ID: 4, Node: node, Project: project, Session: pastA.ID, Assignment: queued.ID, Target: teamA, Title: "Wrong parent", Status: service.Todo},
		{ID: 5, Node: node, Project: project, Session: pastA.ID, Assignment: wrongProject.ID, Target: teamA, Title: "Wrong project", Status: service.Todo},
		{ID: 6, Node: node, Project: project, Session: pastA.ID, Assignment: protocol.SessionID{99}, Target: teamA, Title: "Missing child", Status: service.Todo},
		{ID: 7, Node: node, Project: project, Target: teamA, Title: "Unlinked draft", Status: service.Todo},
	}}

	for _, tc := range []struct {
		owner string
		want  map[protocol.SessionID]activityGroup
	}{
		{teamA, map[protocol.SessionID]activityGroup{result.ID: activityResults, waiting.ID: activityWaiting, currentA.ID: activityRunning, manual.ID: activityFollowUp}},
		{teamB, map[protocol.SessionID]activityGroup{queued.ID: activityRunning}},
		{roleA, nil},
		{roleB, nil},
		{sailry, map[protocol.SessionID]activityGroup{bot.ID: activityResults, addressed.ID: activityResults}},
	} {
		p.selected = tc.owner
		var draft protocol.SessionID
		p.opened = &draft
		p.projectScreen()
		rows := p.projection.Activities
		if p.projection.Session != draft || len(rows) != len(tc.want) {
			t.Fatalf("%s: got %d rows and open %v, want %d rows and an unsent draft: %+v", tc.owner, len(rows), p.projection.Session, len(tc.want), rows)
		}
		for _, row := range rows {
			group, ok := tc.want[row.target.session]
			if !ok || row.group() != group || !row.CanOpen || (row.ContextKey == "assistant_activity_discussion_run") != (row.target.parent != (protocol.SessionID{})) {
				t.Fatalf("%s: unexpected activity %+v", tc.owner, row)
			}
			delete(tc.want, row.target.session)
			switch row.target.session {
			case result.ID:
				if row.target.parent != pastA.ID || row.Project != "Atlas" || row.Person.Key != roleA || row.Person.Name != "Reviewer" || row.Title != "Migration review" || row.ItemID != 1 || row.Kind != "completed" {
					t.Fatalf("child result did not retain its exact title, project and assignee: %+v", row)
				}
			case queued.ID:
				if row.ItemID != 0 || row.target.parent != parentB.ID || row.Kind != "queued" {
					t.Fatalf("foreign assignment was attached to a real child: %+v", row)
				}
			case manual.ID:
				if row.Stage != service.InReview || row.target.parent != (protocol.SessionID{}) || row.Kind != "follow-up" {
					t.Fatalf("stored follow-up was confused with an execution: %+v", row)
				}
			case bot.ID, addressed.ID:
				if row.Project != "" || row.target.project != (protocol.ProjectID{}) {
					t.Fatalf("a project name in projectless discussion attached a project: %+v", row)
				}
			}
		}
	}
}

func TestActivityKindDoesNotConfuseResultsWithAttentionOrQueue(t *testing.T) {
	for _, tc := range []struct {
		name, status, wait, want    string
		queue, background           uint32
		result, archived, inherited bool
	}{
		{name: "approval wins", status: "running", wait: "approval", queue: 1, result: true, want: "approval"},
		{name: "reply wins", status: "stopping", wait: "input", result: true, want: "input"},
		{name: "stopping", status: "stopping", result: true, want: "stopping"},
		{name: "queued after a result", status: "completed", queue: 1, result: true, want: "queued"},
		{name: "background after a result", status: "completed", background: 1, result: true, want: "background"},
		{name: "ordinary turn result", status: "completed"},
		{name: "child finished", status: "completed", result: true, want: "completed"},
		{name: "child failed", status: "failed", result: true, want: "failed"},
		{name: "child cancelled", status: "cancelled", result: true, want: "cancelled"},
		{name: "child interrupted", status: "interrupted", result: true, want: "interrupted"},
		{name: "continued without outcome", status: "continued", result: true},
		{name: "archived result", status: "completed", result: true, queue: 1, archived: true, want: "completed"},
		{name: "inherited result", status: "completed", result: true, inherited: true},
		{name: "inherited attention", status: "running", wait: "approval", result: true, inherited: true},
		{name: "missing run", result: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := view.Session{ID: protocol.SessionID{1}, Archived: tc.archived}
			s.Activity.Queued, s.Activity.Background = tc.queue, tc.background
			if tc.status != "" {
				s = activityRun(s, testprotocol.ConversationStatus(tc.status))
				if tc.inherited {
					s.Activity.Run.Origin = new(protocol.SessionID{2})
				}
			}
			if tc.wait != "" {
				if err := json.Unmarshal([]byte(`"`+tc.wait+`"`), &s.Activity.Waiting); err != nil {
					t.Fatal(err)
				}
			}
			if got := activityKind(s, tc.result); got != tc.want {
				t.Fatalf("state = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOpenActivityPinsExactChildWithoutChangingDiscussion(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	old := assignmentParent(1, sailry, &project)
	main := assignmentParent(2, sailry, nil)
	child := activityRun(assignmentChild(t, 3, old, "Read results", 3), "completed")
	wrongParent := assignmentChild(t, 3, main, "Read results", 3)
	wrongParent.Project = &project
	sibling := assignmentChild(t, 4, old, "Read results", 4)
	snap := testprotocol.Snapshot{Sessions: []view.Session{old, main, child, sibling}, Projects: []protocol.Project{{ID: project, Name: "Atlas"}}}
	var fixed view.ConversationSpec
	mounts, closed := 0, 0
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot:    func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		OpenSession: func(protocol.NodeID, protocol.SessionID) { t.Fatal("activity switched to the project workspace") },
		MountConversation: func(spec view.ConversationSpec) view.Conversation {
			if spec.Session == (protocol.SessionID{}) {
				return view.Conversation{Render: func(*ui.Context) {}, Close: func() {}, SelectedSession: func() protocol.SessionID { return main.ID }}
			}
			fixed = spec
			mounts++
			return view.Conversation{Render: func(*ui.Context) {}, Close: func() { closed++ }}
		},
	}
	p := workbench{
		selected: sailry, active: true, loaded: true, visible: func() bool { return true },
		services: services, data: readCatalog(services, nil), boardFilter: project.String(),
		conversations: make(map[service.Scope]view.Conversation),
	}
	p.projectScreen()
	if len(p.projection.Activities) != 1 {
		t.Fatalf("expected one finished execution: %+v", p.projection.Activities)
	}
	row := p.projection.Activities[0]
	p.openActivity(row.Key)
	p.projectScreen()
	if p.projection.ActivityView == nil || p.projection.ActivityView.target.session != child.ID || p.projection.Session != main.ID || p.selected != sailry || p.board || p.boardFilter != project.String() {
		t.Fatalf("opening the child changed the underlying discussion or project scope: %+v", p.projection)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		if selected := p.projection.ActivityView; selected != nil {
			p.renderActivityConversation(c, *selected)
		}
	}, 400, 300)
	tester.Frame()
	tester.Frame()
	if mounts != 1 || fixed.Session != child.ID || fixed.Draft != nil || fixed.Config != nil || fixed.ProjectMentions || !fixed.Match(child) || !fixed.CanSend() {
		t.Fatalf("fixed view did not mount the admitted child exactly once: %+v", fixed)
	}
	wrongProject, archived := child, child
	wrongProject.Project, archived.Archived = nil, true
	for _, s := range []view.Session{old, main, sibling, wrongParent, wrongProject, archived} {
		if fixed.Match(s) {
			t.Fatalf("fixed view accepted a parent, sibling or invalid child: %+v", s)
		}
	}
	p.closeActivity()
	p.projectScreen()
	tester.Frame()
	if closed != 1 || fixed.CanSend() || p.projection.ActivityView != nil || p.projection.Session != main.ID {
		t.Fatal("closing the view did not release the child and keep the main discussion")
	}

	p.openActivity(row.Key)
	p.projectScreen()
	tester.Frame()
	// Retiring the child does not open the parent's transcript instead.
	snap.Sessions = []view.Session{old, main, sibling}
	p.data = readCatalog(services, nil)
	p.projectScreen()
	tester.Frame()
	p.openActivity(row.Key)
	p.projectScreen()
	if mounts != 2 || closed != 2 || p.projection.ActivityView != nil || p.projection.Session != main.ID {
		t.Fatal("an outdated row was routed to a different conversation")
	}
}
