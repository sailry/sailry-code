package attention

import (
	"context"
	"math"

	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type request struct {
	autoAtMs                                 int64
	id, session, tool, plan                  string
	approval, ready, unrestricted, completed bool
	spec, toolLabel                          obj
}

// Automatic plan reviews have an empty prompt. The host reviews the last
// visible assistant answer in that turn. Read only projected text rows,
// never tool arguments, reasoning or messages from a different turn.
func planText(view obj, turn string) string {
	if turn == "" {
		return ""
	}
	var last string
	var parts []string
	for _, segment := range wire.Objects(at(view, "segments"), turn) {
		for _, row := range wire.Objects(segment, "rows") {
			part := at(row, "part")
			if part["kind"] != "text" || str(part, "data") == "" {
				continue
			}
			entry := str(at(row, "source"), "entry")
			if entry == "" || entry != last {
				last, parts = entry, parts[:0]
			}
			parts = append(parts, str(part, "data"))
		}
	}
	return strings.Join(parts, "\n")
}

type pending struct {
	requests []request
	turn     string
	live     bool
	steps    []inbox.Step
}

// A page contains details only for retained tool sources. The summary is
// sufficient for questions. Approval content must be the host presentation.
func questionSpec(call obj, entries map[string]obj) obj {
	if args := at(at(call, "detail"), "arguments"); args["input"] != nil {
		return args
	}
	source := at(call, "source")
	return inbox.QuestionSummary(source, entries[str(source, "entry")])
}

func inspect(view obj, session string) (pending, []obj) {
	page := at(at(view, "snapshot"), "page")
	if view["connected"] != true || view["removed"] == true || session == "" || page["session"] != session {
		return pending{}, nil
	}
	p := pending{live: true}
	completed := map[string]bool{}
	for _, run := range wire.Objects(page, "runs") {
		if run["kind"] != "task" {
			continue
		}
		if run["status"] == "running" {
			p.turn = str(run, "turn")
		}
		if run["status"] == "completed" && run["error"] == nil {
			completed[str(run, "turn")] = true
		}
	}
	var entries map[string]obj
	seen := map[string]bool{}
	tracked := map[string]bool{}
	sources := []obj{}
	for _, call := range wire.Objects(view, "calls") {
		if progress := at(call, "progress"); progress != nil && p.turn != "" && call["turn"] == p.turn && call["hidden"] != true {
			p.steps = p.steps[:0]
			for _, step := range wire.Objects(progress, "steps") {
				p.steps = append(p.steps, inbox.Step{Description: str(step, "description"), State: str(step, "state")})
			}
		}
		a, q := at(call, "approval"), at(call, "question")
		r := request{session: session, tool: str(call, "name")}
		switch {
		case a["session"] == session && a["state"] == "pending":
			r.approval = true
			r.autoAtMs = num(a, "auto_at_ms")
			r.id = str(a, "id")
			// Keep only the public label, never the full tool payload. Details
			// can be omitted on subsequent observations of the same call.
			r.toolLabel = at(at(call, "row"), "label")
			if r.toolLabel == nil {
				r.toolLabel = at(at(call, "resolved"), "label")
			}
			if r.toolLabel == nil {
				r.toolLabel = at(at(at(call, "detail"), "resolved"), "label")
			}
			r.spec = at(call, "approval_view")
			r.unrestricted = r.spec["unrestricted"] == true || a["access"] == "unrestricted"
			state := str(at(call, "detail_state"), "kind")
			r.ready = state == "ready" || state == "too_large"
		case q["session"] == session && at(q, "state")["kind"] == "pending":
			r.id = str(q, "id")
			r.autoAtMs = num(q, "auto_at_ms")
			if entries == nil {
				entries = map[string]obj{}
				for _, e := range wire.Objects(page, "entries") {
					entries[str(e, "id")] = e
				}
			}
			r.spec = questionSpec(call, entries)
			if r.tool == "plan_review" {
				turn := str(q, "turn")
				r.completed = completed[turn]
				if str(r.spec, "prompt") == "" {
					r.plan = planText(view, turn)
				}
			}
		default:
			continue
		}
		if r.id == "" || seen[r.id] {
			continue
		}
		seen[r.id] = true
		p.requests = append(p.requests, r)
		src := at(call, "source")
		if key := wire.Encode(src); str(src, "entry") != "" && src["index"] != nil && !tracked[key] {
			tracked[key] = true
			sources = append(sources, obj{"entry": src["entry"], "index": src["index"]})
		}
	}
	return p, sources
}

func observe(ctx context.Context, c wire.Client, session string, receive func(pending)) error {
	args := obj{"session": session, "recent": true}
	conn, ok := c.(*wire.Connection)
	if !ok {
		return c.Watch(ctx, args, func(o obj) { p, _ := inspect(o, session); receive(p) })
	}
	obs, err := conn.Observe(ctx, args)
	if err != nil {
		return err
	}
	defer obs.Close()
	// The observer only sends detail once while retained. Keep the
	// question spec until the host removes the request.
	specs := map[string]obj{}
	tracked := "[]"
	for ctx.Err() == nil {
		next, err := obs.Next(ctx)
		if err != nil {
			return err
		}
		p, sources := inspect(next, session)
		if p.live {
			active := map[string]obj{}
			for i, r := range p.requests {
				if r.approval {
					continue
				}
				if r.spec == nil {
					p.requests[i].spec = specs[r.id]
				}
				active[r.id] = p.requests[i].spec
			}
			specs = active
		}
		receive(p)
		if selected := wire.Encode(sources); p.live && selected != tracked {
			if err := obs.Track(ctx, sources); err != nil {
				return err
			}
			tracked = selected
		}
		if !p.live {
			tracked = "[]"
		}
	}
	return ctx.Err()
}

type field struct {
	text     string
	selected []int
}

func (f *field) toggle(i int, multiple bool) {
	if j := slices.Index(f.selected, i); j != -1 {
		f.selected = slices.Delete(f.selected, j, j+1)
	} else if multiple {
		f.selected = append(f.selected, i)
		slices.Sort(f.selected)
	} else {
		f.text = ""
		f.selected = []int{i}
	}
}

type draft struct {
	field
	fields map[string]*field
	other  bool
}

func (d *draft) get(name string) *field {
	if d.fields == nil {
		d.fields = map[string]*field{}
	}
	if d.fields[name] == nil {
		d.fields[name] = &field{}
	}
	return d.fields[name]
}

func stringsOf(o obj, key string) []string {
	if a, ok := o[key].([]string); ok {
		return a
	}
	a, _ := o[key].([]any)
	out := make([]string, 0, len(a))
	for _, x := range a {
		s, ok := x.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

func numeric(input obj, text string) (any, bool) {
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil, false
	}
	for _, key := range []string{"minimum", "maximum"} {
		if input[key] == nil {
			continue
		}
		bound, err := strconv.ParseFloat(wire.Encode(input[key]), 64)
		if err != nil || (key == "minimum" && n < bound) || (key == "maximum" && n > bound) {
			return nil, false
		}
	}
	if input["integer"] == true {
		value, err := strconv.ParseInt(text, 10, 64)
		return value, err == nil
	}
	return n, true
}

func (f *field) value(input obj) (any, bool) {
	switch input["kind"] {
	case "text":
		n := int64(utf8.RuneCountInString(f.text))
		return f.text, n >= num(input, "min_length") && (input["max_length"] == nil || n <= num(input, "max_length"))
	case "number":
		return numeric(input, strings.TrimSpace(f.text))
	case "boolean":
		return len(f.selected) > 0, true
	case "choice":
		choices := wire.Objects(input, "options")
		values := []any{}
		for _, i := range f.selected {
			if i < 0 || i >= len(choices) || choices[i]["value"] == nil {
				return nil, false
			}
			values = append(values, choices[i]["value"])
		}
		if input["multiple"] == true {
			n := int64(len(values))
			return values, n >= num(input, "min_items") && (input["max_items"] == nil || n <= num(input, "max_items"))
		}
		if len(values) == 1 {
			return values[0], true
		}
	}
	return nil, false
}

func (d *draft) answer(input obj) obj {
	text := strings.TrimSpace(d.text)
	switch input["kind"] {
	case "text", "plan":
		if text == "" || num(input, "max_bytes") > 0 && int64(len(d.text)) > num(input, "max_bytes") {
			return nil
		}
		return command("text", d.text)
	case "choice":
		var other any
		count := len(d.selected)
		if d.other && text == "" {
			return nil
		}
		if text != "" {
			if input["allow_other"] != true {
				return nil
			}
			other = d.text
			count++
		}
		if count == 0 || (count > 1 && input["multiple"] != true) {
			return nil
		}
		options := stringsOf(input, "options")
		for _, i := range d.selected {
			if i < 0 || i >= len(options) {
				return nil
			}
		}
		return command("choices", obj{"selected": append([]int{}, d.selected...), "other": other})
	case "form":
		data := obj{}
		for _, item := range wire.Objects(input, "fields") {
			name := str(item, "name")
			sub := at(item, "input")
			f := d.get(name)
			if name == "" || data[name] != nil {
				return nil
			}
			if len(f.selected) == 0 && strings.TrimSpace(f.text) == "" {
				if item["required"] != true {
					continue
				}
				if sub["kind"] != "boolean" {
					return nil
				}
			}
			value, ok := f.value(sub)
			if !ok {
				return nil
			}
			data[name] = value
		}
		return command("form", data)
	}
	return nil
}

func safeLink(raw string) bool { return document.ValidWebLink(raw) }

func message(text string, revision int64) obj {
	return obj{"expected_revision": revision, "message": obj{"text": text, "attachments": []string{}}}
}

func (r request) build(action string, d *draft, revision int64) obj {
	if r.id == "" || r.session == "" {
		return nil
	}
	if r.approval {
		if action != "deny" && !(action == "approve" && r.ready) {
			return nil
		}
		return command("resolve_approval", obj{"session": r.session, "approval": r.id, "decision": action})
	}
	input := at(r.spec, "input")
	kind := str(input, "kind")
	var response obj
	switch action {
	case "answer":
		ans := d.answer(input)
		if ans == nil {
			return nil
		}
		if kind == "plan" && r.completed {
			if revision <= 0 {
				return nil
			}
			data := message(d.text, revision)
			data["session"] = r.session
			return command("submit_turn", data)
		}
		response = command("answer", ans)
	case "opened":
		if kind != "url" || !safeLink(str(input, "url")) {
			return nil
		}
		response = command("answer", obj{"kind": "opened"})
	case "start_coding":
		if kind != "plan" || revision <= 0 {
			return nil
		}
		text := strings.TrimSpace(d.text)
		if text == "" {
			text = i18n.T("request_start_coding")
		}
		response = command(action, message(text, revision))
	case "decline":
		if kind != "form" && kind != "url" {
			return nil
		}
		response = obj{"kind": action}
	case "cancel":
		response = obj{"kind": action}
	default:
		return nil
	}
	return command("resolve_question", obj{"session": r.session, "question": r.id, "response": response})
}
