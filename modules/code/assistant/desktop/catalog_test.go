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

func TestWaitingIncludesOtherProjectsButNotArchivedSessions(t *testing.T) {
	project := protocol.Project{ID: protocol.ProjectID{1}, Name: "Atlas"}
	node := protocol.NodeID{1}
	session := view.Session{Project: &project.ID, ID: protocol.SessionID{2}, CreationOrder: 3}
	session.Activity.Title = "Check migration"
	if err := json.Unmarshal([]byte(`"approval"`), &session.Activity.Waiting); err != nil {
		t.Fatal(err)
	}
	var c catalog
	c.addActivity(node, session, []protocol.Project{project}, false, "Backend", recipientRow{})
	session.Archived = true
	c.addActivity(node, session, []protocol.Project{project}, false, "Backend", recipientRow{})
	session.Archived = false
	session.Activity.Waiting, session.Activity.Queued = nil, 1
	c.addActivity(node, session, []protocol.Project{project}, false, "Backend", recipientRow{})
	if len(c.activities) != 1 || !c.activities[0].Waiting || c.activities[0].Kind != "approval" || c.activities[0].Source != "Backend" || c.activities[0].Detail != "Atlas" || c.activities[0].session != session.ID {
		t.Fatalf("unexpected cross-project attention: %+v", c.activities)
	}
	c.activities = nil
	c.addActivity(node, session, []protocol.Project{project}, true, "Backend", recipientRow{})
	if len(c.activities) != 1 || c.activities[0].Waiting || c.activities[0].Kind != "queued" {
		t.Fatalf("queued work must be following, not waiting: %+v", c.activities)
	}
}

func TestSailryCatalogKeepsGlobalGroupDefaultAndActivityAcrossProjects(t *testing.T) {
	node, project, other := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.ProjectID{3}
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
	for _, selected := range []protocol.ProjectID{project, other, {}} {
		data := readCatalog(services, selected, nil)
		if got := data.associated[service.Scope{Node: node, Target: sailry}]; got != group.ID {
			t.Fatalf("project %v: default = %v, want group %v", selected, got, group.ID)
		}
		if _, ok := data.associated[service.Scope{Node: node, Project: project, Target: sailry}]; ok {
			t.Fatal("project-bound Sailry history was indexed as a default")
		}
		if got, ok := data.sessions[legacy.ID]; !ok || got.Project == nil || *got.Project != project {
			t.Fatalf("original project-bound session was lost: %+v", got)
		}
		for _, tc := range []struct {
			session view.Session
			nameKey string
		}{{group, sailryGroupChatNameKey}, {ordinary, sailryBotNameKey}} {
			if !slices.ContainsFunc(data.activities, func(entry activityEntry) bool {
				return entry.session == tc.session.ID && entry.Person.Key == sailry && entry.Person.nameKey == tc.nameKey
			}) {
				t.Fatalf("project %v: global activity %v missing or mislabeled in %+v", selected, tc.session.ID, data.activities)
			}
		}
	}
}

func TestOnlyActiveRunStatusesAreFollowing(t *testing.T) {
	for status, want := range map[string]bool{"running": true, "stopping": true, "queued": true, "completed": false, "failed": false} {
		if got := runningStatus(status); got != want {
			t.Errorf("following %q = %v, want %v", status, got, want)
		}
	}
}
