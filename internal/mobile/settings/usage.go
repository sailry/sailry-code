package settings

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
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
	defer v.publishUsage()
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
				defer v.publishUsage()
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
					v.publish()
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

// Reasoning tokens are already part of the host's output count.
func tokenParts(metrics obj) [3]int64 {
	values := child(metrics, "tokens")
	input, output := max(0, integer(values["input"])), max(0, integer(values["output"]))
	reasoning := max(0, min(output, integer(values["reasoning"])))
	return [3]int64{input, output - reasoning, reasoning}
}

type usageMetrics struct {
	responses, cache, speed, cost, costLabel string
}

func usageStats(totals obj) usageMetrics {
	speed := child(totals, "throughput")
	tps, estimate, costLabel := "—", "—", i18n.T("usage_estimated_cost")
	if elapsed := integer(speed["elapsed_us"]); elapsed > 0 && integer(speed["responses"]) > 0 {
		tps = shortDecimal(1e6*float64(integer(speed["output_tokens"]))/float64(elapsed)) + " tok/s"
	}
	if cost := child(totals, "cost"); cost != nil {
		usd := integer(cost["usd_micros"])
		estimate = fmt.Sprintf("$%.2f", float64(usd)/1e6)
		if integer(cost["responses"]) < integer(totals["responses"]) {
			costLabel = i18n.T("usage_partial_cost")
		}
	}
	responses := fmt.Sprint(totals["responses"])
	for i := len(responses) - 3; i > 0; i -= 3 {
		responses = responses[:i] + "," + responses[i:]
	}
	return usageMetrics{responses, cacheRate(totals), tps, estimate, costLabel}
}

func usagePercent(ratio float64) string {
	switch {
	case ratio > 0 && ratio < .01:
		return "<1%"
	case ratio > .99 && ratio < 1:
		return ">99%"
	default:
		return fmt.Sprintf("%.0f%%", ratio*100)
	}
}

type usageGroup struct {
	label, detail, value string
	ratio                float32
}

func (u usage) groupValue(i int, total int64) usageGroup {
	g := u.groups[i]
	key := child(g, "key")
	label, detail := str(g, "name"), ""
	if key["kind"] == "model" {
		if id := str(child(key, "data"), "model"); id != "" && label != id {
			label, detail = id, label
		}
	}
	row := usageGroup{label: cmp.Or(label, i18n.T("usage_unassigned")), detail: detail, value: "—"}
	m := child(g, "metrics")
	if m["tokens"] != nil && total > 0 {
		ratio := max(0, min(1, float64(tokenTotal(m))/float64(total)))
		row.ratio, row.value = float32(ratio), usagePercent(ratio)
	}
	return row
}

// Lazy rows must see the same report as the group count that created them.
type usageDisplay struct {
	days                              int
	mode, dimension                   string
	loaded, active, known, incomplete bool
	total, peak                       int64
	parts                             [3]int64
	stats                             usageMetrics
	from, to                          string
	trend                             []int64
	groups                            []usageGroup
}

func (u usage) snapshot() *usageDisplay {
	totals := child(u.report, "totals")
	d := &usageDisplay{
		days: u.days, mode: u.mode, dimension: u.dimension,
		loaded: u.report != nil, active: integer(totals["responses"]) > 0,
	}
	if !d.active {
		return d
	}
	d.known = totals["tokens"] != nil
	d.incomplete = integer(totals["incomplete_token_responses"]) > 0
	d.total, d.parts, d.stats = tokenTotal(totals), tokenParts(totals), usageStats(totals)
	d.peak, d.trend, d.from, d.to = u.peak, u.trend, u.from, u.to
	if u.dimension == u.mode {
		d.groups = make([]usageGroup, len(u.groups))
		for i := range u.groups {
			d.groups[i] = u.groupValue(i, d.total)
		}
	}
	return d
}

func sameUsage(a, b *usageDisplay) bool {
	return a.days == b.days && a.mode == b.mode && a.dimension == b.dimension &&
		a.loaded == b.loaded && a.active == b.active && a.known == b.known && a.incomplete == b.incomplete &&
		a.total == b.total && a.parts == b.parts && a.stats == b.stats &&
		a.peak == b.peak && a.from == b.from && a.to == b.to &&
		slices.Equal(a.trend, b.trend) && slices.Equal(a.groups, b.groups)
}
