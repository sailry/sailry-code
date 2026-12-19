package inbox

import (
	"context"
	"fmt"
	"testing"
)

func TestOutboxEditHoldsOrderUntilRetryOrDiscard(t *testing.T) {
	for _, retry := range []bool{true, false} {
		t.Run(fmt.Sprint("retry=", retry), func(t *testing.T) {
			r := openRepo(t, t.TempDir())
			node := newSlowNode()
			q := r.StartOutbox(t.Context(), node, nil)
			defer q.Close()
			ch := Chat{ID: "one", revision: 2}
			q.Enqueue(ch, "original", false)
			ch.revision++
			q.Enqueue(ch, "later", false)
			q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
			eventually(t, func() bool { return q.Messages(ch.ID)[0].State == NotSent })
			if !q.Edit(1) || q.Edit(1) || q.Retry(1, Chat{ID: "other", revision: 3}, "wrong chat", false) || q.Retry(1, ch, " ", false) {
				t.Fatal("invalid edit transition")
			}
			if items := q.Messages(ch.ID); len(items) != 2 || items[0].State != Editing || items[1].State != Waiting {
				t.Fatal("lost original position", items)
			}
			if _, _, ok := q.claim(); ok {
				t.Fatal("later message overtook an edit")
			}
			want := []string{"later"}
			if retry {
				if !q.Retry(1, ch, "revised", true) {
					t.Fatal("could not retry on the reviewed revision")
				}
				want = []string{"revised", "later"}
			} else if !q.Discard(1) {
				t.Fatal("cannot release original position")
			}
			if q.Retry(1, ch, "stale", false) {
				t.Fatal("stale retry became a new submission")
			}
			eventually(t, func() bool { return int(node.count.Load()) == len(want) })
			for _, text := range want {
				msg := object(object(<-node.commands, "data"), "message")
				if msg["text"] != text || text == "revised" && msg["long_task"] != true {
					t.Fatal("wrong order or settings", msg)
				}
			}
		})
	}
}

func TestOutboxColdEditRestoresUnsentOriginal(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	ch := Chat{ID: "one", revision: 3}
	q.Enqueue(ch, "original", false)
	q.Enqueue(ch, "later", false)
	if !q.Edit(1) {
		t.Fatal("cannot edit offline")
	}
	q.Close()
	q = r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	if got := q.Messages(ch.ID); len(got) != 2 || got[0].State != NotSent || got[0].Text != "original" || got[1].State != Waiting || !q.Discard(1) {
		t.Fatal("cold edit was lost or submitted", got)
	}
	eventually(t, func() bool { return node.count.Load() == 1 })
	if object(object(<-node.commands, "data"), "message")["text"] != "later" {
		t.Fatal("submitted an unreviewed edit")
	}
}

const preparedRecovery = `{"id":"original-id","command":{"data":{"id":"other"}}}`

type recoveryNode struct{ *delayedNode }

func (n recoveryNode) Prepare(_ context.Context, cmd record) (string, error) {
	n.commands <- cmd
	if len(n.commands) == 1 {
		return preparedRecovery, nil
	}
	return `{"id":"later-id"}`, nil
}

func (n recoveryNode) Resolve(_ context.Context, request string) (record, error) {
	if n.resolved.Add(1) == 1 || request != preparedRecovery {
		return nil, context.DeadlineExceeded
	}
	return successfulTurn("turn-1"), nil
}

func TestOutboxQueueMatchChecksOriginalOnceWithoutReplay(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(fmt.Sprint("early=", early), func(t *testing.T) {
			r := openRepo(t, t.TempDir())
			node := recoveryNode{&delayedNode{newSlowNode(), make(chan error, 2)}}
			q := r.StartOutbox(t.Context(), node, nil)
			defer q.Close()
			ch := Chat{ID: "one", revision: 3}
			q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
			q.Enqueue(ch, "same", false)
			q.Enqueue(ch, "same", false)
			eventually(t, func() bool { return node.count.Load() == 1 })
			m := Message{User: true, Queued: true, Text: "same", Turn: "turn-1", QueueItem: record{"request": "other"}}
			q.Observe(ch.ID, []Message{m})
			m.QueueItem["request"] = "original-id"
			q.Observe("other", []Message{m})
			if early {
				q.Observe(ch.ID, []Message{m})
			}
			node.result <- context.DeadlineExceeded
			if !early {
				eventually(t, func() bool { return q.Messages(ch.ID)[0].State == Unconfirmed })
				if node.resolved.Load() != 0 {
					t.Fatal("checked an unrelated queue item")
				}
				q.Observe(ch.ID, []Message{m})
			}
			eventually(t, func() bool { return node.resolved.Load() == 1 && q.Messages(ch.ID)[0].State == Unconfirmed })
			q.Observe(ch.ID, []Message{m})
			if got := q.Messages(ch.ID); len(got) != 2 || got[0].State != Unconfirmed || got[1].State != Waiting || q.Edit(1) || q.Discard(1) || node.count.Load() != 1 {
				t.Fatal("polled again, unlocked or replayed an uncertain send", got)
			}
			q.Check(1)
			eventually(t, func() bool { return node.count.Load() == 2 })
			node.result <- nil
			eventually(t, func() bool {
				items := q.Messages(ch.ID)
				return len(items) == 1 && items[0].ID == 2 && items[0].State == Sent
			})
			if node.resolved.Load() != 2 || len(node.commands) != 2 || <-node.started != preparedRecovery || <-node.started != `{"id":"later-id"}` {
				t.Fatal("incorrect request used for recovery")
			}
		})
	}
}
