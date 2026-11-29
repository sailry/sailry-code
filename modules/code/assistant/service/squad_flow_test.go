package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSquadFlowDecisionFollowsTheFrozenWork(t *testing.T) {
	store := NewStore(t.TempDir())
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	turn, member := protocol.TurnID{17}, protocol.RoleID{23}
	work.Turn, work.Role = &turn, nil
	work.Team = &protocol.TeamSelection{ID: protocol.TeamID{7}, Revision: new(uint64(1))}
	work.Flow = &protocol.TeamFlowRun{
		Session: *work.Session, Turn: turn, Status: protocol.TeamFlowRunning,
		Lead: member, Members: []protocol.RoleReference{{ID: member, Revision: 1}},
		Steps: []protocol.TeamFlowStep{{Kind: protocol.TeamFlowReview, Role: member}},
		Round: 3, MaxRounds: 3,
	}
	apply := func(state protocol.ProjectTaskWorkState, flowState, detail string) Item {
		t.Helper()
		work.State, work.Flow.Status, work.Detail = state, flowState, detail
		work.Revision++
		work.Flow.Revision++
		work.UpdatedAt++
		_, item, effect, err := store.ImportNodeWorkDetailed(node, work)
		if err != nil || !effect.Changed {
			t.Fatalf("import %s/%s: %+v, %v", state, flowState, effect, err)
		}
		return item
	}
	inbox := func() []InboxItem {
		t.Helper()
		items, err := store.ListInbox(work.Project, false)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	active := apply(protocol.ProjectTaskWorkInProgress, protocol.TeamFlowRunning, "")
	_, err := store.SaveProjectSource(ProjectSource{
		Project: work.Project, Kind: SourceKindGitHubRepo, Account: protocol.ConnectorAccountID{3},
		Owner: "release", Repo: "docs", Enabled: true, IncludeIssues: true, TwoWay: SourceTwoWay{CommentOnDelivered: true, CommentOnDone: true},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.AttachExternalRef(active.ID, active.Revision, protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "release/docs#10"})
	if err != nil {
		t.Fatal(err)
	}
	item := apply(protocol.ProjectTaskWorkSubmitted, protocol.TeamFlowAwaitingDecision, "The checks still fail.")
	first := inbox()
	if item.Status != InReview || len(first) != 1 || !first[0].FlowDecision || first[0].Kind != InboxDecision || first[0].Item != item.ID {
		t.Fatalf("pause: item=%+v inbox=%+v", item, first)
	}
	if wakes, err := store.PendingSourceWakes(); err != nil || len(wakes) != 0 {
		t.Fatalf("a waiting squad published a source delivery: %+v, %v", wakes, err)
	}
	if _, _, effect, err := store.ImportNodeWorkDetailed(node, work); err != nil || effect.Changed {
		t.Fatalf("repeated pause: %+v, %v", effect, err)
	}
	item.Flow.Steps[0].Role = protocol.RoleID{}
	if saved, found, err := store.Item(item.ID); err != nil || !found || saved.Flow.Steps[0].Role != member || work.Flow.Steps[0].Role != member {
		t.Fatalf("caller changed canonical flow: %+v %v", saved.Flow, err)
	}
	item = apply(protocol.ProjectTaskWorkInProgress, protocol.TeamFlowRunning, "Retry review.")
	if item.Status != InProgress || item.Delivery != "" || len(inbox()) != 0 {
		t.Fatalf("retry left the old decision open: %+v", item)
	}
	apply(protocol.ProjectTaskWorkSubmitted, protocol.TeamFlowAwaitingDecision, "Still blocked.")
	again := inbox()
	if len(again) != 1 || again[0].ID == first[0].ID || !again[0].FlowDecision {
		t.Fatalf("second pause: %+v", again)
	}
	apply(protocol.ProjectTaskWorkInProgress, protocol.TeamFlowRunning, "")
	apply(protocol.ProjectTaskWorkSubmitted, protocol.TeamFlowCompleted, "Checks passed.")
	done := inbox()
	if len(done) != 1 || done[0].Kind != InboxReview || done[0].FlowDecision {
		t.Fatalf("finished run should open normal acceptance: %+v", done)
	}
	if wakes, err := store.PendingSourceWakes(); err != nil || len(wakes) != 1 || wakes[0].Event.Kind != protocol.TaskFeedbackDelivered || wakes[0].Event.Detail != "Checks passed." {
		t.Fatalf("expected one source delivery after the completed workflow: %+v, %v", wakes, err)
	}
}
