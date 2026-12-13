package inbox

import "github.com/sailry/sailry-code/internal/mobile/wire"

// QuestionPreview lives only on a connected timeline. Never persist a decision
// target or request additional tool details just to render a conversation.
type QuestionPreview struct {
	ID, Turn, Prompt string
}

// QuestionSummary reads the public question at the original call site.
func QuestionSummary(source, entry wire.Object) wire.Object {
	parts := wire.Objects(entry, "parts")
	i, ok := wire.Integer(source["index"])
	if !ok || i < 0 || i >= int64(len(parts)) {
		return nil
	}
	return object(object(object(parts[i], "data"), "summary"), "question")
}

func pendingQuestion(view, page wire.Object, session string) QuestionPreview {
	if view["connected"] != true || session == "" || page["session"] != session {
		return QuestionPreview{}
	}
	var result QuestionPreview
	for _, call := range wire.Objects(view, "calls") {
		q := object(call, "question")
		if q == nil || q["session"] != session || call["hidden"] == true || call["name"] != "ask_user" || object(q, "state")["kind"] != "pending" {
			continue
		}
		id := wire.String(q, "id")
		turn := wire.String(call, "turn")
		if turn == "" {
			turn = wire.String(q, "turn")
		}
		if id == "" || turn == "" || q["turn"] != nil && q["turn"] != turn {
			continue
		}
		// Keep the general requests entry when the user needs to choose.
		if result.ID != "" && result.ID != id {
			return QuestionPreview{}
		}
		result.ID, result.Turn = id, turn
		source := object(call, "source")
		ref := wire.String(source, "entry")
		if ref == "" {
			continue
		}
		for _, entry := range wire.Objects(page, "entries") {
			if entry["id"] == ref {
				result.Prompt = wire.String(QuestionSummary(source, entry), "prompt")
				break
			}
		}
	}
	if result.Prompt == "" {
		return QuestionPreview{}
	}
	return result
}
