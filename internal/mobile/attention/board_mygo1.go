//go:build mygo1

package attention

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) board(c *ui.Context) {
	b := v.signals
	type boardState struct {
		visible, readID                      int
		reading, live, watchFailed, canGuide bool
		listErr                              string
	}
	rows := ui.NewMemo(func() boardState {
		p := b.state.Get()
		return boardState{p.visible, p.readID, p.reading, p.live, p.watchFailed, p.canGuide, p.listErr}
	})
	ui.Show(func() bool { p := rows.Get(); return len(b.requests.Get()) > 0 || p.canGuide || len(v.rows) > 0 }, func() {
		ui.Column().Style(fillBody, s.Padding(6, 16, 10, 16)).Children(func() {
			viewport.Sections(c).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(viewport.CardGap)).Disabled(func() bool { return b.state.Get().blocked }).Children(func() {
					ui.Dynamic(func() { rows.Get(); b.requests.Get(); v.boardContent(c) })
				})
			})
		})
	}, func() { ui.Dynamic(func() { rows.Get(); v.emptyBoard() }) })
}
func (v *View) emptyBoard() {
	waiting := str(v.scope, "session") != "" && !v.live.live
	switch {
	case waiting && v.watchFailed:
		empty(alertIcon, i18n.T("task_waiting_reconnect"), i18n.T("common_retry"), v.refresh)
	case v.listErr != "":
		empty(errorIcon, v.listErr, i18n.T("common_retry"), v.refresh)
	case waiting || v.reading:
		empty(taskIcon, i18n.T("task_loading_list"), "", nil)
	case str(v.scope, "session") != "":
		empty(taskIcon, i18n.T("task_empty"), i18n.T("task_return_to_chat"), v.exit)
	default:
		empty(taskIcon, i18n.T("task_empty"), "", nil)
	}
}
func (v *View) boardContent(c *ui.Context) {
	t := &s.Palette
	waiting := str(v.scope, "session") != "" && !v.live.live
	if waiting {
		if v.watchFailed {
			label(i18n.T("request_unavailable"), t.Warning)
		} else {
			label(i18n.T("common_connecting"), t.TextMuted)
		}
	}
	v.groups(c)
	if v.reading {
		label(i18n.T("task_loading_list"), t.TextMuted)
	} else if v.listErr != "" {
		label(v.listErr, t.Warning)
	}
}

func (v *View) groups(c *ui.Context) {
	t := &s.Palette
	rows := v.rows[:min(v.visible, len(v.rows))]
	for group, title := range []string{i18n.T("task_needs_attention"), i18n.T("common_in_progress"), i18n.T("task_history")} {
		requests, guide := group == 0 && v.hasPending(), group == 1 && v.canGuide()
		if !requests && !guide && !slices.ContainsFunc(rows, func(item obj) bool { return priority(item) == group }) {
			continue
		}
		viewport.Card(c).Key(group).Style(s.Padding(4, 16, 6, 16)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Position(s.Sticky), s.Top(0), s.Background(t.Surface), s.Align(s.Center)).Children(func() { ui.Text(title).Style(s.TextColor(t.TextMuted), s.FontSize(14)) })
			first := true
			next := func() {
				if !first {
					divider(48)
				}
				first = false
			}
			if requests {
				for _, r := range v.live.requests {
					if !v.resolved[r.id] {
						next()
						v.requestRow(c, r)
					}
				}
			}
			if guide {
				next()
				v.actionRow(waitIcon, i18n.T("task_guide_running"), v.beginGuide)
			}
			for _, item := range rows {
				if priority(item) == group {
					next()
					v.row(c, item)
				}
			}
		})
	}
	if v.visible < len(v.rows) {
		button(i18n.T("task_show_more"), t.TextMuted, func() { v.visible += 40; v.publish() })
	}
}

func (v *View) avatar(c *ui.Context, sub subject, glyph *ui.SVG, size float32) {
	if draw, ok := v.scope["avatar"].(func(*ui.Context, string, bool, float32)); ok && sub.id != "" {
		draw(c, sub.id, sub.group, size)
		return
	}
	tile(glyph, size, s.Palette.Accent)
}

func (v *View) owner(c *ui.Context, item obj, status string, countdown ...request) {
	t := &s.Palette
	sub := v.subject(item)
	if sub.name == "" {
		return
	}
	if title := str(item, "title"); (status != "" || v.composing != "") && title != "" {
		sub.caption = title
	}
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Align(s.Center), s.Gap(12)).Children(func() {
		v.avatar(c, sub, chatIcon, 40)
		ui.Column().Style(flexWidth, s.Gap(3)).Children(func() {
			ui.Text(sub.name).Style(singleLine, s.FontSize(16), s.TextColor(t.Text))
			if sub.caption != "" {
				ui.Text(sub.caption).Style(singleLine, s.FontSize(14), s.TextColor(t.TextMuted))
			}
		})
		if status != "" {
			ink := t.Warning
			if v.composing == "guide" {
				ink = t.Accent
			}
			if len(countdown) > 0 {
				badge(countdown[0].countdown(c, status), ink)
			} else {
				badge(status, ink)
			}
		}
	})
}

func (v *View) row(c *ui.Context, item obj) {
	t := &s.Palette
	status, ink := taskState(t, item)
	glyph := taskIcon
	if item["status"] == "failed" {
		glyph = errorIcon
	} else if item["status"] == "in_progress" && str(item, "needs_input") == "" {
		glyph = waitIcon
	}
	ui.Row().Key(itemLabel(item)).Style(s.Width(s.Fill), s.MinHeight(58), s.Align(s.Center), s.PaddingY(8), s.Gap(8)).Role(ui.RoleButton).Label(taskTitle(item)).OnClick(func() {
		if v.blocked() || v.reading {
			return
		}
		v.item = item
		if v.client == nil {
			v.report = item
			v.notice = ""
			v.publish()
		} else {
			v.refresh()
		}
	}).Children(func() {
		tile(glyph, 38, ink)
		ui.Text(str(item, "title")).Style(s.FontSize(16), s.TextColor(t.Text), flexWidth, s.MaxLines(2), s.Ellipsis("…"))
		badge(status, ink)
		arrow()
	})
}
