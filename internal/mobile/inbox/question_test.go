package inbox

import (
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestPendingQuestionUsesOnlyTheCurrentVisibleSummary(t *testing.T) {
	type obj = wire.Object
	q := obj{"session": "one", "id": "question", "turn": "turn", "state": obj{"kind": "pending"}}
	call := obj{"name": "ask_user", "turn": "turn", "question": q,
		"source": obj{"entry": "first", "index": 0}, "detail": obj{"arguments": obj{"prompt": "private"}}}
	entry := obj{"id": "first", "parts": []any{obj{"data": obj{"summary": obj{"question": obj{"prompt": "Which theme"}}}}}}
	page := obj{"session": "one", "entries": []any{entry}}
	view := obj{"connected": true, "calls": []any{call}}
	get := func() QuestionPreview { return pendingQuestion(view, page, "one") }
	if got := get(); got != (QuestionPreview{ID: "question", Turn: "turn", Prompt: "Which theme"}) {
		t.Fatalf("unexpected question %+v", got)
	}
	for _, c := range []struct {
		parent obj
		key    string
		value  any
	}{
		{view, "connected", false}, {call, "hidden", true}, {call, "name", "plan_review"},
		{call, "turn", "other"}, {q, "session", "other"}, {q, "state", obj{"kind": "answered"}},
		{page, "session", "other"}, {page, "entries", nil}, {call, "source", obj{"entry": "first", "index": 4}},
		{call, "source", obj{"entry": "first", "index": "0"}}, {call, "source", obj{"entry": "first", "index": 0.5}},
		{view, "calls", []any{call, obj{"name": "ask_user", "turn": "turn", "question": obj{"session": "one", "id": "another", "state": obj{"kind": "pending"}}}}},
	} {
		prev := c.parent[c.key]
		c.parent[c.key] = c.value
		if got := get(); got != (QuestionPreview{}) {
			t.Fatalf("%s exposed %+v", c.key, got)
		}
		c.parent[c.key] = prev
	}
}
