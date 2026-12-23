package inbox

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/local"
)

type slowNode struct {
	count, resolved atomic.Int32
	started         chan string
	commands        chan record
	hold            bool
}

func (s *slowNode) Prepare(ctx context.Context, cmd record) (string, error) {
	s.commands <- cmd
	return fmt.Sprint("request-", len(s.commands)), nil
}
func (s *slowNode) Execute(ctx context.Context, id string) (record, error) {
	i := s.count.Add(1)
	s.started <- id
	if s.hold {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return successfulTurn(fmt.Sprint("turn-", i)), nil
}

func (s *slowNode) Resolve(ctx context.Context, id string) (record, error) {
	s.resolved.Add(1)
	return successfulTurn(id), nil
}

func successfulTurn(id string) record {
	return record{"kind": "queued_turn", "data": record{"session": "one", "id": id, "revision": int64(3)}}
}

func newSlowNode() *slowNode {
	return &slowNode{started: make(chan string, 60), commands: make(chan record, 60)}
}

func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	stop := time.Now().Add(4 * time.Second)
	for !condition() {
		if time.Now().After(stop) {
			t.Fatal("timed out waiting for state")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestQueuePreviewMatchesByRequestBeforeReceipt(t *testing.T) {
	const request = `{"version":1,"id":"req","command":{"data":{"id":"other"}}}`
	q := &Outbox{items: []envelope{{Outgoing: Outgoing{Session: "one", State: Sending, ID: 1, Text: "same", requestID: preparedID(request)}, Request: request}}}
	m := Message{User: true, Queued: true, Text: "same", Turn: "turn", QueueItem: record{"request": "other"}}
	p := q.Messages("one")[0]
	if p.Matches(m) {
		t.Fatal("equal text is not the same request")
	}
	m.QueueItem["request"] = "req"
	if !p.Matches(m) {
		t.Fatal("queue overtook command receipt; duplicate preview")
	}
	q.Observe("one", []Message{m})
	q.finish(envelope{Outgoing: p}, Sent, "turn", 1)
	if len(q.Messages("one")) != 0 {
		t.Fatal("late receipt left a duplicate local echo")
	}
}

func TestOutboxRestartBetweenAdmissionAndReply(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	node := newSlowNode()
	node.hold = true
	q := r.StartOutbox(t.Context(), node, nil)
	chat := Chat{ID: "one", revision: 3, status: "running"}
	o := Overview{Connected: true, Chats: []Chat{chat}}
	if !q.Enqueue(chat, "first", true) {
		t.Fatal("first draft")
	}
	eventually(t, func() bool {
		var items []envelope
		ok, _ := r.db.Read(t.Context(), local.Outbox, &items)
		return ok && len(items) == 1 && items[0].Request == ""
	})
	if node.count.Load() != 0 {
		t.Fatal("submitted while offline")
	}
	q.Sync(o)
	eventually(t, func() bool { return node.count.Load() == 1 })
	if !q.Enqueue(chat, "second", false) {
		t.Fatal("second draft blocked by first")
	}
	eventually(t, func() bool {
		var items []envelope
		ok, _ := r.db.Read(t.Context(), local.Outbox, &items)
		return ok && len(items) == 2 && items[0].Request == "request-1" && items[1].Text == "second"
	})
	if q.Edit(q.Messages("one")[0].ID) {
		t.Fatal("retracted an in-flight request")
	}
	q.Close()
	r.Close()
	r = openRepo(t, dir)
	node.hold = false
	q = r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	if got := q.Messages("one"); len(got) != 2 || got[0].State != Unconfirmed || got[1].State != Waiting {
		t.Fatal(got)
	}
	q.Sync(o)
	eventually(t, func() bool { got := q.Messages("one"); return len(got) == 2 && got[1].State == Sent })
	if node.count.Load() != 2 || node.resolved.Load() != 1 || len(node.commands) != 2 {
		t.Fatalf("unexpected deliveries %d / %d", node.count.Load(), node.resolved.Load())
	}
	got := q.Messages("one")
	if got[0].Turn != "request-1" || got[1].Turn != "turn-2" {
		t.Fatal("wrong acknowledgement", got)
	}
	cmd := <-node.commands
	if cmd["kind"] != "queue_turn" || object(object(cmd, "data"), "message")["long_task"] != true {
		t.Fatal("lost queue semantics")
	}
	q.Observe("one", []Message{{Turn: "turn-2", User: true}, {Turn: "request-1", User: true}})
	if len(q.Messages("one")) != 0 {
		t.Fatal("duplicate echoes")
	}
}

func TestOutboxRejectsStaleDraftAndRevokedRoute(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	chat := Chat{ID: "one", revision: 3}
	q.Enqueue(chat, "review", false)
	chat.revision++
	q.Sync(Overview{Connected: true, Chats: []Chat{chat}})
	eventually(t, func() bool { got := q.Messages("one"); return len(got) == 1 && got[0].State == NotSent })
	if !q.Edit(q.Messages("one")[0].ID) {
		t.Fatal("could not recover text")
	}
	q.Sync(Overview{})
	q.Enqueue(chat, "removed", true)
	r.revoke()
	q.Close()
	if node.count.Load() != 0 {
		t.Fatal("unsafe submission")
	}
	var saved []envelope
	if ok, err := r.db.Read(t.Context(), local.Outbox, &saved); err != nil || ok {
		t.Fatal("stale data rewritten after revoke")
	}
}

func TestOutboxRequiresConfirmedDirectory(t *testing.T) {
	r := openRepo(t, t.TempDir())
	chat := Chat{ID: "one", revision: 3}
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	if !q.Enqueue(chat, "first", false) {
		t.Fatal("enqueue failed")
	}
	snapshot := record{"sessions": []record{{"id": "one", "revision": 3}}}
	client := &script{views: []record{{"connected": true}, {"connected": true, "snapshot": record{}}, {"connected": true, "snapshot_unchanged": true}}}
	if err := r.Watch(t.Context(), client, q.Sync); err != nil {
		t.Fatal(err)
	}
	if got := q.Messages("one"); len(got) != 1 || got[0].State != Waiting || node.count.Load() != 0 {
		t.Fatal("empty transport notification removed or submitted a draft", got)
	}
	client.views = []record{{"connected": false, "snapshot": snapshot}, {"connected": true, "snapshot_unchanged": true}}
	if err := r.Watch(t.Context(), client, q.Sync); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { got := q.Messages("one"); return len(got) == 1 && got[0].State == Sent })
}

func TestOutboxBurstUsesQueuedAdmission(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	chat := Chat{ID: "one", revision: 3, status: "completed", turn: "old"}
	o := Overview{Connected: true, Chats: []Chat{chat}}
	for range 3 {
		if !q.Enqueue(chat, "same", false) {
			t.Fatal("enqueue")
		}
	}
	q.Sync(o)
	eventually(t, func() bool { got := q.Messages("one"); return len(got) == 3 && got[2].State == Sent })
	for i := range 3 {
		cmd := <-node.commands
		if i == 0 && cmd["kind"] != "submit_turn" || i > 0 && (cmd["kind"] != "queue_turn" || object(cmd, "data")["auto_start"] != true) {
			t.Fatalf("command %d used stale status: %v", i, cmd["kind"])
		}
	}
	// A delayed directory preview can carry the very same host observation.
	q.Sync(o)
	if !q.Enqueue(chat, "next", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return node.count.Load() == 4 })
	if cmd := <-node.commands; cmd["kind"] != "queue_turn" {
		t.Fatal("late preview lost the acknowledged receipt")
	}
	chat.turn = "turn-4"
	q.Sync(Overview{Connected: true, Chats: []Chat{chat}})
	if !q.Enqueue(chat, "after completion", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return node.count.Load() == 5 })
	if cmd := <-node.commands; cmd["kind"] != "submit_turn" {
		t.Fatal("ignored authoritative completion")
	}
}

