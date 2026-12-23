package mobile

import (
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

// The tasks page provides a single snapshot instead of a live transcript row.
func (th *thread) checklist(c *ui.Context, m inbox.Message) bool {
	active := th.replyTasks(c, m.ID, func() inbox.Message { return m }, func() bool { return false })
	return ui.Untrack(active)
}

func (th *thread) replyTasks(c *ui.Context, id string, current func() inbox.Message, live func() bool) func() bool {
	type summary struct {
		inline, active bool
		title, count   string
	}
	status := ui.NewMemo(func() summary {
		m := current()
		if len(m.Steps) == 0 {
			return summary{}
		}
		if live() {
			return summary{active: true}
		}
		title, count, active := checklistSummary(m)
		return summary{inline: true, active: active, title: title, count: count}
	})
	t := &s.Palette
	ui.Show(func() bool { return status.Get().inline }, func() {
		ui.Column().Key("steps:"+id).Style(s.Width(s.Fill), s.Background(t.Surface), s.Radius(17), s.PaddingX(14)).Children(func() {
			ui.Row().Style(s.Height(44), s.Gap(8), s.Align(s.Center)).Children(func() {
				icon(c, listIcon, 17, t.TextMuted)
				label(c, func() string { return status.Get().title }, 15, t.Text).Style(s.Grow(1), s.Basis(0))
				label(c, func() string { return status.Get().count }, 14, t.TextMuted)
			})
			taskRows(c, func() []inbox.Step { return current().Steps }, func() bool { return current().Running })
		})
	})
	return func() bool { return status.Get().active }
}

func taskRows(c *ui.Context, steps func() []inbox.Step, running func() bool) {
	type task struct {
		index int
		inbox.Step
	}
	t := &s.Palette
	ui.Column().Key("items").Style(s.Width(s.Fill), s.PaddingBottom(9)).Children(func() {
		line(c, 0)
		ui.Box().Style(s.Height(5))
		ui.ForStore(func() []task {
			current := steps()
			active := running()
			rows := make([]task, len(current))
			for i, step := range current {
				if !active && step.State == "in_progress" {
					step.State = "pending"
				}
				rows[i] = task{i, step}
			}
			return rows
		}, func(v task) int { return v.index }, func(item *ui.Store[task]) {
			ui.Row().Style(s.Gap(9), s.Align(s.Center), s.MinHeight(32), s.PaddingY(5)).Children(func() {
				ui.DynamicOn(func() string { return item.Get().State }, func(state string) {
					switch {
					case state == "completed":
						icon(c, checkCircle, 16, t.Success)
					case state == "skipped":
						icon(c, arrow, 16, t.TextMuted)
					case state == "in_progress":
						ui.Spinner().Style(s.Size(16), s.TextColor(t.Accent)).Label(i18n.T("common_in_progress"))
					default:
						ui.Box().Style(s.Size(13), s.Radius(7), s.MarginX(1.5), s.BorderWidth(1), s.BorderColor(t.TextMuted))
					}
				})
				ui.Text(func() string { return item.Get().Description }).Style(s.FontSize(14), s.TextColor(func() s.Color {
					if item.Get().State == "in_progress" {
						return t.Text
					}
					return t.TextMuted
				}), s.Grow(1), s.Basis(0))
			})
		})
	})
}

// Active tools have one line per activity. Completed batches share a
// summary. Bind each line's count and icon without restarting its spinner.
func (th *thread) activityRow(c *ui.Context, current func() inbox.Message) {
	type indicator struct{ working, failed, skill bool }
	type line struct {
		slot  int
		title string
		icon  indicator
	}
	var previous []inbox.Activity
	var running bool
	var rows []line
	lines := ui.NewMemoFunc(func() []line {
		m := current()
		m.Running = th.activityRunning(m)
		if running == m.Running && reflect.DeepEqual(previous, m.Activity) {
			return rows
		}
		previous, running = slices.Clone(m.Activity), m.Running
		rows = nil
		if len(m.Activity) == 0 {
			return nil
		}
		add := func(slot int, activity []inbox.Activity) {
			title, working, failed := toolActivity(inbox.Message{Running: running, Activity: activity})
			rows = append(rows, line{slot, title, indicator{working, failed, len(activity) == 1 && activity[0].Kind == "load_skill"}})
		}
		if !running || len(m.Activity) == 1 {
			add(0, m.Activity)
		} else {
			for i, activity := range m.Activity {
				if activity.Count > 0 {
					add(i, m.Activity[i:i+1])
				}
			}
		}
		return rows
	}, slices.Equal)
	t := &s.Palette
	ui.ForStore(lines, func(v line) int { return v.slot }, func(item *ui.Store[line]) {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(7), s.Padding(7, 3)).Children(func() {
			ui.Box().Style(s.Size(16, 20), s.Shrink(0), centerContent).Children(func() {
				ui.DynamicOn(func() indicator { return item.Get().icon }, func(state indicator) {
					switch {
					case state.working:
						ui.Spinner().Style(s.Size(15), s.TextColor(t.Accent)).Label(i18n.T("common_in_progress"))
					case state.failed:
						icon(c, infoIcon, 16, t.Warning)
					case state.skill:
						icon(c, bookIcon, 16, t.TextMuted)
					default:
						icon(c, checkCircle, 16, t.TextMuted)
					}
				})
			})
			ui.Text(func() string { return item.Get().title }).Style(s.FontSize(14), s.LineHeight(1.4), s.TextColor(t.TextMuted), s.MinWidth(0), s.Grow(1), s.Basis(0), s.MaxLines(2), s.Ellipsis("…"))
		})
	})
}
