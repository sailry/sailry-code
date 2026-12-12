package tasksnode

import (
	"context"
	"errors"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type batchRecoveryHost struct {
	preReviewTestHost
	early bool
	turn  protocol.TurnID
}

func (h *batchRecoveryHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	id, err := h.preReviewTestHost.QueueModuleTurn(ctx, req)
	h.turn = id
	if h.early {
		module{}.OnTurnCompleted(ctx, h, native.TurnCompletionEvent{Turn: id, Status: protocol.ConversationStatusFailed})
	}
	return id, err
}

func TestBatchSynthesisRecovery(t *testing.T) {
	for _, scenario := range []string{"failed", "missing tool", "early", "restart", "queue error", "stale", "completed", "failed batch", "cancelled batch"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			host := &batchRecoveryHost{early: scenario == "early"}
			team := protocol.TeamID{1}
			host.teams = []protocol.TeamProfile{{ID: team, Revision: 1}}
			host.latestDesk = map[string]protocol.SessionID{assistant.SquadDeskAssociation + ":" + team.String(): {4}}
			store := assistant.NewStore(dir)
			host.svc = &BoardService{store: store, host: host}
			item, err := store.Create(assistant.Draft{Node: host.LocalNodeID(), Project: protocol.ProjectID{2}, Owner: "team:" + team.String(), Title: "Check results"})
			if err != nil {
				t.Fatal(err)
			}
			item, err = store.AttachOrchestration(item.ID, "check", assistant.BatchGoalReview, "")
			if err != nil {
				t.Fatal(err)
			}
			item, err = store.StartTurnReview(item.ID, item.Revision, "Original results")
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "failed batch":
				item, _, err = store.MarkFailedWithDelta(item.ID, item.Revision, "Execution stopped")
			case "cancelled batch":
				item, _, err = store.CancelWithDelta(item.ID, item.Revision, "Cancelled by owner")
			}
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "queue error" {
				host.queueErr = errors.New("queue unavailable")
			}
			host.svc.recoverPendingPreReviews(ctx)
			if len(host.published) != 1 || host.published[0].Topic != wakeTopicBatchSynthesis {
				t.Fatalf("missing batch wake: %+v", host.published)
			}
			wake := host.published[0]
			if err := handleBatchSynthesisWake(ctx, host, wake); err != nil {
				t.Fatal(err)
			}
			if scenario != "queue error" && len(host.turns) != 1 {
				t.Fatalf("queued %d turns", len(host.turns))
			}
			if err := handleBatchSynthesisWake(ctx, host, wake); err != nil {
				t.Fatal(err)
			}
			ev := native.TurnCompletionEvent{Turn: host.turn, Status: protocol.ConversationStatusFailed}
			switch scenario {
			case "early", "queue error":
				// No further completion is coming.
			case "restart", "failed batch", "cancelled batch":
				host.svc = &BoardService{store: assistant.NewStore(dir), host: host}
				host.svc.recoverPendingPreReviews(ctx)
			case "completed":
				if _, _, err := store.CompleteBatchSynthesisWithDelta("check", "Reviewed", "done", "", nil); err != nil {
					t.Fatal(err)
				}
				module{}.OnTurnCompleted(ctx, host, ev)
				if len(host.deliveries) != 0 {
					t.Fatal("fallback reported an already synthesized batch")
				}
				return
			case "stale":
				if _, err := store.SetProgress(item.ID, item.Revision, "new evidence"); err != nil {
					t.Fatal(err)
				}
				module{}.OnTurnCompleted(ctx, host, ev)
				if len(host.deliveries) != 0 || len(host.published) != 2 {
					t.Fatalf("stale completion, reports=%d wakes=%d", len(host.deliveries), len(host.published))
				}
				return
			default:
				host.svc.recoverPendingPreReviews(ctx)
				if len(host.deliveries) != 0 || len(host.turns) != 1 {
					t.Fatal("recovery interrupted an active synthesis")
				}
				if scenario == "missing tool" {
					ev.Status = protocol.ConversationStatusCompleted
				}
				module{}.OnTurnCompleted(ctx, host, ev)
			}
			got, found, err := store.Item(item.ID)
			if err != nil || !found || !got.BatchSynthesized || len(host.deliveries) != 1 {
				t.Fatalf("missing fallback: %+v reports=%d err=%v", got, len(host.deliveries), err)
			}
			if item.Status == assistant.Failed || item.Status == assistant.Cancelled {
				if got.Status != item.Status {
					t.Fatalf("overwrote terminal item: %+v", got)
				}
			} else if !got.NeedsOwnerReview() || got.Delivery != item.Delivery {
				t.Fatalf("lost original delivery or owner decision: %+v", got)
			}
			module{}.OnTurnCompleted(ctx, host, ev)
			host.svc.recoverPendingPreReviews(ctx)
			if err := handleBatchSynthesisWake(ctx, host, wake); err != nil || len(host.deliveries) != 1 || len(host.published) != 1 {
				t.Fatalf("duplicate report or wake: %v", err)
			}
		})
	}
}
