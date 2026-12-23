package settings

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) publishUsage() {
	v.publish()
	if b := v.signals; b != nil {
		b.report.Set(v.usage.snapshot())
	}
}

func (v *View) showUsage(c *ui.Context) {
	days := []int{1, 7, 30, 90, 365}
	labels := []string{"24h", i18n.T("usage_week"), i18n.T("usage_month"), i18n.T("usage_quarter"), i18n.T("usage_year")}
	scroll := ui.NewScrollState()
	change := func(days int) {
		if v.usage.days != days {
			v.usage.days = days
			scroll.ScrollTo(0, 0)
			v.watchUsage()
		}
	}
	source := v.signals.report
	viewport.Segments(c, labels, func() int { return slices.Index(days, source.Get().days) }, false, func(i int) { change(days[i]) })
	active := ui.NewMemo(func() bool {
		return source.Get().active
	})
	ui.Show(func() bool { return !source.Get().loaded && v.signals.notice.Get() == "" }, func() {
		text(c, i18n.T("usage_loading"), 15, s.Palette.TextMuted).Style(s.TextAlign(s.Center), s.PaddingY(16))
	})
	ui.Show(func() bool { return source.Get().loaded && !active.Get() }, func() {
		ui.DynamicOn(func() bool { return source.Get().days == 7 }, func(week bool) {
			label, next := i18n.T("usage_last_7_days"), 7
			if week {
				label, next = i18n.T("usage_last_30_days"), 30
			}
			empty(c, chartIcon, i18n.T("usage_no_activity_in_this_period"), label, func() { change(next) })
		})
	})
	// Hide the previous period while waiting. Keep its virtual list mounted
	// so switching periods does not recreate the controls and every metric.
	displayed := source.Peek()
	report := ui.NewMemo(func() *usageDisplay {
		if active.Get() {
			displayed = source.Get()
		}
		return displayed
	})
	v.usageRows(c, scroll, report).Hidden(func() bool { return !active.Get() })
}

// A report may be replayed on reconnect or delivered alongside a notice.
// Keep the list and unchanged rows mounted as the host updates the numbers.
func (v *View) usageRows(c *ui.Context, scroll *ui.ScrollState, report *ui.Memo[*usageDisplay]) ui.Element {
	const summary, controls, chart = -1, -2, -3
	type layout struct {
		count int
		trend bool
	}
	shape := ui.NewMemo(func() layout {
		u := report.Get()
		return layout{len(u.groups), u.peak > 0}
	})
	rows := func() []int {
		m := shape.Get()
		keys := make([]int, 2, m.count+3)
		keys[0], keys[1] = summary, controls
		for i := range m.count {
			keys = append(keys, i)
		}
		if m.trend {
			keys = append(keys, chart)
		}
		return keys
	}
	list := ui.List(rows, func(i int) int { return i }, func(i int, _ ui.ListRow) {
		switch i {
		case summary:
			usageSummary(c, report.Get)
		case controls:
			v.usageGroups(c, report.Get)
		case chart:
			usageChart(c, report.Get)
		default:
			group := ui.NewMemo(func() usageGroup {
				u := report.Get()
				if i >= len(u.groups) {
					return usageGroup{}
				}
				return u.groups[i]
			})
			drawGroup(c, func() bool { return i == shape.Get().count-1 }, group.Get)
		}
	})
	return viewport.Fade(c, list.Element, scroll, 0).Style(fillBody)
}

func usageColor(t *ui.Theme, i int) s.Color {
	return [...]s.Color{t.Accent, t.Success, t.Accent.Mix(t.Danger, .38)}[i]
}

