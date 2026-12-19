//go:build !mygo1

package settings

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (*View) publishUsage() {}

func (v *View) showUsage(c *ui.Context) {
	t, u := c.Theme(), &v.usage
	days := []int{1, 7, 30, 90, 365}
	labels := []string{"24h", i18n.T("usage_week"), i18n.T("usage_month"), i18n.T("usage_quarter"), i18n.T("usage_year")}
	segments(c, labels, slices.Index(days, u.days), func(i int) { u.days = days[i]; v.watchUsage() })
	if u.report == nil {
		if v.notice == "" {
			text(c, i18n.T("usage_loading"), 15, t.TextMuted).TextAlign(ui.Center).PaddingY(16)
		}
		return
	}
	if integer(child(u.report, "totals")["responses"]) == 0 {
		label, next := i18n.T("usage_last_7_days"), 7
		if u.days == 7 {
			label, next = i18n.T("usage_last_30_days"), 30
		}
		empty(c, chartIcon, i18n.T("usage_no_activity_in_this_period"), label, func() { u.days = next; v.watchUsage() })
		return
	}
	// Both cards share one scroll. Only visible ranking rows are built,
	// including when a computer has hundreds of projects.
	count := len(u.groups)
	if u.dimension != u.mode {
		count = 0
	}
	n := count + 2
	if u.peak > 0 {
		n++
	}
	viewport.Fade(c, ui.List(c.Key(u.days), nil, n, func(i int) {
		switch i {
		case 0:
			v.usageSummary(c)
		case 1:
			v.usageGroups(c, count)
		case count + 2:
			u.chart(c)
		default:
			u.group(c, i-2, count)
		}
	}), nil, 0).FillWidth().Grow(1).Basis(0)
}

func usageColor(t *ui.Theme, i int) ui.Color {
	return []ui.Color{t.Accent, t.Success, t.Accent.Mix(t.Danger, .38), t.Warning}[i%4]
}

func (v *View) usageSummary(c *ui.Context) {
	t := c.Theme()
	totals := child(v.usage.report, "totals")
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
			ui.Row(c).FillWidth().Height(9).Gap(3).Children(func() {
				for i, n := range parts {
					if n != 0 {
						ui.Box(c).Grow(float32(n)).Basis(0).Height(9).Radius(5).Background(usageColor(t, i))
					}
				}
			})
			ui.Row(c).FillWidth().Wrap().Justify(ui.SpaceBetween).Gap(7).Children(func() {
				for i, name := range []string{i18n.T("usage_input"), i18n.T("usage_output"), i18n.T("model_reasoning")} {
					ui.Row(c.Key(i)).AlignItems(ui.Center).Gap(5).Label(name + " " + fmt.Sprint(parts[i])).Children(func() {
						ui.Box(c).Size(7, 7).Radius(4).Background(usageColor(t, i))
						text(c, fmt.Sprintf("%s %.0f%%", name, 100*float64(parts[i])/float64(total)), 14, t.TextMuted)
					})
				}
			})
		}
		if integer(totals["incomplete_token_responses"]) > 0 {
			ui.Text(c, i18n.T("usage_token_data_missing")).FontSize(14).TextColor(t.TextMuted)
		}
		ui.Column(c).FillWidth().PaddingY(12).Children(func() { separator(c) })
		for _, pair := range usageStats(totals) {
			ui.Row(c).FillWidth().PaddingY(5).Gap(10).Children(func() {
				for i := 0; i < 4; i += 2 {
					ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
						text(c, pair[i], 14, t.TextMuted)
						ui.Text(c, pair[i+1]).FontSize(21).TextColor(t.Text)
					})
				}
			})
		}
	})
}

func (v *View) usageGroups(c *ui.Context, n int) {
	u, t := &v.usage, c.Theme()
	keys := []string{"model", "provider", "project"}
	last := float32(0)
	if n == 0 {
		last = 22
	}
	ui.Column(c).FillWidth().Padding(16, 16, 8, 16).Margin(14, 0, 0, 0).Background(t.Surface).Radius(22, 22, last, last).Children(func() {
		segments(c, []string{i18n.T("common_models"), i18n.T("usage_channels"), i18n.T("common_projects")}, slices.Index(keys, u.mode), func(i int) {
			u.mode = keys[i]
			v.watchUsage()
		})
		if n == 0 && u.mode != u.dimension {
			text(c, i18n.T("usage_loading"), 14, t.TextMuted).PaddingY(8)
		}
	})
}

func (u usage) group(c *ui.Context, i, n int) {
	t := c.Theme()
	label, value, ratio := u.groupValue(i)
	last, pad := float32(0), float32(7)
	if i == n-1 {
		last, pad = 22, 16
	}
	ui.Column(c).FillWidth().Gap(8).Padding(7, 16, pad, 16).Background(t.Surface).Radius(0, 0, last, last).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			text(c, label, 15, t.Text).Grow(1).Basis(0)
			text(c, value, 14, t.TextMuted)
		})
		ui.Row(c).FillWidth().Height(9).Radius(5).Background(t.SurfaceHover).Children(func() {
			if ratio > 0 {
				ui.Box(c).Height(9).WidthPercent(100 * ratio).Radius(5).Background(usageColor(t, i))
			}
		})
	})
}

func (u usage) chart(c *ui.Context) {
	ui.Column(c).FillWidth().PaddingY(14).Children(func() {
		card(c, func() {
			text(c, i18n.T("usage_token_trend"), 14, c.Theme().TextMuted)
			ui.Row(c).FillWidth().Height(82).AlignItems(ui.End).Gap(2).Children(func() {
				for i, n := range u.trend {
					ui.Box(c.Key(i)).Basis(0).Grow(1).Height(max(2, 80*float32(n)/float32(u.peak))).Radius(3).Background(c.Theme().Accent.Alpha(.76))
				}
			})
			ui.Row(c).FillWidth().Children(func() {
				text(c, u.from, 14, c.Theme().TextMuted)
				ui.Box(c).Grow(1)
				text(c, u.to, 14, c.Theme().TextMuted)
			})
		})
	})
}
