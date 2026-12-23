package settings

import (
	"fmt"

	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Lazy rows must see the same report as the group count that created them.
func (u usage) snapshot() *usage { return &u }

func (v *View) publishUsage() {
	v.publish()
	if b := v.signals; b != nil {
		b.report.Set(v.usage.snapshot())
	}
}
func (v *View) showUsage(c *ui.Context) {
	days := []int{1, 7, 30, 90, 365}
	labels := []string{"24h", i18n.T("usage_week"), i18n.T("usage_month"), i18n.T("usage_quarter"), i18n.T("usage_year")}
	index := ui.NewSignal(slices.Index(days, v.usage.days))
	viewport.Segments(c, labels, index.Get, false, func(i int) {
		if index.Peek() != i {
			index.Set(i)
			v.usage.days = days[i]
			v.watchUsage()
		}
	})
	ui.DynamicOn(index.Get, func(int) {
		scroll := ui.NewScrollState()
		report := v.signals.report
		type content struct{ loaded, active bool }
		ui.DynamicOn(func() content {
			u := report.Get()
			return content{u.report != nil, integer(child(u.report, "totals")["responses"]) != 0}
		}, func(state content) {
			if !state.loaded {
				ui.Show(func() bool { return v.signals.notice.Get() == "" }, func() {
					text(c, i18n.T("usage_loading"), 15, s.Palette.TextMuted).Style(s.TextAlign(s.Center), s.PaddingY(16))
				})
				return
			}
			if !state.active {
				label, next := i18n.T("usage_last_7_days"), 7
				if v.usage.days == 7 {
					label, next = i18n.T("usage_last_30_days"), 30
				}
				empty(c, chartIcon, i18n.T("usage_no_activity_in_this_period"), label, func() { index.Set(slices.Index(days, next)); v.usage.days = next; v.watchUsage() })
				return
			}
			v.usageRows(c, scroll)
		})
	})
}

// A report may be replayed on reconnect or delivered alongside a notice.
// Keep the list and unchanged rows mounted as the host updates the numbers.
func (v *View) usageRows(c *ui.Context, scroll *ui.ScrollState) {
	report := v.signals.report
	const summary, controls, chart = -1, -2, -3
	type layout struct {
		count int
		trend bool
	}
	shape := ui.NewMemo(func() layout {
		u := report.Get()
		n := len(u.groups)
		if u.dimension != u.mode {
			n = 0
		}
		return layout{n, u.peak > 0}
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
			type options struct {
				mode           string
				empty, loading bool
			}
			ui.DynamicOn(func() options {
				u := report.Get()
				return options{u.mode, shape.Get().count == 0, u.dimension != u.mode}
			}, func(opts options) { v.usageGroups(c, opts.empty, opts.loading) })
		case chart:
			usageChart(c, report.Get)
		default:
			group := ui.NewMemo(func() usageGroup {
				u := report.Get()
				if i >= len(u.groups) || u.dimension != u.mode {
					return usageGroup{}
				}
				label, value, ratio := u.groupValue(i)
				return usageGroup{label, value, ratio}
			})
			ui.DynamicOn(func() bool { return i == shape.Get().count-1 }, func(last bool) {
				drawGroup(c, i, last, group.Get)
			})
		}
	})
	viewport.Fade(c, list.Element, scroll, 0).Style(fillBody)
}