func usageSummary(c *ui.Context, report func() *usageDisplay) {
	t := &s.Palette
	total := ui.NewMemo(func() int64 { return report().total })
	parts := ui.NewMemo(func() [3]int64 { return report().parts })
	stats := ui.NewMemo(func() usageMetrics { return report().stats })
	card(c, func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Start)).Children(func() {
			ui.Column().Style(flex, s.Gap(3)).Children(func() {
				text(c, i18n.T("usage_total_tokens"), 14, t.TextMuted)
				text(c, func() string {
					if !report().known {
						return "—"
					}
					return compact(total.Get())
				}, 27, t.Text)
			})
			ui.Column().Style(s.MaxWidth(s.Percent(55)), s.Align(s.End), s.Gap(3)).Children(func() {
				text(c, func() string { return stats.Get().costLabel }, 14, t.TextMuted)
				text(c, func() string { return stats.Get().cost }, 21, t.Text).Style(s.Height(32))
			})
		})
		ui.Show(func() bool { return total.Get() > 0 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(6), s.Gap(2)).Children(func() {
				for i := range 3 {
					ui.Box().Hidden(func() bool { return parts.Get()[i] == 0 }).Style(s.Grow(func() float32 { return float32(parts.Get()[i]) }), s.Basis(0), s.MinWidth(3), s.Height(6), s.Radius(3), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
				}
			})
			stack := ui.NewMemo(func() bool { return i18n.Language() == "en" && viewport.ContentWidth(c) < 370 })
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(4)).Children(func() {
				for i, name := range []string{i18n.T("usage_input"), i18n.T("usage_output"), i18n.T("model_reasoning")} {
					ui.Row().Style(s.Align(s.Center), s.Gap(4), s.When(stack.Get, s.Direction(s.Vertical))).Label(func() string { return name + " " + fmt.Sprint(parts.Get()[i]) }).Children(func() {
						ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
							ui.Box().Style(s.Size(6), s.Radius(3), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
							text(c, name, 14, t.TextMuted)
						})
						text(c, func() string {
							return usagePercent(float64(parts.Get()[i]) / float64(max(1, total.Get())))
						}, 14, t.Text)
					})
				}
			})
		})
		ui.Show(func() bool { return report().incomplete }, func() {
			ui.Text(i18n.T("usage_token_data_missing")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
		})
		separator()
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(4)).Children(func() {
			for i, label := range []string{i18n.T("usage_responses"), i18n.T("usage_cache_hit_rate"), i18n.T("usage_throughput")} {
				ui.Column().Style(s.Gap(4), s.MinWidth(0), s.Shrink(1), s.Align([]s.Alignment{s.Start, s.Center, s.End}[i])).Children(func() {
					text(c, label, 14, t.TextMuted)
					text(c, func() string {
						m := stats.Get()
						return [...]string{m.responses, m.cache, m.speed}[i]
					}, 16, t.Text)
				})
			}
		})
	})
}

func (v *View) usageGroups(c *ui.Context, report func() *usageDisplay) {
	keys := []string{"model", "provider", "project"}
	loading := func() bool { return report().dimension != report().mode }
	viewport.CardRow(c, true, false).Style(s.Padding(14, 16, 8, 16), s.MarginTop(14), s.When(func() bool { return loading() || len(report().groups) == 0 }, s.Radius(22))).Children(func() {
		viewport.Segments(c, []string{i18n.T("common_models"), i18n.T("usage_channels"), i18n.T("common_projects")}, func() int { return slices.Index(keys, report().mode) }, false, func(i int) {
			if v.usage.mode != keys[i] {
				v.usage.mode = keys[i]
				v.watchUsage()
			}
		})
		text(c, i18n.T("usage_loading"), 14, s.Palette.TextMuted).Style(s.PaddingY(8)).Hidden(func() bool { return !loading() })
	})
}

func drawGroup(c *ui.Context, last func() bool, group func() usageGroup) {
	t := &s.Palette
	viewport.CardRow(c, false, false).Style(s.Gap(7), s.Padding(9, 16), s.When(last, s.PaddingBottom(18), s.Radius(0, 0, 22, 22))).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Column().Style(flex, s.Gap(2)).Children(func() {
				text(c, func() string { return group().label }, 15, t.Text).Style(s.Width(s.Fill))
				text(c, func() string { return group().detail }, 14, t.TextMuted).Style(s.Width(s.Fill)).Hidden(func() bool { return group().detail == "" })
			})
			text(c, func() string { return group().value }, 15, t.Text).Style(s.Shrink(0))
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(5), s.Radius(3), s.Background(t.SurfaceHover)).Children(func() {
			ui.Box().Style(s.Height(5), s.Width(func() s.Length { return s.Percent(100 * group().ratio) }), s.Radius(3), s.Background(t.Accent))
		})
	})
}

func usageChart(c *ui.Context, report func() *usageDisplay) {
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(14)).Children(func() {
		card(c, func() {
			text(c, i18n.T("usage_token_trend"), 14, s.Palette.TextMuted)
			// The bars are one drawing. Only a changed series needs a repaint.
			trend := ui.NewMemoFunc(func() []int64 { return report().trend }, slices.Equal[[]int64])
			chart := ui.Box().Style(s.Width(s.Fill), s.Height(82))
			var peak int64
			ui.Effect(func() {
				trend.Get()
				peak = max(1, ui.Untrack(report).peak)
				chart.Repaint()
			})
			chart.Draw(func(p *ui.Painter, r ui.Rect) {
				points := trend.Peek()
				if len(points) == 0 {
					return
				}
				step := r.W / float32(len(points))
				width := max(1, step-min(4, step*.28))
				for i, n := range points {
					if n <= 0 {
						continue
					}
					h := max(2, r.H*float32(n)/float32(peak))
					p.Fill(ui.Rect{X: r.X + (float32(i)+.5)*step - width/2, Y: r.Y + r.H - h, W: width, H: h}, p.Theme().Accent.Alpha(.76), min(3, width/2))
				}
			})
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				text(c, func() string { return report().from }, 14, s.Palette.TextMuted)
				ui.Box().Style(s.Grow(1))
				text(c, func() string { return report().to }, 14, s.Palette.TextMuted)
			})
		})
	})
}
