package mobile

import (
	"slices"
	"sync"
	"sync/atomic"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// A queued input can be claimed or withdrawn between consecutive frames.
// Keep only public identities from skipped live pages, never their payloads.
// The observer does not access the UI-owned draft, even during a reconnect.
func latestTimeline(post func(func()), apply func(inbox.Timeline, []inbox.Message)) func(inbox.Timeline) {
	var mu sync.Mutex
	var pending bool
	var frame inbox.Timeline
	var skipped inbox.SkippedInputs
	return func(next inbox.Timeline) {
		mu.Lock()
		schedule := !pending
		if pending && frame.Connected {
			skipped.Observe(frame.Items)
		}
		frame, pending = next, true
		mu.Unlock()
		if schedule {
			post(func() {
				mu.Lock()
				v, prior := frame, skipped
				frame, skipped, pending = inbox.Timeline{}, inbox.SkippedInputs{}, false
				mu.Unlock()
				apply(v, prior.Messages())
			})
		}
	}
}

// Navigation can cancel the reader after it posted a live frame. Settle
// identities on this host's UI, but never apply an old page to a new reader.
func (a *app) deliverTimeline(th *thread, id string, v inbox.Timeline, skipped []inbox.Message) {
	current := a.thread == th && th.ctx.Err() == nil
	owner := th
	if !current && a.thread != nil && a.thread.composer == th.composer && a.thread.chat.ID == id {
		owner = a.thread
	}
	if len(skipped) != 0 {
		owner.observeInputs(skipped)
		a.outbox.Observe(id, skipped)
	}
	if current {
		if v.Failed && !th.olderError {
			a.alerts.toast = i18n.T("chat_history_failed")
		}
		th.applyTimeline(v)
	} else if v.Connected {
		owner.observeInputs(v.Items)
	}
	if v.Connected {
		a.outbox.Observe(id, v.Items)
	}
}

func (th *thread) observeInputs(items []inbox.Message) {
	if th.composer != nil && th.direct != nil && (th.submitting != nil || th.request != "") {
		th.direct.seen.Observe(items)
		th.direct.visible(items)
	}
	th.admitted = slices.DeleteFunc(th.admitted, func(p inbox.Outgoing) bool {
		return slices.ContainsFunc(items, p.Matches)
	})
}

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
		if m.Queued && m.Submission() != "" && wire.String(m.QueueItem, "request") == *id {
			e.turn = m.Submission()
			return true
		}
	}
	return false
}
