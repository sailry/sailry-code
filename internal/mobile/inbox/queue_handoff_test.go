package inbox

import (
	"context"
	"strconv"
	"testing"
)

func TestQueueHandoffKeepsReceiptEvidence(t *testing.T) {
	for _, phase := range []string{"early queue", "early transcript", "long transcript", "joined", "recent", "coalesced"} {
		t.Run(phase, func(t *testing.T) {
			p := Outgoing{ID: 1, Session: "one", State: Sending, Text: "same", requestID: "req"}
			q := &Outbox{items: []envelope{{Outgoing: p, Request: `{"id":"req"}`}, {Outgoing: Outgoing{ID: 2, Session: "one", State: Waiting, Text: "same"}}}}
			ack := func() { q.finish(envelope{Outgoing: p}, Sent, "b", 1) }
			input := Message{ID: "b/input/0/0", User: true, Turn: "b", Text: "same"}
			switch phase {
			case "early queue", "early transcript":
				if phase == "early queue" {
					input.Queued, input.QueueItem = true, record{"request": "req"}
				}
				q.Observe("one", []Message{input})
				q.Observe("one", []Message{{User: true, Turn: "new", Text: "same"}})
				ack()
			case "long transcript":
				ack()
				q.Observe("one", append([]Message{input}, make([]Message, pageLimit)...))
			case "joined":
				ack()
				v := recentPage("one", "a")
				v["segments"] = record{"a": []record{{"inputs": []record{{"turn": "b", "message": record{"text": "same"}}}}}}
				got := transcriptMessages(v)
				if len(got) != 1 || got[0].Turn != "a" || (Outgoing{Turn: "a"}).Matches(got[0]) {
					t.Fatalf("joined input misidentified as owner: %+v", got)
				}
				q.Observe("one", got)
			case "coalesced":
				r := NewRepository(nil)
				r.outbox = q
				first := recentPage("one", "a")
				object(object(first, "snapshot"), "page")["queue"] = record{"items": []record{{"kind": "task", "turn": "b", "request": "req", "preview": "same"}}}
				client := &script{views: []record{first, recentPage("one", "b")}}
				var latest Timeline
				if err := r.Follow(t.Context(), client, Chat{ID: "one"}, func(v Timeline) { latest = v }); err != nil {
					t.Fatal(err)
				}
				if len(latest.Items) != 1 || !q.Messages("one")[0].Matches(latest.Items[0]) {
					t.Fatal("coalescing the queue frame duplicated a pending send")
				}
				ack()
			case "recent":
				ack()
				r := NewRepository(nil)
				r.outbox = q
				r.warmPage(t.Context(), handoffPage{recentPage("other", "b")}, "one")
				if len(q.Messages("one")) != 2 {
					t.Fatal("another session consumed the receipt")
				}
				r.warmPage(t.Context(), handoffPage{recentPage("one", "b")}, "one")
			}
			if got := q.Messages("one"); len(got) != 1 || got[0].ID != 2 || got[0].State != Waiting {
				t.Fatalf("old echo reappeared or repeated message lost: %+v", got)
			}
		})
	}
}

func TestSkippedInputsFullPage(t *testing.T) {
	var skipped SkippedInputs
	page := make([]Message, pageLimit)
	for i := range page {
		page[i] = Message{User: true, Turn: strconv.Itoa(i)}
	}
	skipped.Observe(page)
	queued := Message{User: true, Queued: true, Turn: "new", Text: "private", QueueItem: record{"request": "req", "preview": "private"}}
	skipped.Observe(append(page, queued))
	skipped.Observe(append(page, Message{User: true, Turn: "run", InputTurn: "new"}))
	skipped.Observe(page)
	var matches int
	for _, m := range skipped.Messages() {
		if m.Text != "" || m.Turn == "run" || len(m.QueueItem) > 1 {
			t.Fatal("retained payload or execution identity")
		}
		if m.Submission() == "new" && m.Queued && m.QueueItem["request"] == "req" {
			matches++
		}
	}
	if matches != 1 {
		t.Fatal("a full transcript displaced the skipped queue request", matches)
	}
}

