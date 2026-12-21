package mobile

import (
	"sync/atomic"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// One identity per direct send. The worker publishes only the public ID
// before Execute. The UI owns the matched turn even if the queue drains
// while the receipt is still in flight.
type directEcho struct {
	id   atomic.Pointer[string]
	turn string
	seen inbox.SubmissionHistory
}

func (e *directEcho) prepared(id string) { e.id.Store(&id) }

func (e *directEcho) observed(turn string) bool {
	return e != nil && turn != "" && (e.turn == turn || e.seen[turn])
}

func (e *directEcho) visible(items []inbox.Message) bool {
	if e == nil {
		return false
	}
	id := e.id.Load()
	if id == nil || *id == "" {
		return false
	}
	// Once the host has shown this exact request, a shorter page or a
	// withdrawal must not put the draft back at the end of the queue.
	if e.turn != "" {
		return true
	}
	for i := len(items) - 1; i >= 0; i-- {
		m := &items[i]
		if !m.User {
			continue
		}
		if m.Queued && wire.String(m.QueueItem, "request") == *id {
			e.turn = m.Turn
			return true
		}
	}
	return false
}
