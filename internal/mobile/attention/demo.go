package attention

import (
	"slices"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

// SampleQuestion mirrors the question used in the offline task board.
func SampleQuestion(state obj, session string) inbox.QuestionPreview {
	if session == "" || state["answered:"+session] == true {
		return inbox.QuestionPreview{}
	}
	return inbox.QuestionPreview{ID: "question", Turn: session, Prompt: i18n.T("demo_theme_question")}
}

// All demo data belongs to the current local app session. No host ID or
// command from a live session is used to generate these fixtures.
func (v *View) demo() {
	state := at(v.scope, "demo")
	if state == nil {
		state = obj{}
		v.scope["demo"] = state
	}
	if rows, ok := state["tasks"].([]obj); ok {
		v.rows = rows
	} else {
		v.rows = []obj{
			{"id": 102, "revision": 1, "owner": "team:dev", "session": "0", "project": "mobile", "title": i18n.T("demo_home_preview"), "status": "in_review", "delivery": i18n.T("demo_previews_ready"), "needs_owner_review": true, "acceptance": obj{"state": "passed"}, "owner_action": "confirm"},
			{"id": 101, "revision": 1, "title": i18n.T("demo_prepare_notes"), "status": "in_progress", "session": "2", "owner": "role:b", "project": "atlas", "needs_input": i18n.T("demo_language_question"), "needs_input_options": []string{i18n.T("demo_english"), i18n.T("demo_chinese")}},
			{"id": 100, "revision": 1, "title": i18n.T("demo_verify_sign_in"), "status": "in_progress", "session": "1", "owner": "role:b", "project": "mobile", "progress": i18n.T("demo_small_screen_keyboard")},
			{"id": 99, "revision": 1, "title": i18n.T("demo_checklist_review"), "status": "todo", "session": "3", "owner": "role:c", "project": "mobile", "description": i18n.T("demo_signing_check")},
			{"id": 98, "revision": 1, "title": i18n.T("demo_coverage_tests"), "status": "failed", "session": "4", "owner": "role:b", "project": "atlas", "failure_reason": i18n.T("demo_database_unavailable")},
			{"id": 97, "revision": 1, "title": i18n.T("demo_check_docs"), "status": "done", "session": "5", "project": "atlas", "delivery": i18n.T("demo_updated_setup")},
		}
		state["tasks"] = v.rows
	}
	v.rows, _ = boardItems(obj{"items": v.rows}, v.scope)
	id := str(v.scope, "session")
	if id == "" {
		return
	}
	if num(v.scope, "revision") == 0 {
		v.scope["revision"] = 1
	}
	v.live = pending{live: true}
	if v.scope["running"] == true {
		v.live.turn = "demo"
	}
	if v.scope["pending"] == false {
		return
	}
	if state["approved:"+id] != true {
		v.live.requests = append(v.live.requests, request{id: "approval", tool: i18n.T("demo_run_tests"), session: id, approval: true, ready: true, spec: obj{"description": obj{"label": "go test ./..."}}})
	}
	if q := SampleQuestion(state, id); q.ID != "" {
		v.live.requests = append(v.live.requests, request{id: q.ID, session: id, spec: obj{"prompt": q.Prompt, "input": obj{"kind": "choice", "allow_other": true, "options": []string{i18n.T("theme_light"), i18n.T("theme_dark")}}}})
	}
}

func (v *View) demoApply(op operation) {
	if op.key == "" {
		item := v.item
		switch at(op.cmd, "data")["action"] {
		case "card_accept":
			item["status"] = "done"
		case "card_answer", "card_return":
			item["status"] = "in_progress"
		case "card_cancel":
			item["status"] = "cancelled"
		}
		delete(item, "needs_input")
		delete(item, "needs_owner_review")
		delete(item, "owner_action")
		item["revision"] = num(item, "revision") + 1
	} else if op.key != "guide" {
		v.live.requests = slices.DeleteFunc(v.live.requests, func(r request) bool { return r.id == op.key })
		prefix := "answered:"
		if op.key == "approval" {
			prefix = "approved:"
		}
		at(v.scope, "demo")[prefix+str(v.scope, "session")] = true
		if done, ok := v.scope["handled"].(func()); ok && len(v.live.requests) == 0 {
			done()
		}
	}
	v.finish(op)
}
