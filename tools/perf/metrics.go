package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type limit struct{ Warn, Fail float64 }

// Initial, deliberately coarse desktop budgets. These are tester frames, not
// compositor timings. Relative checks need both a percentage and a noise floor.
var budgets = map[string]limit{
	"cold_open_ms": {500, 1000}, "switch_ms": {100, 300},
	// Frequent cheap deltas must not dilute the cost of leaving and returning.
	"steady_alloc_bytes": {384 << 10, 512 << 10}, "switch_alloc_bytes": {1536 << 10, 2 << 20},
	"peak_alloc_bytes": {3 << 20, 4 << 20},
	"frame_ms":         {25, 50}, "stream_frame_ms": {25, 50}, "visible_frame_ms": {25, 50},
	"git_review_ms": {500, 1500}, "git_status_ms": {500, 1500}, "git_diff_ms": {500, 1500},
	"heap_growth_bytes": {30 << 20, 50 << 20}, "goroutine_growth_count": {10, 20},
	"idle_alloc_bytes_per_sec": {3 << 20, 5 << 20}, "idle_cpu_percent": {5, 10},
}

type metric struct {
	Count            int
	Median, P95, Max float64
	Baseline         *float64 `json:",omitempty"`
	Decision         string
}

type result struct {
	Name         string
	Tests        []string
	Metrics      map[string]metric
	Error        string            `json:",omitempty"`
	Confirmation map[string]metric `json:",omitempty"`
	Profile      string            `json:",omitempty"`
}

type report struct {
	Version             int
	Platform, Toolchain string
	CPUs                int
	Workload            workload
	Run                 string
	Reference           string `json:",omitempty"`
	Results             []result
}

func summarize(values map[string][]float64) map[string]metric {
	out := map[string]metric{}
	for key, x := range values {
		if len(x) == 0 {
			continue
		}
		slices.Sort(x)
		n := len(x)
		out[key] = metric{Count: n, Median: (x[(n-1)/2] + x[n/2]) / 2, P95: x[(95*n-1)/100], Max: x[n-1]}
	}
	return out
}

func grade(key string, m metric, old *metric) string {
	status := "pass"
	if budget, ok := budgets[key]; ok {
		if m.P95 > budget.Fail {
			return "fail"
		}
		if m.P95 > budget.Warn {
			status = "warn"
		}
	}
	if old == nil || strings.HasPrefix(key, "process_") {
		return status
	}
	// Judge typical cost separately from the absolute tail budget. Do not gate
	// scheduler counters or a single cold-start timing on small relative changes.
	var threshold float64
	switch {
	case strings.Contains(key, "alloc_bytes"):
		threshold = math.Max(8192, old.Median*.15)
	case strings.HasSuffix(key, "_ms") && m.Count >= 3 && old.Count >= 3:
		threshold = math.Max(5, old.Median*.20)
	case key == "requests_per_switch":
		threshold = math.Max(1, old.Median*.2)
	default:
		return status
	}
	if m.Median-old.Median > threshold {
		return "fail"
	}
	return status
}

func (r *result) evaluate(old *result) {
	for key, m := range r.Metrics {
		var ref *metric
		m.Baseline = nil
		if old != nil {
			if before, ok := old.Metrics[key]; ok {
				ref = &before
				m.Baseline = &before.Median
			}
		}
		m.Decision = grade(key, m, ref)
		if m.Decision == "fail" && r.Confirmation != nil {
			if retry, ok := r.Confirmation[key]; ok && grade(key, retry, ref) != "fail" {
				m.Decision = "warn"
			}
		}
		r.Metrics[key] = m
	}
}
func (r result) status() string {
	if r.Error != "" {
		return "fail"
	}
	status := "pass"
	for _, m := range r.Metrics {
		if m.Decision == "fail" {
			return "fail"
		}
		if m.Decision == "warn" {
			status = "warn"
		}
	}
	return status
}
func (r report) failed() bool {
	for _, s := range r.Results {
		if s.status() == "fail" {
			return true
		}
	}
	return false
}

func (r report) validate() error {
	suite := r.Workload.suite()
	if r.Version != 1 || len(r.Results) != len(suite) {
		return fmt.Errorf("incomplete or incompatible report")
	}
	for i, s := range suite {
		got := r.Results[i]
		if got.Name != s.Name || !slices.Equal(got.Tests, s.Tests) || got.Error != "" {
			return fmt.Errorf("missing or failed scenario: %s", s.Name)
		}
		for k, n := range s.Required {
			if got.Metrics[k].Count < n {
				return fmt.Errorf("missing metric %s/%s", s.Name, k)
			}
		}
	}
	return nil
}
func (r report) compatible(base report) error {
	if err := base.validate(); err != nil {
		return err
	}
	if base.failed() || r.Version != base.Version || r.Workload != base.Workload || r.Platform != base.Platform || r.CPUs != base.CPUs || r.Toolchain != base.Toolchain {
		return fmt.Errorf("incompatible baseline: use the same mode, scale, platform, CPU count and Go version")
	}
	return nil
}
