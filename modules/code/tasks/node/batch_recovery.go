package tasksnode

import (
	"context"
	"errors"
	"sync"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p batchSynthesisPayload) receiptKey() string {
	return "owner-batch-synthesis:" + p.BatchID + ":" + p.Snapshot
}

// A zero turn reserves the snapshot while QueueModuleTurn is in flight.
// Completion can arrive synchronously, before the host returns its turn ID.
type batchSynthesisTracker struct {
	mu     sync.Mutex
	active map[batchSynthesisPayload]protocol.TurnID
	early  map[protocol.TurnID]bool
}

func (t *batchSynthesisTracker) begin(p batchSynthesisPayload) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, found := t.active[p]; found {
		return false
	}
	if t.active == nil {
		t.active = make(map[batchSynthesisPayload]protocol.TurnID)
	}
	t.active[p] = protocol.TurnID{}
	return true
}

func (t *batchSynthesisTracker) finish(p batchSynthesisPayload, turn protocol.TurnID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	early := t.early[turn]
	if early || turn == (protocol.TurnID{}) {
		delete(t.active, p)
	} else {
		t.active[p] = turn
	}
	for _, id := range t.active {
		if id == (protocol.TurnID{}) {
			return early
		}
	}
	clear(t.early)
	return early
}

func (t *batchSynthesisTracker) pop(turn protocol.TurnID) (batchSynthesisPayload, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	queueing := false
	for p, id := range t.active {
		if id == turn {
			delete(t.active, p)
			return p, true
		}
		queueing = queueing || id == (protocol.TurnID{})
	}
	if queueing {
		if t.early == nil {
			t.early = make(map[protocol.TurnID]bool)
		}
		t.early[turn] = true
	}
	return batchSynthesisPayload{}, false
}

// A successful tool call has already consumed the snapshot. Otherwise expose
// the original deliveries for an owner decision, regardless of turn status.
func (s *BoardService) finishBatchSynthesis(ctx context.Context, host native.Host, p batchSynthesisPayload) {
	items, ready, err := s.store.BatchReadyForSynthesis(p.BatchID, p.Scope)
	if err == nil && ready {
		if batchDeliverySignature(items) != p.Snapshot {
			s.maybeTriggerBatchSynthesis(ctx, host, items[0])
			return
		}
		err = s.fallbackFinalizeBatchSynthesis(ctx, host, p.BatchID, items)
	}
	if err != nil && !errors.Is(err, assistant.ErrRevisionConflict) {
		sdklogging.Warn("tasks", "batch_synthesis_fallback", sdklogging.ErrorDetail(err))
	}
}
