package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestCardMetadataUsesDispatchOriginAndChildReply(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	draft := view.ConversationDraft{}
	draft.Team[0], draft.Role[0] = 3, 4
	team, role := "team:"+draft.Team.String(), "role:"+draft.Role.String()
	parent := assignmentParent(5, team, &project)
	child := assignmentChild(t, 6, parent, "Inspect the logs", 20)
	(*child.Delegation).Role = &draft.Role
	// Deleted roles retain their names in the frozen profiles. The second
	// profile was available but never received the assignment.
	child.Roles.Profiles = slices.Grow(child.Roles.Profiles, 2)[:2]
	child.Roles.Profiles[0].ID, child.Roles.Profiles[0].Name = draft.Role, "Analyst"
	child.Roles.Profiles[1].ID[0], child.Roles.Profiles[1].Name = 9, "Observer"
	child.Archived, parent.Archived = true, true
	parent.Activity.Run = &testprotocol.ConversationRun{FinishedMs: new(int64(900))}
	child.Activity.Run = &testprotocol.ConversationRun{StartedMs: new(int64(200)), FinishedMs: new(int64(400))}
	snap := testprotocol.Snapshot{Sessions: []view.Session{child, parent}}
	snap.Teams = slices.Grow(snap.Teams, 1)[:1]
	snap.Teams[0].ID, snap.Teams[0].Name = draft.Team, "Engineering"
	services := view.Services{Node: node, Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true }}
	p := workbench{services: services, data: readCatalog(services, project, nil), previews: map[protocol.SessionID]string{parent.ID: "Parent reply", child.ID: "Child reply"}}
	p.previewVersions = p.data.previews
	item := service.Item{Title: child.Activity.Title, Node: node, Project: project, Session: parent.ID, Assignment: child.ID, Target: role, UpdatedAt: 100}
	meta := p.cardMetadata(item)
	if meta.Message != "Child reply" || meta.UpdatedAt != 400 || len(meta.People) != 2 || meta.People[0].Key != team || meta.People[0].Name != "Engineering" || meta.People[1].Key != role || meta.People[1].Name != "Analyst" {
		t.Fatalf("delegated card = %+v", meta)
	}
	p.data.cardSessions[parent.ID].Association.ID = role
	item.UpdatedAt = 500
	if got := p.cardMetadata(item); len(got.People) != 1 || got.People[0].Key != role || got.UpdatedAt != 500 {
		t.Fatalf("same role and later board update = %+v", got)
	}
	p.previews[child.ID] = item.Title
	if got := p.cardMetadata(item); got.Message != "" {
		t.Fatalf("card repeated title as a message: %+v", got)
	}
	delete(p.data.cardSessions, child.ID)
	if got := p.cardMetadata(item); got.Message != "" || got.UpdatedAt != 500 {
		t.Fatalf("removed child leaked parent activity: %+v", got)
	}
	item.Assignment = protocol.SessionID{}
	if got := p.cardMetadata(item); got.Message != "Parent reply" || got.UpdatedAt != 900 {
		t.Fatalf("manual link = %+v", got)
	}
	item.Session = protocol.SessionID{}
	if got := p.cardMetadata(item); got.Message != "" || got.UpdatedAt != 500 {
		t.Fatalf("unlinked card = %+v", got)
	}
	item.Session, item.Node = parent.ID, protocol.NodeID{8}
	if got := p.cardMetadata(item); got.Message != "" || len(got.People) > 0 {
		t.Fatalf("foreign card leaked local data: %+v", got)
	}
}

func TestBoardPreviewReadsDeduplicateAndSettleFailures(t *testing.T) {
	node := protocol.NodeID{1}
	parent := assignmentParent(2, sailry, nil)
	child := assignmentChild(t, 3, parent, "Inspect", 3)
	child.Activity.Run = &testprotocol.ConversationRun{Status: "completed"}
	child.Activity.Run.Turn[0] = 4
	snap := testprotocol.Snapshot{Sessions: []view.Session{parent, child}}
	item := service.Item{Node: node, Session: parent.ID, Assignment: child.ID}
	p := workbench{readContext: t.Context(), projection: screen{Items: []service.Item{item, item}}}
	p.services = view.Services{Node: node, Snapshot: func(protocol.NodeID) (*testprotocol.Snapshot, bool) { return &snap, true },
		Async: func(f func()) bool { f(); return true }, Post: func(f func(*ui.Context)) bool { f(nil); return true },
		Prepare: func(c protocol.Command) protocol.Request { return protocol.Request{Target: node, Command: c} },
	}
	var reads int
	p.services.Execute = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		reads++
		data, err := json.Marshal(req.Command.Data)
		var q struct{ Sessions []protocol.SessionID }
		if err != nil || json.Unmarshal(data, &q) != nil || req.Target != node || req.Command.Kind != "read_activity" || !slices.Equal(q.Sessions, []protocol.SessionID{child.ID}) {
			t.Fatalf("unexpected preview read: %s %v", data, err)
		}
		if reads == 1 {
			return protocol.Output{}, errors.New("offline")
		}
		return protocol.Output{Kind: "activity", Data: []preview{{Session: child.ID, Text: new("Latest\n reply")}}}, nil
	}
	p.data = readCatalog(p.services, protocol.ProjectID{}, nil)
	p.refreshPreviews()
	if reads != 0 {
		t.Fatal("requested a preview while offline")
	}
	p.data.connected = true
	p.refreshPreviews()
	p.refreshPreviews()
	if reads != 1 {
		t.Fatalf("reads after settling failure: %d", reads)
	}
	key := p.data.previews[child.ID]
	key.attention++
	p.data.previews[child.ID] = key
	p.refreshPreviews()
	p.refreshPreviews()
	if reads != 2 || p.cardMetadata(item).Message != "Latest reply" {
		t.Fatalf("reads = %d, card = %+v", reads, p.cardMetadata(item))
	}
}
