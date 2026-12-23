package main

import (
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOnlySoakExcludesInspectorHistory(t *testing.T) {
	for mode, want := range map[string]string{"quick": "", "full": "", "soak": "mygo_noinspector"} {
		w, err := preset(mode, time.Minute)
		if err != nil || w.BuildTags != want {
			t.Fatalf("%s build tags = %q, want %q (error %v)", mode, w.BuildTags, want, err)
		}
	}
}

func TestMeasurementsRequireCompleteRuns(t *testing.T) {
	s := scenario{Name: "fixture", Tests: []string{"TestSample"}, Required: map[string]int{"switch_ms": 2}}
	const pass = "--- PASS: TestSample (0.01s)\n"
	const value = "    sample_test.go:12: PERF switch_ms 10.5\n"
	for _, log := range []string{value + value, pass, value + pass, value + value + "    --- SKIP: TestSample/hidden\n" + pass, strings.Replace(value, "10.5", "NaN", 1) + value + pass} {
		if _, err := parse(strings.NewReader(log), s); err == nil {
			t.Fatalf("accepted incomplete run: %s", log)
		}
	}
	data, err := parse(strings.NewReader(value+value+pass), s)
	if err != nil || len(data["switch_ms"]) != 2 {
		t.Fatalf("%v %v", data, err)
	}
}

func TestBudgetConfirmation(t *testing.T) {
	samples := []float64{20, 1, 19, 2, 18, 3, 17, 4, 16, 5, 15, 6, 14, 7, 13, 8, 12, 9, 11, 10}
	r := result{Metrics: summarize(map[string][]float64{"switch_ms": samples})}
	m := r.Metrics["switch_ms"]
	if m.Median != 10.5 || m.P95 != 19 || m.Max != 20 {
		t.Fatal(m)
	}
	old := result{Metrics: map[string]metric{"switch_ms": {Count: 20, Median: 4}}}
	r.evaluate(&old)
	if r.status() != "fail" {
		t.Fatal("relative regression missed")
	}
	r.Confirmation = map[string]metric{"switch_ms": {Count: 20, Median: 5, P95: 7}}
	r.evaluate(&old)
	if r.status() != "warn" {
		t.Fatal("did not distinguish one-off spike")
	}
	r.Confirmation = r.Metrics
	r.evaluate(&old)
	if r.status() != "fail" {
		t.Fatal("repeat regression not rejected")
	}
	if grade("switch_ms", metric{P95: 301}, nil) != "fail" || grade("idle_cpu_percent", metric{P95: 7}, nil) != "warn" {
		t.Fatal("absolute budgets not applied")
	}
	if grade("history_alloc_bytes", metric{Median: 120000}, &metric{Median: 100000}) != "fail" {
		t.Fatal("allocation regression missed")
	}
}

func TestStreamingAllocationBudgets(t *testing.T) {
	for _, tc := range []struct {
		key   string
		limit float64
	}{{"steady_alloc_bytes", 512 << 10}, {"switch_alloc_bytes", 2 << 20}, {"peak_alloc_bytes", 4 << 20}} {
		m := metric{Median: 150 << 10, P95: tc.limit + 1}
		if grade(tc.key, m, nil) != "fail" {
			t.Errorf("%s: small typical frames masked a tail regression", tc.key)
		}
		m.P95--
		if grade(tc.key, m, nil) != "warn" {
			t.Errorf("%s: wrong threshold boundary", tc.key)
		}
	}
	for _, mode := range []string{"quick", "full"} {
		w, _ := preset(mode, 0)
		for _, s := range w.suite() {
			if s.Name == "streaming" && (s.Required["switch_alloc_bytes"] != w.Frames/15 || s.Required["steady_alloc_bytes"] != w.Frames/30*26 || s.Required["peak_alloc_bytes"] != 1) {
				t.Errorf("%s: incomplete allocation coverage: %v", mode, s.Required)
			}
		}
	}
}

func TestBaselineWorkflow(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "quick")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	w, _ := preset("quick", 0)
	r := report{Version: 1, Run: "baseline", Workload: w, CPUs: 2, Platform: "test", Toolchain: "go"}
	for _, s := range w.suite() {
		row := result{Name: s.Name, Tests: s.Tests, Metrics: map[string]metric{}}
		for k, n := range s.Required {
			row.Metrics[k] = metric{Count: n, Median: 10, P95: 10, Max: 10}
		}
		row.evaluate(nil)
		r.Results = append(r.Results, row)
	}
	write := func() {
		t.Helper()
		if err := saveJSON(filepath.Join(dir, "latest.json"), r); err != nil {
			t.Fatal(err)
		}
	}
	check := func(action string, fail bool) {
		t.Helper()
		err := run(t.Context(), []string{action, "quick"}, root)
		if (err != nil) != fail {
			t.Fatalf("%s: %v", action, err)
		}
	}
	write()
	check("compare", true)
	check("baseline", false)
	r.Run = "new"
	write()
	check("compare", false)
	data, err := os.ReadFile(filepath.Join(dir, "comparison.html"))
	if err != nil || !strings.Contains(html.UnescapeString(string(data)), "<td>10.000</td><td>+0.0%</td>") || strings.Contains(string(data), "%!") {
		t.Fatalf("bad comparison HTML: %v", err)
	}
	r.CPUs++
	write()
	check("compare", true)
	r.CPUs--
	r.Results[0].Metrics["switch_ms"] = metric{Count: 10, Median: 25, P95: 30, Max: 40}
	write()
	check("compare", true)
	r.Results[0].Error = "synthetic failure"
	write()
	check("baseline", true)
	r.Results = r.Results[1:]
	write()
	check("baseline", true)
}

// Run in an isolated subprocess to test actual profiling without forcing a
// regression in any of the application workloads.
func TestPerfRunnerProbe(t *testing.T) {
	if os.Getenv("PERF_RUNNER_PROBE") != "1" {
		t.Skip("subprocess only")
	}
	t.Log("PERF switch_ms 400.000000")
}
func TestConfirmedFailureProducesDiagnostics(t *testing.T) {
	t.Setenv("PERF_RUNNER_PROBE", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	w, _ := preset("quick", 0)
	r := measure(t.Context(), binary{path: exe, dir: dir}, scenario{Name: "probe", Tests: []string{"TestPerfRunnerProbe"}, Required: map[string]int{"switch_ms": 1}}, w, dir, nil, false)
	if r.status() != "fail" || r.Confirmation["switch_ms"].P95 != 400 || r.Error != "" {
		t.Fatalf("unexpected result: %+v", r)
	}
	for _, name := range []string{"test.log", "confirmation.log", "diagnostic.log", "cpu.pprof", "heap.pprof", "trace.out"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	if _, err := preset("soak", -time.Second); err == nil {
		t.Fatal("accepted negative duration")
	}
}
