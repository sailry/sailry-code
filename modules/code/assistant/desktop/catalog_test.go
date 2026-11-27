package desktop

import (
	"encoding/json"
	"testing"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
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

func TestOnlyActiveRunStatusesAreFollowing(t *testing.T) {
	for status, want := range map[string]bool{"running": true, "stopping": true, "queued": true, "completed": false, "failed": false} {
		if got := runningStatus(status); got != want {
			t.Errorf("following %q = %v, want %v", status, got, want)
		}
	}
}
