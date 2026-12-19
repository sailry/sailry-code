package mobile

import (
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestCapsuleBackAndKeyboardDismissal(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.items = []inbox.Message{{ID: "q/queued", Turn: "q", User: true, Queued: true, Text: "next", QueueItem: wire.Object{"revision": 1}}}
	a.changed()
	v.Frame()
	tap(t, v, "Expand")
	a.back()
	v.Frame()
	if a.thread != th || th.statusPanel != "" || !v.HasText("Expand") {
		t.Fatal("back left conversation", v.Texts())
	}
	tap(t, v, "Expand")
	testResize(v, 320, 568)
	v.SetInsets(48, 0, 335, 0)
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("keyboard left hidden panel")
	}
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	if !v.HasText("Expand") || v.HasText("Collapse") {
		t.Fatal("panel reopened", v.Texts())
	}
	tap(t, v, "Back")
	if a.thread != nil {
		t.Fatal("back did not leave chat")
	}
}

func TestQueueShowsEarlierProblem(t *testing.T) {
	for _, state := range []inbox.Delivery{inbox.NotSent, inbox.Unconfirmed, inbox.VerifyOnHost} {
		items := []inbox.Outgoing{{ID: 1, State: state}, {ID: 2, State: inbox.Waiting}}
		if p := queueProblem(items); p == nil || p.ID != 1 {
			t.Fatal("hidden problem", state)
		}
	}
}

func TestDirectQueueBeforeReceiptOnlyShowsOnePreview(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	th.submitting = &inbox.Draft{Text: "same", Files: []inbox.Attachment{{Item: wire.Object{"id": "file"}}}}
	th.direct = &directEcho{}
	th.sending = true
	m := inbox.Message{ID: "next/queued", Turn: "next", User: true, Queued: true, Text: "same", QueueItem: wire.Object{"request": "one", "revision": 1}}
	th.direct.prepared("different")
	th.items = []inbox.Message{m}
	if len(a.pendingMessages(th.chat)) != 1 {
		t.Fatal("duplicate text confused distinct sends")
	}
	th.direct.prepared("one")
	a.changed()
	v.Frame()
	if len(a.pendingMessages(th.chat)) != 0 || !v.HasText("same") {
		t.Fatal("queue duplicated local message", v.Texts())
	}
	m.ID, m.Queued, m.QueueItem = "next/input/0/0", false, nil
	th.applyTimeline(inbox.Timeline{Connected: true, Items: []inbox.Message{m}})
	a.changed()
	v.Frame()
	if len(a.pendingMessages(th.chat)) != 0 || v.HasText("Expand") || !v.HasText("same") {
		t.Fatal("claimed queue duplicated local message", v.Texts())
	}
}
