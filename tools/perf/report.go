package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
)

func save(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".perf-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func saveJSON(path string, r report) error {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return save(path, data)
}
func writeReport(dir, name string, r report) error {
	var buf bytes.Buffer
	if err := page.Execute(&buf, r); err != nil {
		return err
	}
	file := filepath.Join(dir, name+".html")
	if err := save(file, buf.Bytes()); err != nil {
		return err
	}
	fmt.Println("Report:", file)
	return nil
}

var page = template.Must(template.New("report").Funcs(template.FuncMap{
	"status": func(s result) string { return s.status() },
	"reference": func(m metric) string {
		if m.Baseline == nil {
			return "—"
		}
		return fmt.Sprintf("%.3f", *m.Baseline)
	},
	"delta": func(m metric) string {
		if m.Baseline == nil || *m.Baseline <= 0 {
			return "—"
		}
		return fmt.Sprintf("%+.1f%%", 100*(m.Median / *m.Baseline - 1))
	},
	"budget": func(key string) string {
		if b, ok := budgets[key]; ok {
			return fmt.Sprintf("%.0f / %.0f", b.Warn, b.Fail)
		}
		return "—"
	},
}).Parse(`<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Sailry | {{.Workload.Mode}} performance</title>
<style>body{font:15px system-ui;max-width:1120px;margin:36px auto;padding:0 20px;color:#172c3b;background:#f6f8fa}h1{letter-spacing:-.04em}h2{font-size:18px;margin-top:30px}p{color:#486170;line-height:1.6}span{font:12px system-ui;text-transform:uppercase;padding:3px 8px;border-radius:5px}.pass{background:#d7f5e6;color:#12503b}.warn{background:#ffedbc;color:#734700}.fail{background:#ffdcd4;color:#882823}section{overflow:auto}table{border-collapse:collapse;width:100%;background:white;font-variant-numeric:tabular-nums;font-size:13px}th,td{padding:9px 10px;text-align:right;white-space:nowrap;border-bottom:1px solid #e2e9ed}th{background:#e7eef2}td:first-child,th:first-child{text-align:left}code{font-size:13px;overflow-wrap:anywhere}</style>
<h1>Sailry / {{.Workload.Mode}}</h1><p>{{.Platform}} / {{.CPUs}} CPUs / {{.Toolchain}}<br>Run {{.Run}}<br>Baseline: {{if .Reference}}{{.Reference}}{{else}}none — absolute budgets only{{end}}</p>
<p>Tester frames measure CPU-side UI work, not native presentation. Process timings include test startup and fixtures, not compilation. Δ compares medians. Limits are warning / failure for P95. A passing confirmation downgrades an isolated overrun to a warning.</p>
<details open><summary>Workload</summary><p>{{len .Results}} scenarios. {{.Workload.Turns}} turns per session. {{if .Workload.Duration}}Soak: {{.Workload.Duration}}.{{else}}{{.Workload.Switches}} switches, {{.Workload.Frames}} streaming updates, {{.Workload.Records}} history records, {{.Workload.Files}} changed files in a {{.Workload.Tree}}-file repository.{{end}} Cold open starts after Node restart. Git review rendering and real worktree reads are measured separately.</p></details>
{{range .Results}}{{$s:=.}}<h2><span class="{{status .}}">{{status .}}</span> {{.Name}}</h2><section>
{{if .Error}}<p class="fail">{{.Error}}</p>{{end}}
<table><tr><th>Metric</th><th>Samples</th><th>Median</th><th>P95</th><th>Max</th><th>Baseline</th><th>Δ</th><th>Limits</th><th>Retry P95</th><th>Verdict</th></tr>
{{range $key,$m:=.Metrics}}<tr><td><code>{{$key}}</code></td><td>{{$m.Count}}</td><td>{{printf "%.3f" $m.Median}}</td><td>{{printf "%.3f" $m.P95}}</td><td>{{printf "%.3f" $m.Max}}</td><td>{{reference $m}}</td><td>{{delta $m}}</td><td>{{budget $key}}</td><td>{{with index $s.Confirmation $key}}{{if .Count}}{{printf "%.3f" .P95}}{{else}}—{{end}}{{else}}—{{end}}</td><td><span class="{{$m.Decision}}">{{$m.Decision}}</span></td></tr>{{end}}</table></section>
<details><summary>Test coverage and local artifacts</summary>{{range .Tests}}<code>{{.}}</code><br>{{end}}<code>runs/{{$.Run}}/{{.Name}}/</code> {{.Profile}}</details>{{end}}</html>`))