type delayedNode struct {
	*slowNode
	result chan error
}

func (d *delayedNode) Execute(ctx context.Context, id string) (record, error) {
	i := d.count.Add(1)
	d.started <- id
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case err := <-d.result:
		return successfulTurn(fmt.Sprint("turn-", i)), err
	}
}

func TestOutboxReceivesTimelineBeforeReceipt(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := &delayedNode{newSlowNode(), make(chan error, 2)}
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	ch := Chat{ID: "one", revision: 3}
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	if !q.Enqueue(ch, "same", false) || !q.Enqueue(ch, "same", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return node.count.Load() == 1 })
	q.Observe("one", []Message{{User: true, Turn: "turn-1", Text: "same"}})
	ch.turn, ch.status = "turn-1", "completed"
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	node.result <- nil
	eventually(t, func() bool { return node.count.Load() == 2 })
	if items := q.Messages(ch.ID); len(items) != 1 || items[0].ID != 2 {
		t.Fatal("early timeline lost identity", items)
	}
	<-node.commands
	if cmd := <-node.commands; cmd["kind"] != "submit_turn" {
		t.Fatal("late receipt replaced completed observation")
	}
	node.result <- nil
	eventually(t, func() bool {
		items := q.Messages(ch.ID)
		return len(items) == 1 && items[0].State == Sent && items[0].Turn == "turn-2"
	})
}

