package tasks

import (
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestReopenedTaskLeavesCompletedBatch(t *testing.T) {
	for _, scenario := range []string{"continue", "return", "resubmit", "legacy"} {
		t.Run(scenario, func(t *testing.T) {
			store := NewStore(t.TempDir())
			reviewer := protocol.RoleID{2}
			for i := range 2 {
				item, err := store.Create(Draft{Project: protocol.ProjectID{1}, Owner: "team:a", Title: "Review findings"})
				if err != nil {
					t.Fatal(err)
				}
				role := ""
				if i == 0 {
					role = reviewer.String()
				}
				item, err = store.AttachOrchestration(item.ID, "original", BatchGoalReview, role)
				if err != nil {
					t.Fatal(err)
				}
				item, err = store.StartTurnReview(item.ID, item.Revision, "Initial delivery")
				if err != nil {
					t.Fatal(err)
				}
				if item.NeedsPeerReview() {
					if _, err := store.RecordPeerReviewPassed(item.ID, item.Revision, item.DeliverySequence(), "Reviewed"); err != nil {
						t.Fatal(err)
					}
				}
			}
			outcome := OwnerActionReply
			if scenario == "continue" {
				outcome = "done"
			}
			items, _, err := store.CompleteBatchSynthesisWithDelta("original", "Report", outcome, "", nil)
			if err != nil {
				t.Fatal(err)
			}
			item := items[0]
			switch scenario {
			case "continue":
				item, _, err = store.ContinueTaskWithDelta(item.ID, item.Revision, "", "", protocol.SessionID{}, protocol.WorktreeID{}, "", "Follow up")
			case "return":
				item, err = store.Return(item.ID, item.Revision, "Fix")
			case "resubmit":
				item, err = store.Deliver(item.ID, item.Revision, "Follow-up delivery")
			case "legacy":
				// Simulate a previously persisted pending delivery that still
				// belongs to a batch already reported to the owner.
				store.lock()
				data, loadErr := store.load()
				if loadErr == nil {
					data.Items[0].PreReviewStatus = PreReviewPending
					loadErr = store.save(data)
				}
				store.unlock()
				if loadErr != nil {
					t.Fatal(loadErr)
				}
				item, err = store.RecoverReopenedBatchItem(item.ID, item.Revision)
			}
			if err != nil {
				t.Fatal(err)
			}
			if item.PreReviewStatus != PreReviewPending {
				item, err = store.StartTurnReview(item.ID, item.Revision, "Follow-up delivery")
				if err != nil {
					t.Fatal(err)
				}
			}
			if item.BatchSynthesized || item.BatchID != "" || item.BatchGoal != "" || !item.NeedsPeerReview() || item.ReviewerRole != items[0].ReviewerRole {
				t.Fatalf("new review still bound to prior synthesis: %+v", item)
			}
			left, ready, err := store.BatchReadyForSynthesis("original")
			if err != nil || ready || len(left) != 1 || left[0] != items[1] {
				t.Fatalf("reopened sibling: %+v ready=%t err=%v", left, ready, err)
			}
		})
	}
}
