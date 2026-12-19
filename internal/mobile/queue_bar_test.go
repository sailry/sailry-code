package mobile

import (
	"context"
	"strconv"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type receiptClient struct{ wire.Client }

func (receiptClient) Resolve(_ context.Context, id string) (wire.Object, error) {
	return wire.Object{"kind": "queued_turn", "data": wire.Object{"session": "one", "id": id, "revision": 1}}, nil
}

func TestQueueBarKeepsPreviewUntilTranscript(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	ch, err := inbox.Check(t.Context(), receiptClient{}, inbox.Chat{ID: "one"}, "turn")
	if err != nil {
		t.Fatal(err)
	}
	th.chat = ch
	const text = "A delayed message"
	draft := inbox.Draft{Text: text}
	th.submitting, th.sending = &draft, true
	th.items = nil
	a.changed()
	var y float32
	check := func(phase string) {
		t.Helper()
		v.Frame()
		n := 0
		for _, s := range v.Texts() {
			if s == text {
				n++
			}
		}
		r, ok := v.Find(text)
		if !ok || n != 1 || phase != "started" && y != 0 && y != r.Y {
			t.Fatalf("%s: missing, duplicated or displaced preview: %v %v", phase, r, v.Texts())
		}
		y = r.Y
	}
	check("sending")
	th.submitting, th.sending = nil, false
	th.rememberSubmission(ch, draft)
	a.changed()
	check("receipt")
	m := inbox.Message{ID: "turn/queued", User: true, Text: text, Queued: true, Turn: "turn", QueueItem: wire.Object{"revision": 1}}
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	a.changed()
	check("queued")
	if len(th.admitted) != 0 || !v.HasText("Queued") {
		t.Fatal("handoff failed", v.Texts())
	}
	cached := m
	cached.Queued, cached.QueueItem = false, nil
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{cached}})
	a.changed()
	check("cached")
	if v.HasText("Manage queued message") || th.transcriptCount(ch) != 0 {
		t.Fatal("offline queue restored an action or jumped to transcript")
	}
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	th.rememberSubmission(ch, draft)
	if len(th.admitted) != 0 {
		t.Fatal("late receipt duplicated the queue")
	}
	m.ID, m.Queued, m.QueueItem = "turn/input/0/0", false, nil
	th.applyTimeline(inbox.Timeline{Items: []inbox.Message{m}, Connected: true})
	a.changed()
	check("started")
	if v.HasText("Queued") || v.HasText("Expand") {
		t.Fatal("queue did not clear")
	}
}

func TestFirstLivePageKeepsReaderOnSharedTranscript(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.opening = true
	th.items = nil
	for i := range 130 {
		id := strconv.Itoa(i)
		th.items = append(th.items, inbox.Message{ID: id, Turn: id, Text: id, User: true})
	}
	a.changed()
	v.Frame()
	th.scroll.ScrollTo(50, testStart)
	v.Frame()
	v.Frame()
	if th.scroll.AtEnd() {
		t.Fatal("test did not leave the bottom")
	}
	th.applyTimeline(inbox.Timeline{Items: th.items, Connected: true})
	a.changed()
	v.Frame()
	v.Frame()
	if th.scroll.AtEnd() {
		t.Fatal("the first live frame pulled the reader to the bottom")
	}
}

func TestQueueBarFollowsHostOrderAndStaysAboveKeyboard(t *testing.T) {
	a, v := threadTester(t, 1)
	th := a.thread
	before := len(th.items)
	for _, text := range []string{"First note", "Second note"} {
		th.items = append(th.items, inbox.Message{ID: text, Turn: text, User: true, Queued: true, Text: text, QueueItem: wire.Object{"revision": 1}})
	}
	a.changed()
	v.Frame()
	if !v.HasText("Second note") || v.HasText("First note") || th.transcriptCount(th.chat) != before {
		t.Fatal("collapsed preview must only show the latest message", v.Texts())
	}
	tap(t, v, "Expand")
	first, ok := v.Find("First note")
	second, found := v.Find("Second note")
	if !ok || !found || first.Y >= second.Y {
		t.Fatal("missing or reordered queue", first, second, v.Texts())
	}
	tap(t, v, "Manage queued message")
	if th.menu != "queue" || th.statusPanel != "" {
		t.Fatal("queue management stacked two sheets", v.Texts())
	}
	closeActionSheet(t, v, th)
	testResize(v, 320, 620)
	v.SetInsets(48, 0, 276, 0)
	v.Frame()
	preview, ok := v.Find("Second note")
	input, found := v.Find("Queue a message")
	if !ok || !found || preview.Y+preview.H > input.Y || input.Y+input.H > 344 {
		t.Fatal("queue or input covered", preview, input, v.Texts())
	}
	th.items = th.items[:before]
	a.changed()
	v.Frame()
	if v.HasText("Second note") || v.HasText("Manage queued message") || th.statusPanel != "" {
		t.Fatal("stale queue", v.Texts())
	}
}

func TestChecklistStaysOpenAcrossLiveSnapshotAndKeyboard(t *testing.T) {
	th := &thread{}
	m := inbox.Message{ID: "task/status", Turn: "task", Steps: []inbox.Step{
		{Description: "Inspect", State: "completed"}, {Description: "Verify", State: "in_progress"},
	}, Completed: 1}
	v, publish := checklistTester(t, th, &m)
	var y float32
	for i, h := range []int{700, 700, 320, 700} {
		m.Running = i == 1 || i == 2
		if i == 2 {
			m.ID = "task/row/0/0"
		}
		if i == 3 {
			m.Steps[1].State, m.Completed = "completed", 2
		}
		publish()
		testResize(v, 390, h)
		v.Frame()
		r, ok := v.Find("Verify")
		if !ok || !v.HasText("Inspect") || i > 0 && y != r.Y {
			t.Fatalf("checklist moved or folded at step %d: %v %v", i, r, v.Texts())
		}
		y = r.Y
	}
}
