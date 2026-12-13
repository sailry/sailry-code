package settings

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type usage struct {
	days          int
	mode          string
	report        obj
	offset        int
	groups        []obj
	until, window int64
	dimension     string
	trend         []int64
	peak          int64
	from, to      string
}

// Match the host report's fixed viewer offset, including the active bucket.
func (u usage) query(now time.Time) protocol.UsageQuery {
	_, offset := now.Zone()
	width := 24 * time.Hour
	if u.days == 1 {
		width = 30 * time.Minute
	}
	shift := time.Duration(offset) * time.Second
	end := now.UTC().Add(shift).Truncate(width).Add(width - shift)
	q := protocol.DefaultUsageQuery()
	q.StartMs, q.EndMs = end.Add(-time.Duration(u.days)*24*time.Hour).UnixMilli(), end.UnixMilli()
	q.UtcOffsetMinutes = int32(offset / 60)
	q.Dimension = protocol.UsageDimension(u.mode)
	return q
}

func (v *View) watchUsage() {
	if v.stop != nil {
		v.stop()
	}
	q := v.usage.query(time.Now())
	v.usage.offset = int(q.UtcOffsetMinutes) * 60
	if q.EndMs != v.usage.until || q.EndMs-q.StartMs != v.usage.window {
		v.usage.report = nil
		v.usage.groups = nil
	}
	v.notice = ""
	if v.client == nil {
		v.usage.accept(sample(q, v.usage.days), q)
		return
	}
	ctx, cancel := context.WithCancel(v.ctx)
	v.stop = cancel
	go func() {
		err := v.client.Watch(ctx, obj{"query": wire.Encode(q)}, func(view obj) {
			if ctx.Err() != nil {
				return
			}
			v.post(func() {
				if ctx.Err() != nil {
					return
				}
				if report := child(view, "report"); report != nil {
					v.usage.accept(report, q)
				}
				v.notice = ""
				if view["error"] != nil || view["connected"] == false {
					v.notice = i18n.T("usage_unavailable")
				}
			})
		})
		if ctx.Err() == nil {
			v.post(func() {
				if ctx.Err() == nil {
					v.fail(err)
				}
			})
		}
	}()
}

func sample(q protocol.UsageQuery, days int) obj {
	count, width := days, int64(86400000)
	if days == 1 {
		count, width = 48, width/48
	}
	var points []obj
	var total int64
	metrics := func(n int64) obj {
		return obj{"responses": n, "tokens": obj{"input": n * 3500, "output": n * 1500, "cached_input": n * 2800, "reasoning": n * 400}, "cache_read_responses": n, "throughput": obj{"elapsed_us": n * 35714286, "output_tokens": 1500 * n, "responses": n}, "cost": obj{"responses": n, "usd_micros": n * 11500}}
	}
	for i := range count {
		n := int64((i*11+5)%17 + 1)
		total += n
		points = append(points, obj{"start_ms": q.StartMs + int64(i)*width, "metrics": metrics(n)})
	}
	labels := []string{"ChatGPT OAuth", i18n.T("demo_studio_api")}
	switch q.Dimension {
	case "project":
		labels = []string{i18n.T("demo_harbor_api"), "Lumen Web", i18n.T("demo_mobile_design")}
	case "model":
		labels = []string{"GPT-6.3", "GPT-6.3-Astra", "GPT-5"}
	}
	var groups []obj
	remaining := total
	for i, label := range labels {
		key := obj{"kind": string(q.Dimension)}
		if q.Dimension == "model" {
			key["data"] = obj{"model": label}
		}
		count := remaining
		if i+1 < len(labels) {
			count = total * []int64{55, 29}[i] / 100
		}
		remaining -= count
		groups = append(groups, obj{"key": key, "name": label, "metrics": metrics(count)})
	}
	return obj{"totals": metrics(total), "recent": points, "days": points, "groups": groups}
}

func compact(n int64) string {
	for i, scale := range []int64{1e12, 1e9, 1e6, 1000} {
		if n >= scale {
			return shortDecimal(float64(n)/float64(scale)) + []string{"T", "B", "M", "K"}[i]
		}
	}
	return fmt.Sprint(n)
}
func tokenTotal(metrics obj) int64 {
	t := child(metrics, "tokens")
	return integer(t["input"]) + integer(t["output"])
}

