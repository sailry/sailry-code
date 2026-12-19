//go:build mygo1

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
		ui.DynamicOn(v.signals.report.Get, func(u *usage) {
			if u.report == nil {
				ui.Show(func() bool { return v.signals.notice.Get() == "" }, func() {
					text(c, i18n.T("usage_loading"), 15, s.Palette.TextMuted).Style(s.TextAlign(s.Center), s.PaddingY(16))
				})
				return
			}
			if integer(child(u.report, "totals")["responses"]) == 0 {
				label, next := i18n.T("usage_last_7_days"), 7
				if u.days == 7 {
					label, next = i18n.T("usage_last_30_days"), 30
				}
				empty(c, chartIcon, i18n.T("usage_no_activity_in_this_period"), label, func() { index.Set(slices.Index(days, next)); v.usage.days = next; v.watchUsage() })
				return
			}
			count := len(u.groups)
			if u.dimension != u.mode {
				count = 0
			}
			n := count + 2
			if u.peak > 0 {
				n++
			}
			rows := make([]int, n)
			for i := range rows {
				rows[i] = i
			}
			list := ui.List(rows, func(i int) int { return i }, func(i int, _ ui.ListRow) {
				switch i {
				case 0:
					u.usageSummary(c)
				case 1:
					v.usageGroups(c, count)
				case count + 2:
					u.chart(c)
				default:
					u.group(c, i-2, count)
				}
			})
			viewport.Fade(c, list.Element, scroll, 0).Style(fillBody)
		})
	})
}
func usageColor(t *ui.Theme, i int) s.Color {
	return []s.Color{t.Accent, t.Success, t.Accent.Mix(t.Danger, .38), t.Warning}[i%4]
}
func (u usage) usageSummary(c *ui.Context) {
	t := &s.Palette
	totals := child(u.report, "totals")
	total := tokenTotal(totals)
	card(c, func() {
		text(c, i18n.T("usage_total_tokens"), 14, t.TextMuted)
		amount := "—"
		if totals["tokens"] != nil {
			amount = compact(total)
		}
		text(c, amount, 31, t.Text)
		if total > 0 {
			parts := tokenParts(totals)
			ui.Row().Style(s.Width(s.Fill), s.Height(9), s.Gap(3)).Children(func() {
				for i, n := range parts {
					if n != 0 {
						ui.Box().Style(s.Grow(float32(n)), s.Basis(0), s.Height(9), s.Radius(5), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
					}
				}
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Gap(7)).Children(func() {
				for i, name := range []string{i18n.T("usage_input"), i18n.T("usage_output"), i18n.T("model_reasoning")} {
					ui.Row().Style(s.Align(s.Center), s.Gap(5)).Label(name + " " + fmt.Sprint(parts[i])).Children(func() {
						ui.Box().Style(s.Size(7), s.Radius(4), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
						text(c, fmt.Sprintf("%s %.0f%%", name, 100*float64(parts[i])/float64(total)), 14, t.TextMuted)
					})
				}
			})
		}
		if integer(totals["incomplete_token_responses"]) > 0 {
			ui.Text(i18n.T("usage_token_data_missing")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
		}
		ui.Column().Style(s.Width(s.Fill), s.PaddingY(12)).Children(separator)
		for _, pair := range usageStats(totals) {
			ui.Row().Style(s.Width(s.Fill), s.PaddingY(5), s.Gap(10)).Children(func() {
				for i := 0; i < 4; i += 2 {
					ui.Column().Style(flex, s.Gap(8)).Children(func() {
						text(c, pair[i], 14, t.TextMuted)
						ui.Text(pair[i+1]).Style(s.FontSize(21), s.TextColor(t.Text))
					})
				}
			})
		}
	})
}
func (v *View) usageGroups(c *ui.Context, n int) {
	u := &v.usage
	keys := []string{"model", "provider", "project"}
	viewport.CardRow(c, true, n == 0).Style(s.Padding(16, 16, 8, 16), s.MarginTop(14)).Children(func() {
		viewport.Segments(c, []string{i18n.T("common_models"), i18n.T("usage_channels"), i18n.T("common_projects")}, slices.Index(keys, u.mode), false, func(i int) {
			if u.mode != keys[i] {
				u.mode = keys[i]
				v.watchUsage()
			}
		})
		if n == 0 && u.mode != u.dimension {
			text(c, i18n.T("usage_loading"), 14, s.Palette.TextMuted).Style(s.PaddingY(8))
		}
	})
}
func (u usage) group(c *ui.Context, i, n int) {
	t := &s.Palette
	label, value, ratio := u.groupValue(i)
	pad := float32(7)
	if i == n-1 {
		pad = 16
	}
	viewport.CardRow(c, false, i == n-1).Style(s.Gap(8), s.Padding(7, 16, pad, 16)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() { text(c, label, 15, t.Text).Style(flex); text(c, value, 14, t.TextMuted) })
		ui.Row().Style(s.Width(s.Fill), s.Height(9), s.Radius(5), s.Background(t.SurfaceHover)).Children(func() {
			if ratio > 0 {
				ui.Box().Style(s.Height(9), s.Width(s.Percent(100*ratio)), s.Radius(5), s.Background(func() s.Color { return usageColor(c.Theme(), i) }))
			}
		})
	})
}
func (u usage) chart(c *ui.Context) {
	ui.Column().Style(s.Width(s.Fill), s.PaddingY(14)).Children(func() {
		card(c, func() {
			text(c, i18n.T("usage_token_trend"), 14, s.Palette.TextMuted)
			ui.Row().Style(s.Width(s.Fill), s.Height(82), s.Align(s.End), s.Gap(2)).Children(func() {
				for _, n := range u.trend {
					ui.Box().Style(flex, s.Height(max(2, 80*float32(n)/float32(u.peak))), s.Radius(3), s.Background(s.Palette.Accent.Alpha(.76)))
				}
			})
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				text(c, u.from, 14, s.Palette.TextMuted)
				ui.Box().Style(s.Grow(1))
				text(c, u.to, 14, s.Palette.TextMuted)
			})
		})
	})
}
