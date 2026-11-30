package assistant

import (
	"testing"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestMoveTaskToCancelledClearsActiveStateAndDigest(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{10}
	item, err := store.Create(Draft{Node: node, Project: project, Title: "Drop unused task"})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := store.Move(item.ID, item.Revision, Cancelled)
	if err != nil {
		t.Fatalf("Move to Cancelled failed: %v", err)
	}
	if moved.Status != Cancelled || moved.NeedsInput != "" || moved.PendingDelivery != "" {
		t.Fatalf("unexpected cancelled item state: %+v", moved)
	}
	digest, err := store.BuildProjectDigest(node, project, 0, 0, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if digest.Counts.Todo != 0 || digest.Counts.InProgress != 0 || digest.Counts.InReview != 0 || digest.Counts.Done != 0 || len(digest.NeedsInput) != 0 {
		t.Fatalf("cancelled task leaked into project digest: %+v", digest)
	}
}

func TestCancelledTaskIgnoresLateNodeWorkAndClosesBlockedInbox(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{10}
	source := protocol.SessionID{2}
	execSession := protocol.SessionID{3}
	workID := protocol.RequestID{4}
	role := protocol.RoleReference{ID: protocol.RoleID{5}, Revision: 1}
	now := time.Now().UnixMilli()

	_, item, _, err := store.ImportNodeWorkDetailed(node, protocol.ProjectTaskWork{
		ID:        workID,
		Revision:  1,
		Project:   project,
		Title:     "Investigate cache miss",
		State:     protocol.ProjectTaskWorkInProgress,
		Detail:    "Profiling hot path",
		Source:    &source,
		Session:   &execSession,
		Role:      &role,
		UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed initial failed: %v", err)
	}
	if _, _, _, err := store.UpsertEscalation(InboxItem{
		Key:       "blocked:cache-miss",
		Kind:      InboxBlocked,
		Project:   project,
		Item:      item.ID,
		Session:   source,
		Title:     "Need cache policy decision",
		Body:      "Choose LRU or LFU",
		CreatedAt: now + 1,
	}); err != nil {
		t.Fatalf("UpsertEscalation failed: %v", err)
	}

	cancelled, delta, err := store.MoveWithDelta(item.ID, item.Revision, Cancelled)
	if err != nil {
		t.Fatalf("MoveWithDelta(Cancelled) failed: %v", err)
	}
	if cancelled.Status != Cancelled {
		t.Fatalf("status = %q, want cancelled", cancelled.Status)
	}
	if len(delta.ClosedBlocked) != 1 {
		t.Fatalf("ClosedBlocked = %d, want 1", len(delta.ClosedBlocked))
	}

	for i, state := range []protocol.ProjectTaskWorkState{
		protocol.ProjectTaskWorkInProgress,
		protocol.ProjectTaskWorkNeedsInput,
		protocol.ProjectTaskWorkSubmitted,
	} {
		_, after, effect, err := store.ImportNodeWorkDetailed(node, protocol.ProjectTaskWork{
			ID:        workID,
			Revision:  uint64(i + 2),
			Project:   project,
			Title:     "Investigate cache miss",
			State:     state,
			Detail:    "Late report " + string(state),
			Source:    &source,
			Session:   &execSession,
			Role:      &role,
			UpdatedAt: now + int64((i+2)*1000),
		})
		if err != nil {
			t.Fatalf("late ImportNodeWorkDetailed(%s) failed: %v", state, err)
		}
		if after.Status != Cancelled {
			t.Fatalf("late %s resurrected cancelled task to %q", state, after.Status)
		}
		if after.Revision != cancelled.Revision || effect.Changed || effect.Started {
			t.Fatalf("late %s should be a no-op on cancelled task: rev=%d want=%d effect=%+v", state, after.Revision, cancelled.Revision, effect)
		}
		if after.NeedsInput != "" || after.Delivery != "" || after.PendingDelivery != "" {
			t.Fatalf("late %s mutated cancelled task fields: %+v", state, after)
		}
		if effect.AppliedNeedsInput || effect.AppliedDelivery || effect.AppliedLateDelivery || len(effect.InboxDelta.OpenedReviews) != 0 {
			t.Fatalf("late %s triggered unexpected effects on cancelled task: %+v", state, effect)
		}
	}

	// Cancelled cards retain Cancelled status in contact card reads and reject edits/reassignments.
	cards, err := store.ReadContactCards(t.Context(), node, "role:"+role.ID.String(), map[protocol.ProjectID]string{project: "Alpha"}, protocol.ReadProjectTaskInput{})
	if err != nil || len(cards.Tasks) != 1 || cards.Tasks[0].Status != Cancelled || cards.Tasks[0].Session != cancelled.Assignment {
		t.Fatalf("ReadContactCards for cancelled task: cards=%+v err=%v", cards, err)
	}
	if _, err := store.Edit(cancelled.ID, cancelled.Revision, Draft{Project: project, Title: "Edited"}); err == nil {
		t.Fatal("Edit on cancelled task should fail")
	}
	if _, err := store.Reassign(cancelled.ID, cancelled.Revision, "self"); err == nil {
		t.Fatal("Reassign on cancelled task should fail")
	}
}