// Missing cache samples do not mean zero hits. Only complete coverage
// establishes the cached-input ratio.
func cacheRate(m obj) string {
	tokens := child(m, "tokens")
	input, cached, n := integer(tokens["input"]), integer(tokens["cached_input"]), integer(m["responses"])
	if n <= 0 || integer(m["cache_read_responses"]) != n || integer(m["incomplete_token_responses"]) != 0 || input <= 0 || tokens["cached_input"] == nil || cached < 0 || cached > input {
		return "—"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(cached)/float64(input))
}

// Prepare the chart and ranking when a report arrives. Repaints and
// scrolling never need to sort the host snapshot or recompute week buckets.
func (u *usage) accept(report obj, q protocol.UsageQuery) {
	u.report = report
	u.until, u.window, u.dimension = q.EndMs, q.EndMs-q.StartMs, string(q.Dimension)
	u.groups = slices.Clone(items(report, "groups"))
	slices.SortStableFunc(u.groups, func(a, b obj) int {
		return cmp.Compare(tokenTotal(child(b, "metrics")), tokenTotal(child(a, "metrics")))
	})
	u.peak, u.trend, u.from, u.to = 0, nil, "", ""
	points := items(u.report, "days")
	format := "01/02"
	if u.days == 1 {
		points = items(u.report, "recent")
		format = "15:04"
	}
	if len(points) == 0 {
		return
	}
	location := time.FixedZone("", u.offset)
	date := func(p obj) time.Time { return time.UnixMilli(integer(p["start_ms"])).In(location) }
	values := []int64{}
	previous := -1
	var peak int64
	for i, p := range points {
		_, week := date(p).ISOWeek()
		if i == 0 || u.days <= 30 || week != previous {
			values = append(values, 0)
		}
		previous = week
		values[len(values)-1] += tokenTotal(child(p, "metrics"))
		peak = max(peak, values[len(values)-1])
	}

	u.peak, u.trend = peak, values
	u.from, u.to = date(points[0]).Format(format), date(points[len(points)-1]).Format(format)
}

func shortDecimal(n float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", n), "0"), ".")
}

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

// Reasoning tokens are already part of the host's output count.
func tokenParts(metrics obj) [3]int64 {
	values := child(metrics, "tokens")
	input, output := max(0, integer(values["input"])), max(0, integer(values["output"]))
	reasoning := max(0, min(output, integer(values["reasoning"])))
	return [3]int64{input, output - reasoning, reasoning}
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
		speed := child(totals, "throughput")
		tps, estimate := "—", "—"
		if elapsed := integer(speed["elapsed_us"]); elapsed > 0 && integer(speed["responses"]) > 0 {
			tps = shortDecimal(1e6*float64(integer(speed["output_tokens"]))/float64(elapsed)) + " tok/s"
		}
		if cost := child(totals, "cost"); cost != nil {
			usd := integer(cost["usd_micros"])
			estimate = fmt.Sprintf("$%.2f", float64(usd)/1e6)
			if integer(cost["responses"]) < integer(totals["responses"]) {
				estimate = i18n.With("usage_partial", "estimate", estimate)
			}
		}
		for _, pair := range [][4]string{
			{i18n.T("usage_responses"), fmt.Sprint(totals["responses"]), i18n.T("usage_cache_hit_rate"), cacheRate(totals)},
			{i18n.T("usage_throughput"), tps, i18n.T("usage_estimated_cost"), estimate},
		} {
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
	g := u.groups[i]
	key := child(g, "key")
	label := str(g, "name")
	if key["kind"] == "model" {
		id := str(child(key, "data"), "model")
		if id != "" && label != id {
			label = strings.TrimSpace(id + "  " + label)
		}
	}
	label = first(label, i18n.T("usage_unassigned"))
	total := tokenTotal(child(u.report, "totals"))
	m := child(g, "metrics")
	value := "—"
	ratio := float32(0)
	if m["tokens"] != nil && total > 0 {
		ratio = max(0, min(1, float32(tokenTotal(m))/float32(total)))
		value = fmt.Sprintf("%.0f%%", ratio*100)
	}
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
