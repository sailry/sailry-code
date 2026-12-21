package mobile

import (
	"context"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func TestDirectSendUncertainObservesUntilCheck(t *testing.T) {
	for _, queued := range []bool{false, true} {
		echo := &directEcho{}
		echo.prepared("original")
		th := &thread{composer: &composer{direct: echo, request: "retained", submitting: &inbox.Draft{Text: "same"}}}
		th.restoreSubmission()
		input := inbox.Message{User: true, Turn: "run", InputTurn: "input", Text: "same"}
		if queued {
			input = inbox.Message{User: true, Turn: "input", Queued: true, QueueItem: map[string]any{"request": "original"}}
		}
		th.applyTimeline(inbox.Timeline{Connected: true, Items: []inbox.Message{input}})
		th.applyTimeline(inbox.Timeline{Connected: true, Items: []inbox.Message{{User: true, Turn: "other", Text: "same"}}})
		if !echo.observed("input") || echo.observed("run") || echo.observed("missing") {
			t.Fatal("lost submission evidence while waiting for manual verification")
		}
		th.submitting = &inbox.Draft{Text: th.draft}
		if queued && len((&app{thread: th}).pendingMessages(inbox.Chat{ID: "one"})) != 0 {
			t.Fatal("checking an already seen request resurrected Sending")
		}
	}
}

func TestDirectSendCoalescedTimeline(t *testing.T) {
	for _, live := range []bool{false, true} {
		echo := &directEcho{}
		echo.prepared("original")
		th := &thread{composer: &composer{direct: echo, submitting: &inbox.Draft{Text: "same"}}}
		var posts []func()
		publish := latestTimeline(func(fn func()) { posts = append(posts, fn) }, func(v inbox.Timeline, prior []inbox.Message) {
			th.observeInputs(prior)
			th.applyTimeline(v)
		})
		publish(inbox.Timeline{Connected: live, Items: []inbox.Message{{User: true, Turn: "input", Queued: true, QueueItem: map[string]any{"request": "original"}}}})
		publish(inbox.Timeline{Connected: true, Items: []inbox.Message{{User: true, Turn: "run", InputTurn: "input", Text: "same"}}})
		publish(inbox.Timeline{Connected: true, Items: []inbox.Message{{User: true, Turn: "different", Text: "same"}}})
		if len(posts) != 1 || echo.observed("input") || th.timelineVersion != 0 {
			t.Fatal("observer applied a pending UI frame")
		}
		posts[0]()
		if len(th.items) != 1 || th.items[0].Turn != "different" || echo.visible(th.items) != live || !echo.observed("input") || echo.observed("run") {
			t.Fatal("lost a live identity or trusted a cached request", live, echo.turn)
		}
		publish(inbox.Timeline{Connected: true})
		if len(posts) != 2 {
			t.Fatal("next dispatch not scheduled")
		}
		th.direct = &directEcho{}
		th.direct.prepared("original")
		posts[1]()
		if th.direct.observed("input") {
			t.Fatal("prior dispatch leaked into an unrelated draft")
		}
	}
}

func TestDirectSendNavigationBeforeDispatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := &composer{direct: &directEcho{}, request: "retained"}
	d.direct.prepared("original")
	ch := inbox.Chat{ID: "one"}
	old := &thread{chat: ch, composer: d, ctx: ctx}
	var post func()
	a := &app{thread: old}
	publish := latestTimeline(func(fn func()) { post = fn }, func(v inbox.Timeline, skipped []inbox.Message) {
		a.deliverTimeline(old, ch.ID, v, skipped)
	})
	publish(inbox.Timeline{Connected: true, Items: []inbox.Message{{User: true, Turn: "input", Queued: true, QueueItem: map[string]any{"request": "original"}}}})
	publish(inbox.Timeline{Connected: true, Failed: true, Items: []inbox.Message{{User: true, Turn: "second"}}})
	cancel()
	a.thread = &thread{chat: ch, composer: d, admitted: []inbox.Outgoing{{Turn: "second"}}}
	post()
	if !d.direct.visible(nil) || !d.direct.observed("second") || len(a.thread.admitted) != 0 || old.timelineVersion != 0 || a.thread.timelineVersion != 0 || a.alerts.toast != "" {
		t.Fatal("navigation lost receipt evidence or applied an obsolete page")
	}
}

func TestDirectSendJoinsTurnBeforeReceipt(t *testing.T) {
	echo := &directEcho{}
	echo.prepared("request")
	th := &thread{composer: &composer{direct: echo, submitting: &inbox.Draft{Text: "same"}}}
	a := &app{thread: th}
	ch := inbox.Chat{ID: "one"}
	apply := func(row inbox.Message) {
		th.applyTimeline(inbox.Timeline{Connected: true, Items: []inbox.Message{row}})
	}
	apply(inbox.Message{User: true, Turn: "b", Queued: true, QueueItem: map[string]any{"request": "request"}, Text: "same"})
	apply(inbox.Message{User: true, Turn: "a", InputTurn: "b", Text: "same"})
	if len(a.pendingMessages(ch)) != 0 || echo.observed("a") {
		t.Fatal("joined input must replace only its own echo")
	}
	apply(inbox.Message{User: true, Turn: "c", Text: "same"})
	if len(a.pendingMessages(ch)) != 0 || !echo.observed("b") || echo.observed("unrelated") {
		t.Fatal("late receipt lost its original input")
	}
}
