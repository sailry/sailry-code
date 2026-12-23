package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], ".runtime/performance"); err != nil {
		fmt.Fprintln(os.Stderr, "perf:", err)
		os.Exit(1)
	}
}

func load(path string) (report, error) {
	var r report
	data, err := os.ReadFile(path)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(data, &r)
}

func run(ctx context.Context, args []string, root string) error {
	mode := "quick"
	if len(args) > 0 {
		mode, args = args[0], args[1:]
	}
	if mode == "baseline" || mode == "compare" || mode == "render" {
		if len(args) != 1 {
			return errors.New("specify quick, full or soak")
		}
		if _, err := preset(args[0], time.Second); err != nil {
			return err
		}
		dir := filepath.Join(root, args[0])
		r, err := load(filepath.Join(dir, "latest.json"))
		if err != nil {
			return err
		}
		if err = r.validate(); err != nil {
			return err
		}
		if r.Workload.Mode != args[0] {
			return errors.New("wrong mode in latest report")
		}
		if mode == "render" {
			return writeReport(dir, "report", r)
		}
		path := filepath.Join(dir, "baseline.json")
		if mode == "baseline" {
			if r.failed() {
				return errors.New("cannot accept a failed run")
			}
			fmt.Println("Accepting", r.Run, "as", path)
			return saveJSON(path, r)
		}
		base, err := load(path)
		if err != nil {
			return err
		}
		if err = r.compatible(base); err != nil {
			return err
		}
		r.Reference = base.Run
		for i := range r.Results {
			r.Results[i].evaluate(&base.Results[i])
			printResult(r.Results[i])
		}
		if err := writeReport(dir, "comparison", r); err != nil {
			return err
		}
		if r.failed() {
			return errors.New("performance regression")
		}
		return nil
	}
	flags := flag.NewFlagSet("perf", flag.ContinueOnError)
	duration := flags.Duration("duration", 30*time.Minute, "soak duration")
	profiles := flags.Bool("profiles", false, "also profile passing measured scenarios in a separate process")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	w, err := preset(mode, *duration)
	if err != nil {
		return err
	}
	r := report{Version: 1, Platform: runtime.GOOS + "/" + runtime.GOARCH, CPUs: runtime.NumCPU(), Toolchain: runtime.Version(), Workload: w, Run: time.Now().UTC().Format("20060102T150405.000000000Z")}
	dir, err := filepath.Abs(filepath.Join(root, mode))
	if err != nil {
		return err
	}
	base, err := load(filepath.Join(dir, "baseline.json"))
	switch {
	case err == nil:
		if err := r.compatible(base); err != nil {
			return err
		}
		r.Reference = base.Run
	case !errors.Is(err, os.ErrNotExist):
		return err
	default:
		fmt.Println("No accepted baseline; checking absolute budgets and test results only.")
	}
	runDir := filepath.Join(dir, "runs", r.Run)
	if err := os.MkdirAll(runDir, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "sailry-perf-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	binaries := map[string]binary{}
	fmt.Printf("%s %s %s | artifacts: %s\n", mode, r.Platform, r.Toolchain, runDir)
	for i, s := range w.suite() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		path := filepath.Join(runDir, s.Name)
		if err := os.Mkdir(path, 0700); err != nil {
			return err
		}
		b, ok := binaries[s.Pkg]
		if !ok {
			fmt.Println("Building", s.Pkg)
			location, err := os.MkdirTemp(tmp, "bin-")
			if err != nil {
				return err
			}
			log, err := os.Create(filepath.Join(path, "build.log"))
			if err != nil {
				return err
			}
			b = w.build(ctx, location, s.Pkg, log)
			log.Close()
			binaries[s.Pkg] = b
		}
		var old *result
		if r.Reference != "" {
			old = &base.Results[i]
		}
		fmt.Println("Running", s.Name)
		row := measure(ctx, b, s, w, path, old, *profiles)
		printResult(row)
		r.Results = append(r.Results, row)
		if err := saveJSON(filepath.Join(runDir, "results.json"), r); err != nil {
			return err
		}
	}
	if err := writeReport(dir, "report", r); err != nil {
		return err
	}
	if err := saveJSON(filepath.Join(dir, "latest.json"), r); err != nil {
		return err
	}
	if r.failed() {
		return errors.New("failure or confirmed regression; inspect the report and scenario logs")
	}
	return r.validate()
}

func measure(ctx context.Context, b binary, s scenario, w workload, path string, old *result, profiles bool) result {
	row := result{Name: s.Name, Tests: s.Tests}
	if b.err != nil {
		row.Error = "package build failed: " + b.err.Error()
		return row
	}
	samples, err := execute(ctx, b, s, w, path, "test", false)
	if err != nil {
		row.Error = err.Error()
	} else {
		row.Metrics = summarize(samples)
		row.evaluate(old)
		if row.status() == "fail" && w.Mode != "soak" {
			fmt.Println("Confirming budget overrun:", s.Name)
			again, err := execute(ctx, b, s, w, path, "confirmation", false)
			if err != nil {
				row.Error = "confirmation: " + err.Error()
			} else {
				row.Confirmation = summarize(again)
				row.evaluate(old)
			}
		}
	}
	if (row.status() == "fail" || profiles && len(s.Required) > 0) && ctx.Err() == nil {
		// Long soak traces grow with time. Replay a bounded excerpt, not another day.
		if w.Mode == "soak" {
			w.Duration = "15s"
		}
		fmt.Println("Collecting separate CPU, heap/allocations and trace:", s.Name)
		_, err := execute(ctx, b, s, w, path, "diagnostic", true)
		row.Profile = "cpu.pprof, heap.pprof, trace.out"
		if err != nil {
			row.Profile = "diagnostic rerun failed: " + err.Error()
		}
	}
	return row
}

func printResult(row result) {
	fmt.Printf("  %-12s %s %s\n", row.Name, row.status(), row.Error)
	for key, m := range row.Metrics {
		if m.Decision != "pass" {
			fmt.Printf("  %s %s p95=%.3f median=%.3f\n", m.Decision, key, m.P95, m.Median)
		}
	}
}
