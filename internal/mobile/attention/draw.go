//go:build !mygo1

package attention

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewTheme = ui.Theme
type viewColor = ui.Color
type viewSignals struct{}

func (v *View) publish() {}

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).Shrink(0).PaddingX(16).AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Box(c).Size(44, 44).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(func() {
			if !v.Back() {
				v.exit()
			}
		}).Children(func() { icon(c, backIcon, 21, t.Text) })
		viewport.PageTitle(c, v.heading(), v.Recovering)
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

func (v *View) row(c *ui.Context, item obj) {
	t := c.Theme()
	status, ink := taskState(t, item)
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
