// Package reportblock defines the neutral JSON payload carried by fenced
// `report` blocks in conversations. It has no task backend or UI dependencies.
package reportblock

import (
	"encoding/json"
	"strings"
)

const MaxBytes = 64 * 1024

type Report struct {
	At       int64     `json:"at"`
	Projects []Project `json:"projects"`
}

type Project struct {
	Project string   `json:"project"`
	Name    string   `json:"name,omitempty"`
	Health  string   `json:"health,omitempty"`
	Summary string   `json:"summary"`
	Done    []string `json:"done,omitempty"`
	Doing   []string `json:"doing,omitempty"`
	Risks   []string `json:"risks,omitempty"`
	Next    []string `json:"next,omitempty"`
	Items   []uint64 `json:"items,omitempty"`
}

// Parse accepts a complete, bounded report payload and leaves all project and
// item entries intact. Callers can fall back to the ordinary code block when
// the payload is malformed or too large to render safely.
func Parse(raw string) (Report, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > MaxBytes || raw[0] != '{' {
		return Report{}, false
	}
	var report Report
	if json.Unmarshal([]byte(raw), &report) != nil || len(report.Projects) == 0 {
		return Report{}, false
	}
	return report, true
}
