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
	tap(t, v, "Queue 1")
	if th.statusPanel != "queue" || !v.HasText("next") {
		t.Fatal("queue did not open", v.Texts())
	}
	a.back()
	v.Frame()
	if a.thread != th || th.statusPanel != "" || !v.HasText("Queue 1") || v.HasText("next") {
		t.Fatal("back left conversation", v.Texts())
	}
	tap(t, v, "Queue 1")
	if th.statusPanel != "queue" || !v.HasText("next") {
		t.Fatal("queue did not open", v.Texts())
	}
	testResize(v, 320, 568)
	v.SetInsets(48, 0, 335, 0)
	v.Frame()
	if th.statusPanel != "" {
		t.Fatal("keyboard left hidden panel")
	}
	v.SetInsets(48, 0, 34, 0)
	v.Frame()
	if th.statusPanel != "" || !v.HasText("Queue 1") || v.HasText("next") {
		t.Fatal("panel reopened", v.Texts())
	}
	tap(t, v, "Back")
	if a.thread != nil {
		t.Fatal("back did not leave chat")
	}
}

func TestQueueShowsEarlierProblem(t *testing.T) {
	for _, tc := range []struct {
		state  inbox.Delivery
		action string
	}{
		{inbox.NotSent, "Edit and retry"},
		{inbox.Unconfirmed, "Check status"},
		{inbox.VerifyOnHost, "Dismiss"},
	} {
		t.Run(string(tc.state), func(t *testing.T) {
			a, v := threadTester(t, 4)
			testResize(v, 320, 640)
			a.overview.Connected = true
			a.thread.admitted = []inbox.Outgoing{
				{ID: 1, Text: "Earlier", State: tc.state},
				{ID: 2, Text: "Later", State: inbox.Waiting},
			}
			a.changed()
			v.Frame()
			if v.HasText("Earlier") || v.HasText("Later") || v.HasText(tc.action) || v.HasText(deliveryLabel(tc.state)) {
				t.Fatal("collapsed queue exposed a message or action", v.Texts())
			}
			tap(t, v, "Queue 2")
			first, f := v.Find("Earlier")
			second, s := v.Find("Later")
			action, ok := v.Find(tc.action)
			if !f || !s || !ok || first.W <= 0 || first.H > 26 || action.X+action.W > 320 || !v.HasText(deliveryLabel(tc.state)) || !v.HasText("Edit") || first.Y >= second.Y || action.Y >= first.Y+first.H || action.Y+action.H <= first.Y {
				t.Fatal("missing or misplaced recovery action", first, second, action, v.Texts())
			}
		})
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
	a.changed()
	v.Frame()
	if len(a.pendingMessages(th.chat)) != 1 || !v.HasText("Queue 2") || v.HasText("same") {
		t.Fatal("duplicate text confused distinct sends", v.Texts())
	}
	th.direct.prepared("one")
	a.changed()
	v.Frame()
	if len(a.pendingMessages(th.chat)) != 0 || !v.HasText("Queue 1") || v.HasText("same") {
		t.Fatal("queue duplicated local message", v.Texts())
	}
	tap(t, v, "Queue 1")
	if !v.HasText("same") || v.HasText("Sending") {
		t.Fatal("host queue did not replace local preview", v.Texts())
	}
	closeActionSheet(t, v, th)
	m.ID, m.Queued, m.QueueItem = "next/input/0/0", false, nil
	th.applyTimeline(inbox.Timeline{Connected: true, Items: []inbox.Message{m}})
	a.changed()
	v.Frame()
	if len(a.pendingMessages(th.chat)) != 0 || v.HasText("Queue 1") || v.HasText("Queue 0") || !v.HasText("same") {
		t.Fatal("claimed queue duplicated local message", v.Texts())
	}
}
