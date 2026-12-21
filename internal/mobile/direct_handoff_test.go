package mobile

import (
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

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