func TestOutboxWaitsForDispatchedTimeline(t *testing.T) {
	for _, queued := range []bool{true, false} {
		p := Outgoing{ID: 1, Session: "one", State: Sending, Text: "same", requestID: "req"}
		q := &Outbox{items: []envelope{{Outgoing: p, Request: `{"id":"req"}`}}}
		r := NewRepository(nil)
		r.outbox = q
		first := recentPage("one", "b")
		if queued {
			first = recentPage("one", "a")
			object(object(first, "snapshot"), "page")["queue"] = record{"items": []record{{"kind": "task", "turn": "b", "request": "req", "preview": "same"}}}
		}
		var skipped SkippedInputs
		if err := r.Stream(t.Context(), &script{views: []record{first}}, Chat{ID: "one"}, func(v Timeline) {
			skipped.Observe(v.Items)
		}); err != nil {
			t.Fatal(err)
		}
		q.finish(envelope{Outgoing: p}, Sent, "b", 1)
		if got := q.Messages("one"); len(got) != 1 || got[0].State != Sent {
			t.Fatal("receipt removed a local echo before the UI dispatch", got)
		}
		q.Observe("one", skipped.Messages())
		if got := q.Messages("one"); len(got) != 0 {
			t.Fatal("dispatched evidence did not settle the receipt", got)
		}
	}
}

func TestQueueClaimBeforeCanonicalInput(t *testing.T) {
	for _, status := range []string{"running", "joined", "cancelled", "removed"} {
		t.Run(status, func(t *testing.T) {
			r := NewRepository(nil)
			start := recentPage("one", "a")
			page := object(object(start, "snapshot"), "page")
			page["queue"] = record{"items": []record{{"kind": "task", "turn": "b", "preview": "next", "revision": 3}}}
			mid := recentPage("one", "a")
			page = object(object(mid, "snapshot"), "page")
			run := record{"turn": "b", "kind": "task", "status": status}
			if status == "joined" {
				run["joined"], run["status"] = "a", "completed"
				mid["guidance"] = record{"b": "pending"}
			}
			if status != "removed" {
				page["runs"] = append(page["runs"].([]record), run)
			}
			end := recentPage("one", "a")
			if status == "running" {
				end["timeline"] = []any{"a", "b"}
				p := object(object(end, "snapshot"), "page")
				p["runs"] = append(p["runs"].([]record), record{"turn": "b", "status": "completed"})
				object(end, "segments")["b"] = []record{{"inputs": []record{{"turn": "b", "message": record{"text": "next"}}}}}
			} else if status == "joined" {
				end["segments"] = record{"a": []record{{"inputs": []record{{"turn": "a", "message": record{"text": "body a"}}, {"turn": "b", "message": record{"text": "next"}}}}}}
			}
			var frames []Timeline
			client := &script{views: []record{start, mid, end}}
			if err := r.Follow(t.Context(), client, Chat{ID: "one"}, func(v Timeline) { frames = append(frames, v) }); err != nil {
				t.Fatal(err)
			}
			if len(frames) != 3 || len(frames[0].Items) != 2 || !frames[0].Items[1].Queued {
				t.Fatal(frames)
			}
			if status == "cancelled" || status == "removed" {
				if len(frames[1].Items) != 1 || len(frames[2].Items) != 1 {
					t.Fatal("restored a withdrawn message", frames)
				}
				return
			}
			for i, f := range frames[1:] {
				if len(f.Items) != 2 || f.Items[1].Text != "next" || f.Items[1].QueueItem != nil || f.Items[1].Queued != (i == 0) {
					t.Fatalf("lost the input, restored an action or duplicated a claimed row at step %d: %+v", i, f.Items)
				}
			}
		})
	}
}

type handoffPage struct{ view record }

func (p handoffPage) RecentView(context.Context, string) (record, error) { return p.view, nil }
