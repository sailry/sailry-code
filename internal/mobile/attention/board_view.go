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
					v.boardContent(c)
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
	b := v.signals
	ui.Show(func() bool { return str(v.scope, "session") != "" && !b.state.Get().live }, func() {
		ui.Show(func() bool { return b.state.Get().watchFailed }, func() {
			label(i18n.T("request_unavailable"), t.Warning)
		}, func() {
			label(i18n.T("common_connecting"), t.TextMuted)
		})
	})
	v.groups(c)
	ui.Show(func() bool { return b.state.Get().reading }, func() {
		label(i18n.T("task_loading_list"), t.TextMuted)
	}, func() {
		ui.DynamicOn(func() string { return b.state.Get().listErr }, func(err string) {
			if err != "" {
				label(err, t.Warning)
			}
		})
	})
}

// A read replaces the host maps, even when only hidden revisions changed.
// Keep only the fields that affect the row and resolve its current task on tap.
type boardRow struct {
	id                        int64
	key, title, label, status string
	ink                       s.Color
	glyph                     *ui.SVG
	divider                   bool
}

func (v *View) groups(c *ui.Context) {
	t := &s.Palette
	b := v.signals
	type page struct {
		visible, readID int
		reading         bool
	}
	current := ui.NewMemo(func() page {
		p := b.state.Get()
		return page{p.visible, p.readID, p.reading}
	})
	for group, title := range []string{i18n.T("task_needs_attention"), i18n.T("common_in_progress"), i18n.T("task_history")} {
		prefix := ui.NewMemo(func() bool {
			return group == 0 && len(b.requests.Get()) > 0 || group == 1 && b.state.Get().canGuide
		})
		items := ui.NewMemoFunc(func() []boardRow {
			var result []boardRow
			for _, item := range v.rows[:min(current.Get().visible, len(v.rows))] {
				if priority(item) != group {
					continue
				}
				status, ink := taskState(t, item)
				glyph := taskIcon
				if item["status"] == "failed" {
					glyph = errorIcon
				} else if item["status"] == "in_progress" && str(item, "needs_input") == "" {
					glyph = waitIcon
				}
				result = append(result, boardRow{
					id: num(item, "id"), key: itemLabel(item), title: str(item, "title"), label: taskTitle(item),
					status: status, ink: ink, glyph: glyph, divider: len(result) > 0 || prefix.Get(),
				})
			}
			return result
		}, slices.Equal[[]boardRow])
		ui.Show(func() bool { return prefix.Get() || len(items.Get()) > 0 }, func() {
			viewport.Card(c).Key(group).Style(s.Padding(4, 16, 6, 16)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Position(s.Sticky), s.Top(0), s.Background(t.Surface), s.Align(s.Center)).Children(func() { ui.Text(title).Style(s.TextColor(t.TextMuted), s.FontSize(14)) })
				switch group {
				case 0:
					type pendingRow struct {
						request
						divider bool
					}
					ui.For(func() []pendingRow {
						requests := b.requests.Get()
						rows := make([]pendingRow, len(requests))
						for i, r := range requests {
							rows[i] = pendingRow{r, i > 0}
						}
						return rows
					}, func(r pendingRow) string { return r.id }, func(r pendingRow) {
						if r.divider {
							divider(48)
						}
						v.requestRow(c, r.request)
					})
				case 1:
					ui.Show(prefix.Get, func() { v.actionRow(waitIcon, i18n.T("task_guide_running"), v.beginGuide) })
				}
				ui.For(items, func(r boardRow) int64 { return r.id }, v.row)
			})
		})
	}
	ui.Show(func() bool { return b.state.Get().visible < len(v.rows) }, func() {
		button(i18n.T("task_show_more"), t.TextMuted, func() { v.visible += 40; v.publish() })
	})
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

func (v *View) row(r boardRow) {
	t := &s.Palette
	if r.divider {
		divider(48)
	}
	ui.Row().Key(r.key).Style(s.Width(s.Fill), s.MinHeight(58), s.Align(s.Center), s.PaddingY(8), s.Gap(8)).Role(ui.RoleButton).Label(r.label).OnClick(func() {
		if v.blocked() || v.reading {
			return
		}
		for _, item := range v.rows {
			if num(item, "id") != r.id {
				continue
			}
			v.item = item
			if v.client == nil {
				v.report = item
				v.notice = ""
				v.publish()
			} else {
				v.refresh()
			}
			return
		}
	}).Children(func() {
		tile(r.glyph, 38, r.ink)
		ui.Text(r.title).Style(s.FontSize(16), s.TextColor(t.Text), flexWidth, s.MaxLines(2), s.Ellipsis("…"))
		badge(r.status, r.ink)
		arrow()
	})
}
