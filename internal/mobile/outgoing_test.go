package mobile

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/local"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

const pendingRequest = `{"id":"existing"}`

type receiptOnlyClient struct {
	submissions, queries atomic.Int32
	session              string
}

func (r *receiptOnlyClient) Prepare(context.Context, wire.Object) (string, error) {
	r.submissions.Add(1)
	return "", errors.New("unexpected submission")
}

func (r *receiptOnlyClient) Execute(context.Context, string) (wire.Object, error) {
	r.submissions.Add(1)
	return nil, errors.New("unexpected replay")
}

func (r *receiptOnlyClient) Resolve(_ context.Context, id string) (wire.Object, error) {
	if r.queries.Add(1) == 1 || id != pendingRequest {
		return nil, errors.New("lookup unavailable")
	}
	return wire.Object{"kind": "queued_turn", "data": wire.Object{"id": "admitted", "session": r.session, "revision": 1}}, nil
}

func TestOutboxEditSurvivesEmptyDraftAndReconnect(t *testing.T) {
	a, v := threadTester(t, 4)
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	ch.ID = a.thread.chat.ID
	db, err := local.Open(t.TempDir(), "work", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	repo := inbox.NewRepository(db)
	defer repo.Close()
	client := &receiptOnlyClient{session: ch.ID}
	a.outbox = repo.StartOutbox(t.Context(), client, nil)
	if !a.outbox.Enqueue(ch, "original", false) {
		t.Fatal("cannot queue original")
	}
	a.changed()
	v.Frame()
	tap(t, v, "Queue 1")
	tap(t, v, "Edit")
	a.thread.draft = ""
	a.closeThread()
	a.openThread(ch)
	if a.thread.editing != 1 || a.thread.draft != "" {
		t.Fatal("leaving with cleared text lost the reserved slot")
	}
	a.thread.draft = "revised"
	if !a.outbox.Enqueue(ch, "later", false) {
		t.Fatal("cannot queue later message")
	}
	a.address = wire.Object{"id": "work"}
	old := a.outbox
	a.disconnectDevice()
	old.Close()
	a.outbox = repo.StartOutbox(t.Context(), client, nil)
	a.restoreDrafts("work")
	if got := a.outbox.Messages(ch.ID); len(got) != 2 || got[0].State != inbox.Editing || got[0].Text != "original" || got[1].State != inbox.Waiting {
		t.Fatal("reconnect did not reclaim the original slot", got)
	}
	a.thread = &thread{composer: a.drafts[draftKey(ch)], chat: ch, cancel: func() {}}
	if a.thread.composer == nil || a.thread.editing != 1 || a.thread.draft != "revised" {
		t.Fatal("lost the in-memory edit")
	}
	a.submit("")
	if got := a.outbox.Messages(ch.ID); len(got) != 2 || got[0].ID != 1 || got[0].Text != "revised" || got[0].State != inbox.Waiting || got[1].Text != "later" || a.thread.editing != 0 || a.thread.issue != "" {
		t.Fatal("retry must replace the same slot without changing order", got)
	}
}

func TestDeliveryControlsNeverReplayAnUncertainSend(t *testing.T) {
	for _, state := range []inbox.Delivery{inbox.NotSent, inbox.Waiting, inbox.Unconfirmed} {
		t.Run(string(state), func(t *testing.T) {
			a, v := threadTester(t, 4)
			a.demo = nil
			id := a.thread.chat.ID
			client := &receiptOnlyClient{session: id}
			db, err := local.Open(t.TempDir(), "offline/receipt", make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			repo := inbox.NewRepository(db)
			defer repo.Close()
			entry := wire.Object{"ID": 1, "Session": id, "Revision": 1, "Text": "original text", "State": state}
			if state == inbox.Unconfirmed {
				entry["Request"] = pendingRequest
			}
			if err := db.Commit(t.Context(), map[string]any{local.Outbox: []wire.Object{entry}}); err != nil {
				t.Fatal(err)
			}
			updated := make(chan struct{}, 16)
			a.outbox = repo.StartOutbox(t.Context(), client, func() { updated <- struct{}{} })
			if a.outbox == nil {
				t.Fatal("missing outbox")
			}
			wait := func(state inbox.Delivery) {
				t.Helper()
				timer := time.NewTimer(3 * time.Second)
				defer timer.Stop()
				for {
					m := a.outbox.Messages(id)
					if len(m) == 1 && m[0].State == state {
						return
					}
					select {
					case <-updated:
					case <-timer.C:
						t.Fatalf("waiting for %s: %+v", state, m)
					}
				}
			}
			if state == inbox.Unconfirmed {
				a.overview.Connected = true
				a.outbox.Sync(a.overview)
				wait(inbox.Unconfirmed)
				a.thread.items = append(a.thread.items, inbox.Message{User: true, Queued: true, Turn: "admitted", Text: "original text", QueueItem: wire.Object{"request": "existing"}})
				a.changed()
				v.Frame()
				if rows := queueWithoutDuplicates(a.thread.items[a.thread.transcriptCount(a.currentChat()):], a.pendingMessages(a.currentChat())); len(rows) != 0 {
					t.Fatal("uncertain queue message rendered twice", rows)
				}
				if v.HasText("original text") || v.HasText("Check status") || v.HasText("Unconfirmed") {
					t.Fatal("collapsed queue leaked an uncertain send", v.Texts())
				}
				tap(t, v, "Queue 1")
				if !v.HasText("original text") || !v.HasText("Unconfirmed") || v.HasText("Edit and retry") || v.HasText("Edit") {
					t.Fatal("replay offered without a receipt")
				}
				tap(t, v, "Check status")
				wait(inbox.Sent)
				if client.queries.Load() != 2 || a.thread.draft != "" {
					t.Fatal("wrong request resolved or content restored")
				}
				a.thread.items = append(a.thread.items, inbox.Message{User: true, Turn: "admitted", Text: "original text"})
				if len(a.pendingMessages(a.currentChat())) != 0 {
					t.Fatal("receipt left a duplicate bubble")
				}
			} else {
				wait(state)
				title := "Edit"
				if state == inbox.NotSent {
					title = "Edit and retry"
				}
				a.thread.draft = "other draft"
				a.changed()
				v.Frame()
				if v.HasText("original text") || v.HasText(title) || v.HasText(deliveryLabel(state)) || v.HasText("Remove") {
					t.Fatal("collapsed queue leaked delivery controls", v.Texts())
				}
				tap(t, v, "Queue 1")
				if !v.HasText("original text") || v.HasText("Waiting to send") || !v.HasText(title) || state == inbox.NotSent && (!v.HasText("Send failed") || !v.HasText("Remove")) {
					t.Fatal("missing queue item or recovery controls", v.Texts())
				}
				if r, ok := v.Find(title); ok {
					testClickAt(v, r.X+r.W/2, r.Y+r.H/2)
				}
				if a.thread.draft != "other draft" || len(a.outbox.Messages(id)) != 1 {
					t.Fatal("editing overwrote another draft")
				}
				a.thread.draft = ""
				a.changed()
				v.Frame()
				tap(t, v, title)
				wait(inbox.Editing)
				if a.thread.draft != "original text" || a.thread.editing != 1 || client.queries.Load() != 0 {
					t.Fatal("failed edit did not return to draft")
				}
				if state == inbox.NotSent {
					a.thread.draft = ""
					a.changed()
					v.Frame()
					tap(t, v, "Queue 1")
					tap(t, v, "Remove")
					if len(a.outbox.Messages(id)) != 0 || a.thread.editing != 0 {
						t.Fatal("could not explicitly release the reserved slot")
					}
				} else {
					ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
					if err != nil {
						t.Fatal(err)
					}
					ch.ID = id
					a.overview.Chats = []inbox.Chat{ch}
					a.thread.draft = "revised"
					a.submit("")
					if got := a.outbox.Messages(id); len(got) != 1 || got[0].ID != 1 || got[0].Text != "revised" || got[0].State != inbox.Waiting || a.thread.editing != 0 || a.thread.draft != "" {
						t.Fatal("edit did not replace the pending text", got)
					}
				}
			}
			if client.submissions.Load() != 0 {
				t.Fatal("message was submitted again")
			}
		})
	}
}