func usageColor(t *ui.Theme, i int) s.Color {
	return []s.Color{t.Accent, t.Success, t.Accent.Mix(t.Danger, .38), t.Warning}[i%4]
}
func usageSummary(c *ui.Context, report func() *usage) {
	t := &s.Palette
	totals := func() obj { return child(report().report, "totals") }
	total := ui.NewMemo(func() int64 { return tokenTotal(totals()) })
	parts := ui.NewMemo(func() [3]int64 { return tokenParts(totals()) })
	stats := ui.NewMemo(func() [2][4]string { return usageStats(totals()) })
	card(c, func() {
		text(c, i18n.T("usage_total_tokens"), 14, t.TextMuted)
		text(c, func() string {
			if totals()["tokens"] == nil {
				return "—"
			}
			return compact(total.Get())
		}, 31, t.Text)
		ui.Show(func() bool { return total.Get() > 0 }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(9), s.Gap(3)).Children(func() {
				for i := range 3 {
					ui.Show(func() bool { return parts.Get()[i] != 0 }, func() {
						ui.Box().Style(s.Grow(func() float32 { return float32(parts.Get()[i]) }), s.Basis(0), s.Height(9), s.Radius(5), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
					})
				}
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Gap(7)).Children(func() {
				for i, name := range []string{i18n.T("usage_input"), i18n.T("usage_output"), i18n.T("model_reasoning")} {
					ui.Row().Style(s.Align(s.Center), s.Gap(5)).Label(func() string { return name + " " + fmt.Sprint(parts.Get()[i]) }).Children(func() {
						ui.Box().Style(s.Size(7), s.Radius(4), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
						text(c, func() string {
							return fmt.Sprintf("%s %.0f%%", name, 100*float64(parts.Get()[i])/float64(max(1, total.Get())))
						}, 14, t.TextMuted)
					})
				}
			})
		})
		ui.Show(func() bool { return integer(totals()["incomplete_token_responses"]) > 0 }, func() {
			ui.Text(i18n.T("usage_token_data_missing")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
		})
		ui.Column().Style(s.Width(s.Fill), s.PaddingY(12)).Children(separator)
		for row := range 2 {
			ui.Row().Style(s.Width(s.Fill), s.PaddingY(5), s.Gap(10)).Children(func() {
				for i := 0; i < 4; i += 2 {
					ui.Column().Style(flex, s.Gap(8)).Children(func() {
						text(c, func() string { return stats.Get()[row][i] }, 14, t.TextMuted)
						ui.Text(func() string { return stats.Get()[row][i+1] }).Style(s.FontSize(21), s.TextColor(t.Text))
					})
				}
			})
		}
	})
}
func (v *View) usageGroups(c *ui.Context, empty, loading bool) {
	u := &v.usage
	keys := []string{"model", "provider", "project"}
	viewport.CardRow(c, true, empty).Style(s.Padding(16, 16, 8, 16), s.MarginTop(14)).Children(func() {
		viewport.Segments(c, []string{i18n.T("common_models"), i18n.T("usage_channels"), i18n.T("common_projects")}, slices.Index(keys, u.mode), false, func(i int) {
			if u.mode != keys[i] {
				u.mode = keys[i]
				v.watchUsage()
			}
		})
		if loading {
			text(c, i18n.T("usage_loading"), 14, s.Palette.TextMuted).Style(s.PaddingY(8))
		}
	})
}

type usageGroup struct {
	label, value string
	ratio        float32
}

func drawGroup(c *ui.Context, i int, last bool, group func() usageGroup) {
	t := &s.Palette
	pad := float32(7)
	if last {
		pad = 16
	}
	viewport.CardRow(c, false, last).Style(s.Gap(8), s.Padding(7, 16, pad, 16)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
			text(c, func() string { return group().label }, 15, t.Text).Style(flex)
			text(c, func() string { return group().value }, 14, t.TextMuted)
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(9), s.Radius(5), s.Background(t.SurfaceHover)).Children(func() {
			ui.Box().Style(s.Height(9), s.Width(func() s.Length { return s.Percent(100 * group().ratio) }), s.Radius(5), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
		})
	})
}

func usageChart(c *ui.Context, report func() *usage) {
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(14)).Children(func() {
		card(c, func() {
			text(c, i18n.T("usage_token_trend"), 14, s.Palette.TextMuted)
			ui.Row().Style(s.Width(s.Fill), s.Height(82), s.Align(s.End), s.Gap(2)).Children(func() {
				ui.DynamicOn(func() int { return len(report().trend) }, func(count int) {
					for i := range count {
						ui.Box().Style(flex, s.Height(func() float32 {
							u := report()
							if i >= len(u.trend) || u.peak == 0 {
								return 0
							}
							return max(2, 80*float32(u.trend[i])/float32(u.peak))
						}), s.Radius(3), s.Background(s.Palette.Accent.Alpha(.76)))
					}
				})
			})
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				text(c, func() string { return report().from }, 14, s.Palette.TextMuted)
				ui.Box().Style(s.Grow(1))
				text(c, func() string { return report().to }, 14, s.Palette.TextMuted)
			})
		})
	})
}