func TestReconnectBeforeLostReplyOnlyResolves(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := &delayedNode{newSlowNode(), make(chan error, 1)}
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	ch := Chat{ID: "one", revision: 3}
	o := Overview{Connected: true, Chats: []Chat{ch}}
	q.Sync(o)
	if !q.Enqueue(ch, "once", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return node.count.Load() == 1 })
	q.Sync(Overview{})
	q.Sync(o)
	node.result <- context.DeadlineExceeded
	eventually(t, func() bool { items := q.Messages(ch.ID); return len(items) == 1 && items[0].State == Sent })
	if node.count.Load() != 1 || node.resolved.Load() != 1 || q.Messages(ch.ID)[0].Turn != "request-1" {
		t.Fatal("uncertain request was replayed or lost")
	}
}

func TestRepositoryOwnsOnlyOneSenderAndFlushesOnClose(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	if other := r.StartOutbox(t.Context(), node, nil); other != nil {
		other.Close()
		t.Fatal("started a second sender with the same checkpoint")
	}
	ch := Chat{ID: "one", revision: 3}
	if !q.Enqueue(ch, "save me", false) {
		t.Fatal("enqueue")
	}
	q.Sync(Overview{Connected: true})
	if len(q.Messages(ch.ID)) != 1 {
		t.Fatal("an uninitialized directory deleted a draft")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if q.Enqueue(ch, "too late", false) {
		t.Fatal("accepted after close")
	}
	q.Close()
	r = openRepo(t, dir)
	q = r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	if got := q.Messages(ch.ID); len(got) != 1 || got[0].Text != "save me" || got[0].State != Waiting {
		t.Fatal("lost offline draft on close", got)
	}
	q.Sync(Overview{Connected: true, Chats: []Chat{}})
	if len(q.Messages(ch.ID)) != 0 {
		t.Fatal("an authoritative deletion retained a draft")
	}
	r.revoke()
	if q.Enqueue(ch, "revoked", false) {
		t.Fatal("accepted after revocation")
	}
}

type delayedPreparation struct{ *slowNode }

func (d delayedPreparation) Prepare(ctx context.Context, cmd record) (string, error) {
	d.commands <- cmd
	<-ctx.Done()
	return "", ctx.Err()
}

func TestRouteSwitchBeforeExecutionResumesWaitingDraft(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	node := newSlowNode()
	ch := Chat{ID: "one", revision: 3}
	o := Overview{Connected: true, Chats: []Chat{ch}}
	q := r.StartOutbox(t.Context(), delayedPreparation{node}, nil)
	q.Sync(o)
	if !q.Enqueue(ch, "save me", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return len(node.commands) == 1 })
	q.Close()
	r.Close()
	r = openRepo(t, dir)
	q = r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	if got := q.Messages(ch.ID); len(got) != 1 || got[0].State != Waiting {
		t.Fatal("unsent draft was not resumed", got)
	}
	q.Sync(o)
	eventually(t, func() bool { return node.count.Load() == 1 })
	if node.resolved.Load() != 0 {
		t.Fatal("resolved a request that never left the phone")
	}
}

func TestConcurrentOutboxBoundAndColdDelivery(t *testing.T) {
	dir := t.TempDir()
	r := openRepo(t, dir)
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	ch := Chat{ID: "one", revision: 3}
	accepted := make(chan bool, 2*maxPending)
	for i := range cap(accepted) {
		go func() {
			accepted <- q.Enqueue(ch, fmt.Sprint("message-", i), false)
		}()
	}
	count := 0
	for range cap(accepted) {
		if <-accepted {
			count++
		}
	}
	want := q.Messages(ch.ID)
	if count != maxPending || len(want) != maxPending {
		t.Fatalf("accepted %d, retained %d", count, len(want))
	}
	q.Close()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	r = openRepo(t, dir)
	q = r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	eventually(t, func() bool {
		items := q.Messages(ch.ID)
		return len(items) == maxPending && items[len(items)-1].State == Sent
	})
	if node.count.Load() != maxPending || node.resolved.Load() != 0 {
		t.Fatal("unexpected replay or lookup after restart")
	}
	for i, m := range want {
		cmd := <-node.commands
		data := object(cmd, "data")
		if m.ID != uint64(i+1) || object(data, "message")["text"] != m.Text {
			t.Fatalf("delivery %d was out of order", i)
		}
	}
}

