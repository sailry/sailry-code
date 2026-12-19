package inbox

import (
	"fmt"
	"maps"
	"slices"

	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/mobile"
)

// The SDK projects the latest checklist onto the last reply. Reserve a real
// row at the first progress call instead, so the SDK also breaks adjacent
// tool groups at the right point. Never mutate the shared observation.
func orderedMessages(view wire.Object) []Message {
	type source struct {
		entry string
		index int64
	}
	refs := make(map[string]map[source]bool)
	for _, call := range wire.Objects(view, "calls") {
		if call["hidden"] == true || object(call, "progress") == nil {
			continue
		}
		turn := wire.String(call, "turn")
		if len(wire.Objects(object(call, "progress"), "steps")) == 0 {
			delete(refs, turn)
			continue
		}
		if refs[turn] == nil {
			refs[turn] = make(map[source]bool)
		}
		for _, field := range []string{"source", "response"} {
			ref := object(call, field)
			if idx, ok := wire.Integer(ref["index"]); ok && idx >= 0 && wire.String(ref, "entry") != "" {
				refs[turn][source{wire.String(ref, "entry"), idx}] = true
			}
		}
	}
	if len(refs) == 0 {
		return mobile.ConciseMessages(view)
	}
	segments := maps.Clone(object(view, "segments"))
	markers := make(map[string]string)
	for turn, keys := range refs {
		parts := wire.Objects(segments, turn)
	search:
		for i, part := range parts {
			rows := wire.Objects(part, "rows")
			for j, row := range rows {
				ref := object(row, "source")
				idx, ok := wire.Integer(ref["index"])
				if !ok || !keys[source{wire.String(ref, "entry"), idx}] {
					continue
				}
				kind := wire.String(object(row, "part"), "kind")
				if kind != "tool_call" && kind != "tool_result" {
					continue
				}
				// Only this exact row ID is converted back, never user text.
				rows = slices.Clone(rows)
				rows[j] = wire.Object{"source": ref, "part": wire.Object{"kind": "text", "data": "tasks"}}
				parts = slices.Clone(parts)
				parts[i] = maps.Clone(part)
				parts[i]["rows"] = rows
				segments[turn] = parts
				markers[turn] = fmt.Sprintf("%s/row/%d/%d", turn, i, j)
				break search
			}
		}
	}
	view = maps.Clone(view)
	view["segments"] = segments
	items := mobile.ConciseMessages(view)
	out := items[:0]
	if len(refs) != len(markers) {
		out = make([]Message, 0, len(items)+len(refs)-len(markers))
	}
	for start := 0; start < len(items); {
		end := start + 1
		for end < len(items) && items[end].Turn == items[start].Turn {
			end++
		}
		turn := items[start:end]
		if keys := refs[items[start].Turn]; keys != nil {
			turn = placeTasks(turn, markers[items[start].Turn])
		}
		out = append(out, turn...)
		start = end
	}
	return out
}

// Old offline pages did not store tool source positions. Split only mixed
// rows; a normal refresh will restore the exact source position.
func splitLegacyTasks(items []Message) []Message {
	for i := len(items) - 1; i >= 0; i-- {
		m := items[i]
		if len(m.Steps) == 0 || m.User || m.Text == "" && len(m.Activity) == 0 && len(m.Files) == 0 && m.Retry == nil {
			continue
		}
		items[i].Steps, items[i].Completed = nil, 0
		items = slices.Insert(items, i, Message{ID: m.Turn + "/tasks", Turn: m.Turn, Author: m.Author, Steps: m.Steps, Completed: m.Completed})
	}
	return items
}

func placeTasks(turn []Message, marker string) []Message {
	var at, latest = -1, -1
	for i, m := range turn {
		if marker != "" && m.ID == marker {
			at = i
		}
		if len(m.Steps) > 0 {
			latest = i
		}
	}
	if latest < 0 {
		if at >= 0 {
			return slices.Delete(turn, at, at+1)
		}
		return turn
	}
	if at >= 0 {
		turn[at].ID = turn[at].Turn + "/tasks"
		turn[at].Text = ""
	} else {
		// Older hosts lack source references. Keep their plan immediately
		// before the reply rather than appending it to the answer.
		at = latest
		if turn[latest].ID != turn[latest].Turn+"/status" {
			m := turn[latest]
			turn = slices.Insert(turn[:len(turn):len(turn)], at, Message{ID: m.Turn + "/tasks", Turn: m.Turn, Author: m.Author})
			latest++
		}
	}
	if latest != at {
		turn[at].Steps, turn[at].Completed = turn[latest].Steps, turn[latest].Completed
		turn[latest].Steps, turn[latest].Completed = nil, 0
	}
	return turn
}
