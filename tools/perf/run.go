package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type binary struct {
	path, dir string
	err       error
}

// Build once per package. Setup/build time is never attributed to a scenario.
func (w workload) build(ctx context.Context, tmp, pkg string, log io.Writer) binary {
	list := exec.CommandContext(ctx, "go", "list", "-f", "{{.Dir}}", pkg)
	list.Stderr = log
	dir, err := list.Output()
	if err != nil {
		return binary{err: err}
	}
	path := filepath.Join(tmp, "suite.test")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	args := []string{"test", "-c", "-o", path}
	if w.BuildTags != "" {
		args = append(args, "-tags="+w.BuildTags)
	}
	cmd := exec.CommandContext(ctx, "go", append(args, pkg)...)
	cmd.Stdout, cmd.Stderr = log, log
	return binary{path, strings.TrimSpace(string(dir)), cmd.Run()}
}

var metricLine = regexp.MustCompile(`^\s*\S+\.go:[0-9]+: PERF ([a-z][a-z0-9_]*) (\S+)\s*$`)

func parse(r io.Reader, s scenario) (map[string][]float64, error) {
	values := map[string][]float64{}
	passed := map[string]bool{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 4<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "--- PASS: ") {
			fields := strings.Fields(line)
			if len(fields) > 2 {
				passed[fields[2]] = true
			}
		}
		if strings.HasPrefix(strings.TrimSpace(line), "--- SKIP:") {
			return nil, fmt.Errorf("skipped test: %s", strings.TrimSpace(line))
		}
		match := metricLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		number, err := strconv.ParseFloat(match[2], 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("invalid metric %s", match[1])
		}
		values[match[1]] = append(values[match[1]], number)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	for _, name := range s.Tests {
		if !passed[name] {
			return nil, fmt.Errorf("missing PASS for %s; check Harness revision and tags", name)
		}
	}
	for name, n := range s.Required {
		if len(values[name]) < n {
			return nil, fmt.Errorf("%s has %d samples; expected at least %d", name, len(values[name]), n)
		}
	}
	return values, nil
}

func execute(ctx context.Context, b binary, s scenario, w workload, dir, attempt string, profile bool) (map[string][]float64, error) {
	if b.err != nil {
		return nil, b.err
	}
	limit := 3 * time.Minute
	if w.Mode == "soak" {
		d, _ := time.ParseDuration(w.Duration)
		limit += d
	}
	if w.Mode == "full" {
		limit = 6 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, limit+15*time.Second)
	defer cancel()
	log, err := os.Create(filepath.Join(dir, attempt+".log"))
	if err != nil {
		return nil, err
	}
	defer log.Close()
	args := []string{"-test.v", "-test.parallel=1", "-test.count=1", "-test.timeout=" + limit.String(), "-test.run=^(" + strings.Join(s.Tests, "|") + ")$"}
	if profile {
		args = append(args, "-test.cpuprofile="+filepath.Join(dir, "cpu.pprof"), "-test.memprofile="+filepath.Join(dir, "heap.pprof"), "-test.trace="+filepath.Join(dir, "trace.out"))
	}
	cmd := exec.CommandContext(ctx, b.path, args...)
	cmd.Dir = b.dir
	cmd.Env = append(os.Environ(), w.env()...)
	cmd.Stdout, cmd.Stderr = log, log
	start := time.Now()
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	elapsed := time.Since(start)
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	values, err := parse(log, s)
	if err != nil {
		return nil, err
	}
	cpu := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	values["process_cpu_ms"] = []float64{float64(cpu) / float64(time.Millisecond)}
	values["process_wall_ms"] = []float64{float64(elapsed) / float64(time.Millisecond)}
	return values, nil
}
