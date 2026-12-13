package attention

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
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

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).Shrink(0).PaddingX(16).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(func() {
			if !v.Back() {
				v.exit()
			}
		}).Children(func() { icon(c, backIcon, 21, t.Text) })
		ui.Text(c, v.heading()).FontSize(18).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).SingleLine().TextAlign(ui.Center)
		if v.client != nil && v.composing == "" {
			ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_refresh")).Disabled(v.blocked() || v.reading).OnClick(v.refresh).Children(func() { icon(c, refreshIcon, 20, t.Text) })
		} else {
			ui.Box(c).Width(44)
		}
	})
	if v.sending {
		ui.Text(c, i18n.T("task_submitting")).FontSize(14).TextColor(t.TextMuted).Padding(8, 18)
	} else if v.notice != "" {
		ui.Text(c, v.notice).FontSize(14).TextColor(t.Text).Padding(8, 18)
	}
	if v.uncertain != nil && !v.sending {
		button(c, i18n.T("common_check_result"), t.Accent, func() {
			if op := v.uncertain; op != nil {
				v.send(*op)
			}
		})
	}
	switch {
	case v.focus != "":
		v.requestPage(c.Key(v.focus))
	case v.composing != "":
		v.composePage(c.Key(v.composing))
	case v.item != nil:
		if v.reading {
			empty(c, taskIcon, i18n.T("task_loading_one"), "", nil)
		} else if v.report != nil {
			v.detail(c.Key(itemLabel(v.item)))
		} else if v.listErr != "" {
			empty(c, errorIcon, v.listErr, i18n.T("common_retry"), v.refresh)
		}
	default:
		v.board(c.Key("list"))
	}
	if v.section != nil {
		v.sectionDrawer(c)
	} else if v.confirm != "" {
		v.confirmAction(c)
	}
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

func (v *View) board(c *ui.Context) {
	t := c.Theme()
	waiting := str(v.scope, "session") != "" && !v.live.live
	if !v.hasPending() && !v.canGuide() && len(v.rows) == 0 {
		switch {
		case waiting && v.watchFailed:
			empty(c, alertIcon, i18n.T("task_waiting_reconnect"), i18n.T("common_retry"), v.refresh)
		case v.listErr != "":
			empty(c, errorIcon, v.listErr, i18n.T("common_retry"), v.refresh)
		case waiting || v.reading:
			empty(c, taskIcon, i18n.T("task_loading_list"), "", nil)
		case str(v.scope, "session") != "":
			empty(c, taskIcon, i18n.T("task_empty"), i18n.T("task_return_to_chat"), v.exit)
		default:
			empty(c, taskIcon, i18n.T("task_empty"), "", nil)
		}
		return
	}
	ui.Column(c).Fill().Padding(6, 16, 10, 16).Children(func() {
		viewport.Sections(c).Children(func() {
			ui.Column(c).FillWidth().Gap(viewport.CardGap).Disabled(v.blocked()).Children(func() {
				if waiting {
					if v.watchFailed {
						label(c, i18n.T("request_unavailable"), t.Warning)
					} else {
						label(c, i18n.T("common_connecting"), t.TextMuted)
					}
				}
				v.groups(c)
				if v.reading {
					label(c, i18n.T("task_loading_list"), t.TextMuted)
				} else if v.listErr != "" {
					label(c, v.listErr, t.Warning)
				}
			})
		})
	})
}

func (v *View) groups(c *ui.Context) {
	t := c.Theme()
	rows := v.rows[:min(v.visible, len(v.rows))]
	for group, title := range []string{i18n.T("task_needs_attention"), i18n.T("common_in_progress"), i18n.T("task_history")} {
		requests, guide := group == 0 && v.hasPending(), group == 1 && v.canGuide()
		if !requests && !guide && !slices.ContainsFunc(rows, func(item obj) bool { return priority(item) == group }) {
			continue
		}
		viewport.Card(c.Key(group)).Padding(4, 16, 6, 16).Children(func() {
			ui.Row(c).FillWidth().Height(40).Sticky().Top(0).Background(t.Surface).AlignItems(ui.Center).Children(func() { ui.Text(c, title).TextColor(t.TextMuted).FontSize(14) })
			first := true
			next := func() {
				if !first {
					divider(c, 48)
				}
				first = false
			}
			if requests {
				for _, r := range v.live.requests {
					if !v.resolved[r.id] {
						next()
						v.requestRow(c.Key(r.id), r)
					}
				}
			}
			if guide {
				next()
				v.actionRow(c, waitIcon, i18n.T("task_guide_running"), v.beginGuide)
			}
			for _, item := range rows {
				if priority(item) == group {
					next()
					v.row(c.Key(itemLabel(item)), item)
				}
			}
		})
	}
	if v.visible < len(v.rows) {
		button(c, i18n.T("task_show_more"), t.TextMuted, func() { v.visible += 40 })
	}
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

func (v *View) avatar(c *ui.Context, sub subject, glyph *ui.SVG, size float32) {
	if draw, ok := v.scope["avatar"].(func(*ui.Context, string, bool, float32)); ok && sub.id != "" {
		draw(c, sub.id, sub.group, size)
		return
	}
	tile(c, glyph, size, c.Theme().Accent)
}

func (v *View) owner(c *ui.Context, item obj, status string) {
	t := c.Theme()
	sub := v.subject(item)
	if sub.name == "" {
		return
	}
	if title := str(item, "title"); (status != "" || v.composing != "") && title != "" {
		sub.caption = title
	}
	ui.Row(c).FillWidth().MinHeight(52).AlignItems(ui.Center).Gap(12).Children(func() {
		v.avatar(c, sub, chatIcon, 40)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, sub.name).SingleLine().Ellipsis("…").FontSize(16).TextColor(t.Text)
			if sub.caption != "" {
				ui.Text(c, sub.caption).SingleLine().Ellipsis("…").FontSize(14).TextColor(t.TextMuted)
			}
		})
		if status != "" {
			ink := t.Warning
			if v.composing == "guide" {
				ink = t.Accent
			}
			badge(c, status, ink)
		}
	})
}

func taskState(c *ui.Context, item obj) (string, ui.Color) {
	t := c.Theme()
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

func (v *View) row(c *ui.Context, item obj) {
	t := c.Theme()
	status, ink := taskState(c, item)
	glyph := taskIcon
	if item["status"] == "failed" {
		glyph = errorIcon
	} else if item["status"] == "in_progress" && str(item, "needs_input") == "" {
		glyph = waitIcon
	}
	ui.Row(c).FillWidth().MinHeight(58).AlignItems(ui.Center).PaddingY(8).Gap(8).Role(ui.RoleButton).Label(taskTitle(item)).OnClick(func() {
		if v.blocked() || v.reading {
			return
		}
		v.item = item
		if v.client == nil {
			v.report = item
			v.notice = ""
		} else {
			v.refresh()
		}
	}).Children(func() {
		tile(c, glyph, 38, ink)
		ui.Text(c, str(item, "title")).FontSize(16).TextColor(t.Text).Grow(1).MinWidth(0).Basis(0).MaxLines(2).Ellipsis("…")
		badge(c, status, ink)
		arrow(c)
	})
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
