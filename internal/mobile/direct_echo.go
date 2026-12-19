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
}

func (e *directEcho) prepared(id string) { e.id.Store(&id) }

func (e *directEcho) visible(items []inbox.Message) bool {
	if e == nil {
		return false
	}
	id := e.id.Load()
	if id == nil || *id == "" {
		return false
	}
	for i := len(items) - 1; i >= 0; i-- {
		m := &items[i]
		if !m.User {
			continue
		}
		if e.turn != "" && m.Turn == e.turn {
			return true
		}
		if m.Queued && wire.String(m.QueueItem, "request") == *id {
			e.turn = m.Turn
			return true
		}
	}
	return false
}
