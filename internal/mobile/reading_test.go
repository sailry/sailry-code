package mobile

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type readingClient struct {
	wire.Client
	frame wire.Object
	read  chan wire.Object
}

func (s *readingClient) Watch(_ context.Context, _ wire.Object, apply func(wire.Object)) error {
	apply(s.frame)
	return nil
}

func (s *readingClient) Command(ctx context.Context, cmd wire.Object) (wire.Object, error) {
	if cmd["kind"] == "set_session_read" {
		s.read <- cmd
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, nil
}

func readingHistory() []inbox.Message {
	var items []inbox.Message
	for i := range 130 {
		id := fmt.Sprintf("row-%03d", i)
		items = append(items, inbox.Message{ID: id, Turn: id, User: true, Text: id})
	}
	return items
}

func TestReaderSurvivesChangingTailAndCanJumpToReply(t *testing.T) {
	for _, queued := range []bool{true, false} {
		a, v := threadTester(t, 2)
		th := a.thread
		th.opening = true
		base := readingHistory()
		last := inbox.Message{Turn: "turn", ID: "turn/status"}
		if queued {
			last.ID, last.User, last.Text = "turn/queued", true, "queued"
		}
		th.items = append(base, last)
		a.changed()
		v.Frame()
		th.scroll.ScrollTo(50, testStart)
		v.Frame()
		v.Frame()
		before, ok := v.Find("row-050")
		if !ok || !v.HasText("Go to latest") {
			t.Fatal("no return control while reading", v.Texts())
		}
		th.applyTimeline(inbox.Timeline{Items: append(base[:len(base):len(base)], inbox.Message{ID: "turn/row/0/0", Text: "new reply", Turn: "turn"}), Connected: true})
		a.changed()
		v.Frame()
		v.Advance(300 * time.Millisecond)
		after, ok := v.Find("row-050")
		if !ok || before.Y != after.Y || th.scroll.AtEnd() {
			t.Fatalf("queued %t: %v moved to %v", queued, before, after)
		}
		tap(t, v, "New messages")
		v.Advance(400 * time.Millisecond)
		if !th.scroll.AtEnd() || !v.HasText("new reply") || v.HasText("New messages") {
			t.Fatal("jump failed", v.Texts())
		}
	}
}

func TestReaderKeepsAnchorAcrossChatSettings(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	history := readingHistory()
	th.applyTimeline(inbox.Timeline{Items: history[20:], Connected: true})
	a.changed()
	v.Frame()
	th.scroll.ScrollTo(50, testStart)
	v.Frame()
	testScroll(v, 150, 400, 0, 23)
	v.Advance(400 * time.Millisecond)
	before, ok := v.Find("row-071")
	if !ok || th.scroll.AtEnd() {
		t.Fatal("reader did not reach the middle of the transcript", v.Texts())
	}
	tap(t, v, "Chat settings")
	// History can arrive while the native list is not mounted. Both the key
	// and the partial offset inside its row must survive the return.
	th.applyTimeline(inbox.Timeline{Items: history, Connected: true})
	a.changed()
	tap(t, v, "Back")
	after, ok := v.Find("row-071")
	if !ok || before.Y != after.Y || th.scroll.AtEnd() {
		t.Fatalf("return shifted the reading position: %v -> %v", before, after)
	}
}

func TestReadWaitsForMatchingReplyAtBottom(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	id := th.chat.ID
	spy := &readingClient{read: make(chan wire.Object, 1)}
	data := wire.Object{"id": id, "activity": wire.Object{"run": wire.Object{"turn": "latest", "status": "completed"}, "attention": wire.Object{"unread": true, "revision": int64(12)}}}
	spy.frame = wire.Object{"connected": true, "snapshot": wire.Object{"sessions": []wire.Object{data}}}
	var directory inbox.Overview
	if err := inbox.Watch(t.Context(), spy, func(o inbox.Overview) {
		if o.Connected {
			directory = o
		}
	}); err != nil || len(directory.Chats) != 1 {
		t.Fatal(err, directory)
	}
	a.client = spy
	th.applyTimeline(inbox.Timeline{Items: readingHistory(), Connected: true})
	a.changed()
	v.Frame()
	v.Frame()
	a.applyOverview(directory)
	a.changed()
	v.Frame()
	v.Advance(300 * time.Millisecond)
	if th.reading || th.position.seen != 0 {
		t.Fatal("directory alone marked old text read")
	}
	th.scroll.ScrollTo(50, testStart)
	v.Frame()
	v.Frame()
	spy.frame = wire.Object{"connected": true, "timeline": []any{"latest"}, "snapshot": wire.Object{"page": wire.Object{"session": id, "runs": []wire.Object{{"turn": "latest", "status": "completed"}}}}, "segments": wire.Object{"latest": []wire.Object{{"rows": []wire.Object{{"part": wire.Object{"kind": "text", "data": "New reply"}}}}}}}
	if err := inbox.Follow(t.Context(), spy, th.chat, func(tl inbox.Timeline) {
		tl.Items = append(readingHistory(), tl.Items...)
		th.applyTimeline(tl)
		a.changed()
	}); err != nil {
		t.Fatal(err)
	}
	v.Frame()
	v.Advance(300 * time.Millisecond)
	if th.reading || th.position.seen != 0 {
		t.Fatal("unread reply below viewport marked read")
	}
	tap(t, v, "New messages")
	v.Frame()
	v.Advance(300 * time.Millisecond)
	v.Advance(300 * time.Millisecond)
	if !v.HasText("New reply") || th.position.seen != 12 {
		t.Fatalf("reply not confirmed at end: %+v %v", th.position, v.Texts())
	}
	select {
	case cmd := <-spy.read:
		body, _ := cmd["data"].(wire.Object)
		if body["session"] != id || body["expected_revision"] != int64(12) {
			t.Fatal(cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("no read command")
	}
	th.cancel()
}

type historyRequests chan struct{}

func (r historyRequests) LoadOlder(ctx context.Context) error {
	select {
	case r <- struct{}{}:
	case <-ctx.Done():
	}
	return nil
}

func TestScrollPreloadsHistoryWithoutMovingReader(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	items := readingHistory()
	requests := make(historyRequests, 8)
	page := inbox.Timeline{Items: items[60:], Connected: true, Older: true, Observer: requests}
	publish := func() {
		th.applyTimeline(page)
		a.changed()
		v.Advance(200 * time.Millisecond)
	}
	waitRequest := func() {
		t.Helper()
		select {
		case <-requests:
		case <-time.After(time.Second):
			t.Fatalf("missing preload at offset %v, loading=%t", th.scroll.place.Y(), th.loading)
		}
	}
	publish()
	list := th.scroll.list
	th.scroll.ScrollTo(32, testStart)
	v.Advance(200 * time.Millisecond)
	if th.loading || len(requests) != 0 {
		t.Fatal("history loaded away from the top")
	}
	th.scroll.ScrollTo(4, testStart)
	v.Advance(200 * time.Millisecond)
	waitRequest()
	testScroll(v, 150, 400, 0, -18)
	v.Advance(200 * time.Millisecond)
	if _, ok := v.Find("row-064"); !ok || th.scroll.place.Y() <= 0 {
		t.Fatal("did not preload before reaching the top", v.Texts())
	}
	// A live update may precede the observer's loading acknowledgement.
	publish()
	testScroll(v, 150, 400, 0, -12)
	v.Advance(200 * time.Millisecond)
	if th.loading || len(requests) != 0 {
		t.Fatal("requested the same page twice")
	}
	before, ok := v.Find("row-064")
	page.Items = items[30:]
	publish()
	if after, found := v.Find("row-064"); !ok || !found || before.Y != after.Y || th.scroll.list != list {
		t.Fatalf("prepend shifted reader: %v -> %v", before, after)
	}
	th.scroll.ScrollTo(0, testStart)
	v.Advance(200 * time.Millisecond)
	waitRequest()
	if v.HasText("Load earlier messages") || !v.HasText("row-030") {
		t.Fatal("unexpected history header", v.Texts())
	}
	page.Items, page.Older = items, false
	publish()
	th.scroll.ScrollTo(0, testStart)
	v.Advance(time.Second)
	if th.loading || len(requests) != 0 || !v.HasText("row-000") {
		t.Fatal("did not stop at the oldest message", v.Texts())
	}
	checkAppBindings(t, v)
}

func TestHistoryPreloadOnTouchAndManualRetry(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	requests := make(historyRequests, 4)
	page := inbox.Timeline{Items: readingHistory(), Connected: true, Older: true, Observer: requests}
	th.applyTimeline(page)
	a.changed()
	v.Frame()
	th.scroll.ScrollTo(20, testStart)
	v.Advance(300 * time.Millisecond)
	for range 10 {
		testFingerDown(v, 160, 210)
		for y := float32(230); y <= 430; y += 20 {
			testFingerMove(v, 160, y)
			v.Advance(30 * time.Millisecond)
		}
		testFingerUp(v, 160, 430)
		v.Advance(100 * time.Millisecond)
		if th.loading {
			break
		}
	}
	if !th.loading || th.scroll.place.Y() <= 0 {
		t.Fatalf("expected a touch preload before the top, offset %v", th.scroll.place.Y())
	}
	page.Failed = true
	th.applyTimeline(page)
	a.changed()
	th.scroll.ScrollTo(0, testStart)
	v.Advance(time.Second)
	if th.loading || !th.olderError {
		t.Fatal("failed request retried automatically")
	}
	a.loadHistory()
	if !th.loading || th.olderError {
		t.Fatal("manual retry did not start")
	}
	checkAppBindings(t, v)
}
