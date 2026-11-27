package desktop

import (
	"encoding/json"
	"strconv"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func setCardTestRun(t *testing.T, session *view.Session, status testprotocol.ConversationStatus, wait string) {
	t.Helper()
	session.Activity.Run = &testprotocol.ConversationRun{Session: session.ID, Status: status}
	session.Activity.Waiting = nil
	if wait != "" {
		if err := json.Unmarshal([]byte(strconv.Quote(wait)), &session.Activity.Waiting); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCardWorkStateTracksExactSessionOnChange(t *testing.T) {
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	parent := assignmentParent(3, sailry, &project)
	child := assignmentChild(t, 4, parent, "Inspect replicas", 10)
	sibling := assignmentChild(t, 5, parent, "Inspect backups", 11)
	setCardTestRun(t, &parent, "running", "input")
	setCardTestRun(t, &sibling, "running", "approval")
	setCardTestRun(t, &child, "queued", "")
	snap := &testprotocol.Snapshot{Sessions: []view.Session{parent, child, sibling}}
	items := []service.Item{
		{ID: 1, Node: node, Project: project, Session: parent.ID, Assignment: child.ID, Status: service.Done},
		{ID: 2, Node: node, Project: project, Session: parent.ID, Assignment: sibling.ID, Status: service.Todo},
		{ID: 3, Node: node, Project: project, Session: parent.ID, Status: service.InProgress},
		{ID: 4, Node: node, Project: project, Status: service.Done},
	}
	var changed func()
	connected := true
	snapshots := 0
	p := workbench{
		ctx: t.Context(), visible: func() bool { return true }, selected: sailry, board: true, boardFilter: boardAllProjects, items: items,
		services: view.Services{
			Node: node, Connected: func() bool { return connected },
			OnChange: func(f func()) func() { changed = f; return func() { changed = nil } },
			Snapshot: func(id protocol.NodeID) (*testprotocol.Snapshot, bool) {
				snapshots++
				return snap, id == node
			},
		},
	}
	t.Cleanup(p.close)
	assertStates := func(want ...cardWorkState) {
		t.Helper()
		gotItems := p.projection.Items
		if len(gotItems) != len(items) {
			t.Fatalf("projected %d cards, want %d", len(gotItems), len(items))
		}
		for i, item := range gotItems {
			if item.Status != items[i].Status {
				t.Errorf("card %d phase = %s, want %s", item.ID, item.Status, items[i].Status)
			}
			if got := p.projection.CardMeta[item.ID].WorkState; got != want[i] {
				t.Errorf("card %d work state = %v, want %v", item.ID, got, want[i])
			}
		}
	}
	update := func(sessions ...view.Session) {
		t.Helper()
		snap = &testprotocol.Snapshot{Sessions: sessions}
		if changed == nil {
			t.Fatal("missing active workbench subscription")
		}
		changed()
		p.sync()
	}
	p.sync()
	assertStates(cardWorkQueued, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	p.sync()
	if snapshots != 1 {
		t.Fatalf("unchanged sync read %d snapshots", snapshots)
	}
	for _, step := range []struct {
		status testprotocol.ConversationStatus
		wait   string
		want   cardWorkState
	}{
		{"running", "", cardWorkRunning},
		{"running", "input", cardWorkAwaitingReply},
		{"running", "approval", cardWorkAwaitingApproval},
		{"running", "", cardWorkRunning},
		{"completed", "", cardWorkTurnFinished},
		{"running", "", cardWorkRunning},
		{"interrupted", "", cardWorkInterrupted},
	} {
		setCardTestRun(t, &child, step.status, step.wait)
		update(parent, child, sibling)
		assertStates(step.want, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	}
	setCardTestRun(t, &child, "running", "")
	connected = false
	update(parent, child, sibling) // The disconnected snapshot still has live-looking activity.
	assertStates(cardWorkUnknown, cardWorkUnknown, cardWorkUnknown, cardWorkNone)
	connected = true
	update(parent, child, sibling)
	assertStates(cardWorkRunning, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	wrongProject := child
	wrongProject.Project = new(protocol.ProjectID{6})
	update(parent, wrongProject, sibling)
	assertStates(cardWorkUnknown, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	wrongOrigin := child
	wrongOrigin.Delegation = assignmentChild(t, 7, sibling, "Other assignment", 12).Delegation
	update(parent, wrongOrigin, sibling)
	assertStates(cardWorkUnknown, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	update(parent, sibling)
	assertStates(cardWorkUnknown, cardWorkAwaitingApproval, cardWorkAwaitingReply, cardWorkNone)
	p.close()
	if changed != nil || p.projection.CardMeta != nil {
		t.Fatal("closed workbench retained its subscription or card projection")
	}
}

func TestProjectCardWorkStateDoesNotInferActiveWorkFromHistory(t *testing.T) {
	for _, tc := range []struct {
		name                string
		status              testprotocol.ConversationStatus
		wait                string
		archived, inherited bool
		queued, background  uint32
		want                cardWorkState
	}{
		{name: "empty history", want: cardWorkUnknown},
		{name: "unknown protocol status", status: "future-status", want: cardWorkUnknown},
		{name: "continued with no known successor", status: "continued", want: cardWorkUnknown},
		{name: "background counter does not identify a run", background: 1, want: cardWorkUnknown},
		{name: "queued work after successful turn", status: "completed", queued: 1, want: cardWorkQueued},
		{name: "stopping still has pending approval", status: "stopping", wait: "approval", want: cardWorkStopping},
		{name: "cancelled turn", status: "cancelled", want: cardWorkInterrupted},
		{name: "failed turn with queued input", status: "failed", queued: 1, want: cardWorkInterrupted},
		{name: "archived turn history", status: "completed", archived: true, want: cardWorkTurnFinished},
		{name: "archived session with stale active data", status: "running", wait: "approval", archived: true, want: cardWorkUnknown},
		{name: "inherited run", status: "completed", inherited: true, want: cardWorkUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			session := view.Session{ID: protocol.SessionID{1}, Archived: tc.archived}
			session.Activity.Queued, session.Activity.Background = tc.queued, tc.background
			if tc.status != "" {
				setCardTestRun(t, &session, tc.status, tc.wait)
			}
			if tc.inherited {
				session.Activity.Run.Origin = new(protocol.SessionID{2})
			}
			if got := projectCardWorkState(&session, true); got != tc.want {
				t.Errorf("work state = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestProjectCardWorkStateDoesNotPresentAuthenticationAsRunning(t *testing.T) {
	session := view.Session{ID: protocol.SessionID{1}}
	setCardTestRun(t, &session, "running", "")
	if err := json.Unmarshal([]byte(`{"kind":"controller_login"}`), &session.Activity.Run.Waiting); err != nil {
		t.Fatal(err)
	}
	if got := projectCardWorkState(&session, true); got != cardWorkUnknown {
		t.Errorf("work state = %v for authentication wait", got)
	}
}
