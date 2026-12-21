package mobile

import (
	"context"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestComposerKeepsMarkedTextAcrossQueueAndKeyboardChanges(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	tap(t, v, "Queue a message")
	v.Compose("hello", 5)
	th.items = append(th.items, inbox.Message{ID: "next/queued", Turn: "next", Text: "Next", User: true, Queued: true})
	a.changed()
	testResize(v, 844, 390)
	v.SetInsets(0, 48, 188, 48)
	v.Frame()
	if !v.Focused("Queue a message") || !v.HasText("Queue 1") || v.HasText("Next") || v.HasText("Stop") || th.draft != "" {
		t.Fatal("a layout change interrupted composition", th.draft, v.Texts())
	}
	v.Type("hello")
	v.Frame()
	if th.draft != "hello" || !v.Focused("Queue a message") {
		t.Fatal("the focused editor must commit exactly once", th.draft, v.Texts())
	}
}

func TestComposerUncertainAdmissionRequiresVerification(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.openThread(a.overview.Chats[0])
	th := a.thread
	th.draft = "keep this message"
	fault := &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "original"}
	th.commandFailed(fault, true, nil)
	if th.request != "original" || th.pending != nil || !th.locked() {
		t.Fatal("an unresolved send must keep the original identity")
	}
	th.commandFailed(context.DeadlineExceeded, true, nil)
	if th.request != "original" {
		t.Fatal("a failed lookup lost the request")
	}
	fault.Released = true
	th.commandFailed(fault, true, nil)
	before := len(th.items)
	a.submit("")
	if th.pending == nil || th.pending.request != "" || th.request != "" || len(th.items) != before {
		t.Fatal("an unknown released outcome allowed a second send")
	}
	v := newTester(t, a.view, 390, 844)
	tap(t, v, "I’ve checked")
	if th.pending != nil || th.issue != "" || th.draft != "keep this message" || len(th.items) != before {
		t.Fatal("verification must only unlock the draft")
	}
	th.commandFailed(inbox.ErrMissingReceipt, true, nil)
	if th.pending == nil || th.pending.request != "" {
		t.Fatal("a malformed turn receipt was treated as an unsubmitted draft")
	}
}

func TestQueueConflictClosesStaleConfirmation(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.draft = "keep my draft"
	before := len(th.items)
	for _, code := range []protocol.ErrorCode{"conflict", "revision_conflict"} {
		th.menu, th.queueTurn, th.queueActive, th.queueRevision = "queue", "later", th.active(), "1"
		th.confirmSend = true
		th.commandFailed(&wire.CommandError{Fault: protocol.Fault{Code: code}}, false, nil)
		a.changed()
		v.Frame()
		if th.menu != "" || th.confirmSend || th.queueTurn != "" || th.queueActive != "" || th.queueRevision != "" || !v.HasText("Queue changed. Check the latest messages") {
			t.Fatalf("stale queue controls after %s: %v", code, v.Texts())
		}
		if th.pending != nil || th.draft != "keep my draft" || len(th.items) != before {
			t.Fatal("queue conflict changed the draft or transcript")
		}
	}
	th.menu, th.queueTurn = "queue", "uncertain"
	th.commandFailed(&wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "send"}, false, nil)
	if th.pending == nil || th.pending.request != "send" || th.menu != "queue" {
		t.Fatal("a missing receipt must remain queryable")
	}
}

func TestChatMutationRetainedAndReleased(t *testing.T) {
	th := &thread{composer: &composer{}, menu: "quick", cfg: &configuration{}}
	fault := &wire.CommandError{Fault: protocol.Fault{Code: "outcome_unknown"}, Request: "change"}
	done := func(wire.Object) { t.Fatal("unconfirmed change applied") }
	th.commandFailed(fault, false, done)
	if th.pending == nil || th.pending.request != "change" || th.pending.done == nil || th.request != "" {
		t.Fatal("a stop or permission change must resolve as a mutation, not a send")
	}
	fault.Released = true
	th.commandFailed(fault, false, done)
	if th.menu != "" || th.cfg != nil || th.pending == nil || th.pending.request != "" || th.pending.done != nil {
		t.Fatal("a released change must close the quick editor and drop the stale callback")
	}
	th.pending = nil
	for _, submission := range []bool{true, false} {
		fault.Released, fault.Fault.Code = false, "outcome_unknown"
		th.commandFailed(fault, submission, done)
		fault.Released, fault.Fault.Code = true, "unavailable"
		th.commandFailed(fault, submission, done)
		if th.pending != nil || th.request != "" || th.issue == "" {
			t.Fatal("a confirmed absent request should release the editor")
		}
	}
}

func TestComposerLimitsAttachmentsBeforePicking(t *testing.T) {
	th := &thread{composer: &composer{files: make([]inbox.Attachment, 8)}, menu: "attach"}
	a := &app{thread: th}
	for _, source := range []string{"photos", "camera", "files"} {
		a.pick(source)
		if th.issue != "Attach up to 8 files per message" || th.menu != "" || th.attaching || len(th.files) != 8 {
			t.Fatalf("did not stop before picking %s", source)
		}
	}
}

type admissionClient struct{ wire.Client }

func (admissionClient) Command(context.Context, wire.Object) (wire.Object, error) {
	return wire.Object{"kind": "queued_turn", "data": wire.Object{"id": "turn", "session": "chat", "revision": 1}}, nil
}

func TestDeletedMentionAllowsOfflineText(t *testing.T) {
	ch, err := inbox.Create(t.Context(), admissionClient{}, inbox.Overview{}, "", "", "hello")
	if err != nil {
		t.Fatal(err)
	}
	d := &composer{mentions: []inbox.Bot{{ID: "role:1", Name: "Alex"}}, draft: "@Alex hello"}
	a := &app{thread: &thread{composer: d}, outbox: &inbox.Outbox{}}
	if a.canQueueText(ch, "") {
		t.Fatal("an active mention would be sent as plain text")
	}
	d.draft = "hello"
	if !a.canQueueText(ch, "") {
		t.Fatal("deleting a mention should re-enable offline delivery")
	}
}
