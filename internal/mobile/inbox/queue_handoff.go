package inbox

import (
	"slices"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// SkippedInputs holds only public identities until the next UI dispatch.
// A full transcript must not displace a short-lived queue request.
type SkippedInputs struct {
	turns    SubmissionHistory
	requests map[string]string
	order    []string
}

func (h *SkippedInputs) Observe(items []Message) {
	h.turns.Observe(items)
	for i := range items {
		m := &items[i]
		if !m.Queued {
			continue
		}
		id, request := m.Submission(), wire.String(m.QueueItem, "request")
		if id == "" || request == "" || h.requests[id] != "" {
			continue
		}
		if h.requests == nil {
			h.requests = make(map[string]string)
		}
		if len(h.order) == pageLimit {
			delete(h.requests, h.order[0])
			h.order = h.order[1:]
		}
		h.order = append(h.order, id)
		h.requests[id] = request
	}
}

func (h SkippedInputs) Messages() []Message {
	if len(h.turns)+len(h.order) == 0 {
		return nil
	}
	items := make([]Message, 0, len(h.turns)+len(h.order))
	for id := range h.turns {
		if h.requests[id] == "" {
			items = append(items, Message{User: true, Turn: id})
		}
	}
	for _, id := range h.order {
		items = append(items, Message{User: true, Turn: id, Queued: true, QueueItem: wire.Object{"request": h.requests[id]}})
	}
	return items
}

// SubmissionHistory keeps a bounded set of public input IDs while the
// receipt is in flight. Replacing a page must not undo an earlier match.
type SubmissionHistory map[string]bool

func (h *SubmissionHistory) Observe(items []Message) {
	for i := len(items) - 1; i >= 0; i-- {
		id := items[i].Submission()
		if id == "" || (*h)[id] {
			continue
		}
		if *h == nil {
			*h = make(SubmissionHistory)
		}
		if len(*h) == pageLimit {
			// Prefer the current suffix over older pages when the ID budget
			// is exhausted, independent of the number of assistant/tool rows.
			clear(*h)
			for j := len(items) - 1; j >= 0 && len(*h) < pageLimit; j-- {
				if turn := items[j].Submission(); turn != "" {
					(*h)[turn] = true
				}
			}
			return
		}
		(*h)[id] = true
	}
}

// The queue, run and canonical input arrive in separate updates. Keep the
// last preview, without command authority, only while the host identifies
// that same input as being claimed. A removed or cancelled item must vanish.
func bridgeClaimedInputs(items, previous []Message, view wire.Object) []Message {
	start := len(previous)
	for start > 0 {
		m := &previous[start-1]
		if !m.User || m.Turn == "" || m.ID != m.Turn+"/queued" {
			break
		}
		start--
	}
	if start == len(previous) {
		return items
	}
	pending := make(map[string]bool)
	for i := start; i < len(previous); i++ {
		pending[previous[i].Turn] = true
	}
	for i := range items {
		delete(pending, items[i].Submission())
	}
	if len(pending) == 0 {
		return items
	}
	guidance := object(view, "guidance")
	claiming := make(map[string]bool)
	for _, run := range wire.Objects(object(object(view, "snapshot"), "page"), "runs") {
		id := wire.String(run, "turn")
		if !pending[id] {
			continue
		}
		switch run["status"] {
		case "running", "stopping":
			claiming[id] = true
		case "completed":
			claiming[id] = wire.String(run, "joined") != "" && guidance[id] == "pending"
		}
	}
	var handoff []Message
	for _, m := range previous[start:] {
		if claiming[m.Turn] {
			m.Queued, m.QueueItem = true, nil
			handoff = append(handoff, m)
		}
	}
	if len(handoff) == 0 {
		return items
	}
	// Claimed work precedes the remaining queue, never the prior reply.
	at := len(items)
	for at > 0 && items[at-1].Queued {
		at--
	}
	return slices.Insert(items, at, handoff...)
}