func TestResolvedOlderReceiptKeepsNewerRun(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := &delayedNode{newSlowNode(), make(chan error, 2)}
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	ch := Chat{ID: "one", revision: 3, status: "completed", turn: "old"}
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	if !q.Enqueue(ch, "queued then completed", false) || !q.Enqueue(ch, "next", false) {
		t.Fatal("enqueue")
	}
	eventually(t, func() bool { return node.count.Load() == 1 })
	q.Sync(Overview{})
	node.result <- context.DeadlineExceeded
	eventually(t, func() bool { return q.Messages(ch.ID)[0].State == Unconfirmed })
	ch.turn = "newer-completed"
	q.Sync(Overview{Connected: true, Chats: []Chat{ch}})
	eventually(t, func() bool { return node.count.Load() == 2 })
	<-node.commands
	if cmd := <-node.commands; cmd["kind"] != "submit_turn" {
		t.Fatal("old receipt replaced a newer directory observation")
	}
	node.result <- nil
}

func TestBotHistorySubmitsOriginalIDAndFollowsHostRotation(t *testing.T) {
	desk := func(id string, order, revision int64, archived bool) record {
		return record{"id": id, "revision": revision, "creation_order": order, "archived": archived,
			"config": record{"permission": "ask"}, "association": record{"namespace": "sailry-code", "kind": "bot_desk", "directory": "role", "id": "alice"}}
	}
	snapshot := record{"roles": []any{record{"id": "alice", "name": "Alice"}}}
	view := func(old, latest record) Overview {
		snapshot["sessions"] = []any{old, latest}
		return projectOverview(record{"connected": true, "snapshot": snapshot})
	}
	current := desk("two", 2, 1, false)
	for _, archived := range []bool{false, true} {
		o := view(desk("one", 1, 3, archived), current)
		if len(o.Chats) != 1 || o.Chats[0].ID != "two" || len(o.Archived) != 1 || o.Archived[0].ReadOnly || !o.Archived[0].BotHistory {
			t.Fatalf("wrong current or historical desk: %+v", o)
		}
	}
	o := view(desk("one", 1, 3, true), current)
	r := openRepo(t, t.TempDir())
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	q.Sync(o)
	if !q.Enqueue(o.Archived[0], "continue", false) {
		t.Fatal("cannot queue historical message")
	}
	eventually(t, func() bool { m := q.Messages("one"); return len(m) == 1 && m[0].State == Sent })
	cmd := <-node.commands
	data := object(cmd, "data")
	if cmd["kind"] != "submit_turn" || data["session"] != "one" || number(data, "expected_revision") != 3 || o.Chats[0].ID != "two" || node.count.Load() != 1 {
		t.Fatalf("history must submit once without a restore or local switch: %+v", cmd)
	}
	next := view(desk("one", 1, 4, false), desk("two", 2, 2, true))
	if len(next.Chats) != 1 || next.Chats[0].ID != "one" || next.Chats[0].BotHistory || len(next.Archived) != 1 || next.Archived[0].ID != "two" || !next.Archived[0].BotHistory {
		t.Fatalf("newer creation order overrode the host rotation: %+v", next)
	}
	delete(snapshot, "roles")
	if old := view(desk("one", 1, 3, true), current).Archived[0]; old.BotHistory || !old.ReadOnly {
		t.Fatal("removed contact became writable")
	}
}

func TestBotHistoryRetainsUnsentTextOnStaleRevision(t *testing.T) {
	r := openRepo(t, t.TempDir())
	node := newSlowNode()
	q := r.StartOutbox(t.Context(), node, nil)
	defer q.Close()
	old := Chat{ID: "one", BotID: "role:alice", BotHistory: true, revision: 3}
	if !q.Enqueue(old, "recover this text", false) {
		t.Fatal("enqueue failed")
	}
	old.revision++
	q.Sync(Overview{Connected: true, Archived: []Chat{old}})
	eventually(t, func() bool { m := q.Messages(old.ID); return len(m) == 1 && m[0].State == NotSent })
	msg := q.Messages(old.ID)[0]
	if msg.Text != "recover this text" || !q.Edit(msg.ID) || node.count.Load() != 0 {
		t.Fatal("failed send lost text or retried without a user action")
	}
}
