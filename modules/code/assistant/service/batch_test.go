package assistant

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBatchOrchestrationBarrierAndPeerReviewLifecycle(t *testing.T) {
	store := NewStore(t.TempDir())
	proj := protocol.ProjectID{1}
	reviewer := protocol.RoleID{2}

	a, err := store.Create(Draft{Project: proj, Title: "Code review", Description: "Check logic"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Create(Draft{Project: proj, Title: "Security review", Description: "Check authz"})
	if err != nil {
		t.Fatal(err)
	}
	a, err = store.AttachOrchestration(a.ID, "review-batch-1", BatchGoalReview, reviewer.String())
	if err != nil {
		t.Fatalf("AttachOrchestration A: %v", err)
	}
	b, err = store.AttachOrchestration(b.ID, "review-batch-1", BatchGoalReview, "")
	if err != nil {
		t.Fatalf("AttachOrchestration B: %v", err)
	}
	if a.ReviewerRole != "role:"+reviewer.String() || a.BatchID != "review-batch-1" {
		t.Fatalf("unexpected A orchestration metadata: %+v", a)
	}

	// Only B delivered so far -> barrier not ready.
	b, err = store.StartTurnReview(b.ID, b.Revision, "Security findings")
	if err != nil {
		t.Fatal(err)
	}
	if _, ready, err := store.BatchReadyForSynthesis("review-batch-1"); err != nil || ready {
		t.Fatalf("expected barrier not ready while A is still Todo (ready=%v, err=%v)", ready, err)
	}

	// A delivers, but still needs independent peer review -> barrier still waits.
	a, err = store.StartTurnReview(a.ID, a.Revision, "Code findings")
	if err != nil {
		t.Fatal(err)
	}
	if !a.NeedsPeerReview() {
		t.Fatalf("expected A to need peer review before approval")
	}
	if _, ready, err := store.BatchReadyForSynthesis("review-batch-1"); err != nil || ready {
		t.Fatalf("expected barrier to wait for A peer review (ready=%v, err=%v)", ready, err)
	}

	// Peer reviewer approves A -> barrier becomes ready!
	a, err = store.RecordPeerReviewPassed(a.ID, a.Revision, a.DeliverySequence(), "Peer verified")
	if err != nil {
		t.Fatalf("RecordPeerReviewPassed: %v", err)
	}
	items, ready, err := store.BatchReadyForSynthesis("review-batch-1")
	if err != nil || !ready || len(items) != 2 {
		t.Fatalf("expected barrier ready with 2 items, got len=%d ready=%v err=%v", len(items), ready, err)
	}

	// Coordinator synthesizes batch -> all items Done & BatchSynthesized, barrier no longer fires.
	doneItems, _, err := store.CompleteBatchSynthesisWithDelta("review-batch-1", "Cross-review complete", "done", "", []TaskSection{
		{Title: "共识发现", Desc: "两项高危权限问题已交叉确认", Content: "详细合并发现"},
	})
	if err != nil {
		t.Fatalf("CompleteBatchSynthesisWithDelta: %v", err)
	}
	if len(doneItems) != 2 || doneItems[0].Status != Done || doneItems[1].Status != Done || !doneItems[0].BatchSynthesized || !doneItems[1].BatchSynthesized {
		t.Fatalf("unexpected synthesized items: %+v", doneItems)
	}
	if _, ready, err := store.BatchReadyForSynthesis("review-batch-1"); err != nil || ready {
		t.Fatalf("expected already-synthesized batch not to re-trigger (ready=%v, err=%v)", ready, err)
	}
}
