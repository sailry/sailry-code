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
	if r.queries.Add(1) == 1 || id != "existing" {
		return nil, errors.New("lookup unavailable")
	}
	return wire.Object{"kind": "queued_turn", "data": wire.Object{"id": "admitted", "session": r.session, "revision": 1}}, nil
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
				entry["Request"] = "existing"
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
				v.Frame()
				if v.HasText("Edit and retry") || v.HasText("Edit") {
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
				v.Frame()
				if r, ok := v.Find(title); ok {
					v.ClickAt(r.X+r.W/2, r.Y+r.H/2)
				}
				if a.thread.draft != "other draft" || len(a.outbox.Messages(id)) != 1 {
					t.Fatal("editing overwrote another draft")
				}
				a.thread.draft = ""
				v.Frame()
				tap(t, v, title)
				if a.thread.draft != "original text" || len(a.outbox.Messages(id)) != 0 || client.queries.Load() != 0 {
					t.Fatal("failed edit did not return to draft")
				}
			}
			if client.submissions.Load() != 0 {
				t.Fatal("message was submitted again")
			}
		})
	}
}
