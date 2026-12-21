package inbox

import (
	"slices"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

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
