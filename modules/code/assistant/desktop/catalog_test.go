package desktop

import (
	"encoding/json"
	"slices"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestBoardProjectAppearanceFollowsSelectedHost(t *testing.T) {
	project := protocol.ProjectID{3}
	appearances := map[protocol.NodeID]protocol.ProjectsAppearance{
		{1}: {Icon: "terminal", Color: "green"},
		{2}: {Icon: "science", Color: "violet"},
	}
	services := view.Services{Snapshot: func(node protocol.NodeID) (*testprotocol.Snapshot, bool) {
		appearance, ok := appearances[node]
		if !ok {
			return nil, false
		}
		return &testprotocol.Snapshot{Projects: []protocol.Project{{ID: project, Name: "Atlas", Appearance: appearance}}}, true
	}}
	for node, want := range appearances {
		services.Node = node
		p := workbench{view: viewBoard, boardFilter: boardAllProjects, services: services, data: readCatalog(services, nil)}
		p.projectScreen()
		row := slices.IndexFunc(p.projection.Projects, func(p projectRow) bool { return p.Key == project.String() })
		if row < 0 || p.projection.Projects[row].Appearance != want {
			t.Fatalf("projects on %v = %+v, want Atlas with %+v", node, p.projection.Projects, want)
		}
	}
}

func TestUnownedAttentionIsSeparateAndExcludesArchivedSessions(t *testing.T) {
	project := protocol.Project{ID: protocol.ProjectID{1}, Name: "Atlas"}
	node := protocol.NodeID{1}
	session := view.Session{Project: &project.ID, ID: protocol.SessionID{2}, CreationOrder: 3}
	session.Activity.Title = "Check migration"
	if err := json.Unmarshal([]byte(`"approval"`), &session.Activity.Waiting); err != nil {
		t.Fatal(err)
	}
	archived, queued := session, session
	archived.ID, archived.Archived = protocol.SessionID{3}, true
	queued.ID, queued.Activity.Waiting, queued.Activity.Queued = protocol.SessionID{4}, nil, 1
	snap := testprotocol.Snapshot{Sessions: []view.Session{session, archived, queued}, Projects: []protocol.Project{project}}
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
	}
	p := workbench{selected: sailry, services: services, data: readCatalog(services, nil)}
	rows := p.projectActivities(protocol.SessionID{})
	if len(rows) != 1 || rows[0].group() != activityOther || rows[0].Kind != "approval" || rows[0].Project != "Atlas" || rows[0].target.session != session.ID || rows[0].Person.Key != "" {
		t.Fatalf("unexpected workspace attention: %+v", rows)
	}
}

func TestSailryCatalogKeepsGlobalGroupDefaultAndActivity(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	group := assignmentParent(4, sailry, nil)
	group.Association.Kind = view.GroupChatAssociationKind
	ordinary, legacy := assignmentParent(5, sailry, nil), assignmentParent(6, sailry, &project)
	group.CreationOrder, ordinary.CreationOrder, legacy.CreationOrder = 1, 10, 11
	group.Activity.Queued, ordinary.Activity.Queued, legacy.Activity.Queued = 1, 1, 1
	snap := testprotocol.Snapshot{Sessions: []view.Session{group, ordinary, legacy}}
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
	}
	data := readCatalog(services, nil)
	if got := data.associated[service.Scope{Node: node, Target: sailry}]; got != group.ID {
		t.Fatalf("default = %v, want group %v", got, group.ID)
	}
	if _, ok := data.associated[service.Scope{Node: node, Project: project, Target: sailry}]; ok {
		t.Fatal("project-bound Sailry history was indexed as a default")
	}
	if got, ok := data.sessions[legacy.ID]; !ok || got.Project == nil || *got.Project != project {
		t.Fatalf("original project-bound session was lost: %+v", got)
	}
	p := workbench{selected: sailry, services: services, data: data}
	rows := p.projectActivities(protocol.SessionID{})
	for _, tc := range []struct {
		session view.Session
		nameKey string
	}{{group, assistantBotNameKey}, {ordinary, assistantBotNameKey}} {
		if !slices.ContainsFunc(rows, func(entry activityEntry) bool {
			return entry.target.session == tc.session.ID && entry.Person.Key == sailry && entry.Person.nameKey == tc.nameKey
		}) {
			t.Fatalf("global activity %v missing or mislabeled in %+v", tc.session.ID, rows)
		}
	}
}
