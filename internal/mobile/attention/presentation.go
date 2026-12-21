package attention

import (
	"cmp"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (v *View) selected() *request {
	for i := range v.live.requests {
		if r := &v.live.requests[i]; r.id == v.focus && !v.resolved[r.id] {
			return r
		}
	}
	return nil
}

func (v *View) heading() string {
	switch {
	case v.composing == "guide":
		return i18n.T("task_guide_running")
	case v.composing == "card_return":
		return actionName("card_return")
	case v.focus != "":
		if r := v.selected(); r != nil {
			return r.title()
		}
		return i18n.T("request_pending")
	case v.item != nil:
		if allowed(v.item, v.report, "card_answer") {
			return i18n.T("request_reply_title")
		}
		return i18n.T("task_title")
	case str(v.scope, "session") != "":
		return i18n.T("task_requests_and_tasks")
	}
	return i18n.T("task_list")
}

func (v *View) hasPending() bool {
	if v.live.live {
		for _, r := range v.live.requests {
			if !v.resolved[r.id] {
				return true
			}
		}
	}
	return false
}

func (v *View) canGuide() bool {
	return v.live.live && v.live.turn != "" && num(v.scope, "revision") > 0
}

// Resolve names from the current mobile overview. Only task IDs and
// revisions go back to the host when an action is submitted.
type subject struct {
	id, name, caption string
	group             bool
}

func (v *View) subject(item obj) subject {
	o, _ := v.scope["overview"].(inbox.Overview)
	session, id, project := str(item, "session"), str(item, "owner"), str(item, "project")
	if session == "" {
		session = str(v.scope, "session")
	}
	var title string
	for _, ch := range o.Chats {
		if ch.ID == session {
			if id == "" {
				id = ch.BotID
			}
			if project == "" {
				project = ch.ProjectID
			}
			title = ch.Title
			break
		}
	}
	sub := subject{id: id, caption: str(o.Project(project), "name")}
	for _, b := range o.Bots {
		if b.ID == id {
			sub.name, sub.group = b.Name, b.Group
			break
		}
	}
	if sub.name == "" {
		sub.name = title
	}
	if sub.caption == "" && title != sub.name {
		sub.caption = title
	}
	if sub.caption == sub.name {
		sub.caption = ""
	}
	return sub
}

func taskState(t *s.Colors, item obj) (string, s.Color) {
	ink := t.TextMuted
	var name string
	switch item["status"] {
	case "todo":
		name = i18n.T("task_queued")
	case "in_progress":
		name = i18n.T("task_running")
		ink = t.Accent
	case "in_review":
		name = i18n.T("task_in_review")
		ink = t.Success
		switch at(item, "acceptance")["state"] {
		case "failed":
			name, ink = i18n.T("task_checks_failed"), t.Danger
		case "pending", "blocked":
			name, ink = i18n.T("task_checks_pending"), t.Warning
		}
	case "done":
		name = i18n.T("task_completed")
		ink = t.Success
	case "cancelled":
		name = i18n.T("task_cancelled")
	case "failed":
		name = i18n.T("task_failed")
		ink = t.Danger
	default:
		name = str(item, "status")
	}
	if str(item, "needs_input") != "" {
		name = i18n.T("task_needs_reply")
		ink = t.Warning
	}
	if str(item, "pending_delivery") != "" {
		name = i18n.T("task_new_delivery")
		ink = t.Warning
	}
	return name, ink
}

func actionName(action string) string {
	switch action {
	case "card_answer":
		return i18n.T("task_send_reply")
	case "card_accept":
		return i18n.T("task_accept_delivery")
	case "task_merge_worktree":
		return i18n.T("task_merge_changes")
	case "card_return":
		return i18n.T("task_return_for_revision")
	case "card_recheck":
		return i18n.T("task_recheck")
	case "card_cancel":
		return i18n.T("task_cancel")
	case "card_dismiss_late_delivery":
		return i18n.T("task_dismiss_delivery")
	}
	return ""
}

func (r request) toolName() string {
	return cmp.Or(i18n.Label(r.toolLabel), r.tool, r.title())
}

func (r request) title() string {
	if r.approval {
		return i18n.T("request_permission_requested")
	}
	if at(r.spec, "input")["kind"] == "plan" {
		return i18n.T("request_confirm_plan")
	}
	return i18n.T("request_reply_title")
}

func (v *View) progress(c *ui.Context) {
	render, ok := v.scope["checklist"].(func(*ui.Context, inbox.Message) bool)
	session := str(v.report, "session")
	if !ok || v.report["status"] != "in_progress" || session == "" {
		return
	}
	var steps []inbox.Step
	if v.client == nil && v.scope["stepsSession"] == session {
		steps, _ = v.scope["steps"].([]inbox.Step)
	} else if v.live.live && v.live.turn != "" && v.scope["session"] == session {
		steps = v.live.steps
	}
	if len(steps) == 0 {
		return
	}
	message := inbox.Message{ID: itemLabel(v.report) + "/" + v.live.turn, Turn: v.live.turn, Running: true, Steps: steps}
	for _, step := range steps {
		if step.State == "completed" || step.State == "skipped" {
			message.Completed++
		}
	}
	render(c, message)
}
