package mobile

import (
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (th *thread) checklist(c *ui.Context, m inbox.Message) bool {
	t := &s.Palette
	title, count, active := checklistSummary(m)
	ui.Column().Key("steps:"+m.ID).Style(s.Width(s.Fill), s.Background(t.Surface), s.Radius(17), s.PaddingX(14)).Children(func() {
		ui.Row().Style(s.Height(44), s.Gap(8), s.Align(s.Center)).Children(func() {
			icon(c, listIcon, 17, t.TextMuted)
			label(c, title, 15, t.Text).Style(s.Grow(1), s.Basis(0))
			label(c, count, 14, t.TextMuted)
		})
		taskRows(c, func() []inbox.Step { return m.Steps }, m.Running)
	})
	return active
}

func taskRows(c *ui.Context, steps func() []inbox.Step, running bool) {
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
			rows := make([]task, len(current))
			for i, step := range current {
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
					case state == "in_progress" && running:
						ui.Spinner().Style(s.Size(16), s.TextColor(t.Accent)).Label(i18n.T("common_in_progress"))
					default:
						ui.Box().Style(s.Size(13), s.Radius(7), s.MarginX(1.5), s.BorderWidth(1), s.BorderColor(t.TextMuted))
					}
				})
				ui.Text(func() string { return item.Get().Description }).Style(s.FontSize(14), s.TextColor(func() s.Color {
					if running && item.Get().State == "in_progress" {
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
