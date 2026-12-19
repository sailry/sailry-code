//go:build mygo1

package desktop

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func gitPerfCount(t *testing.T, key string, fallback int) int {
	t.Helper()
	raw, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Fatalf("%s must be a positive integer, got %q", key, raw)
	}
	return n
}

// Diff lines are painted by the editor, not ordinary Tester text labels.
func gitPerfVisibleInsertion(tt *ui.Tester, marker string) bool {
	for _, line := range tt.AccessAll() {
		if line.Role == ui.RoleInsertion && strings.Contains(line.Name, marker) && line.Bounds.W > 0 && line.Bounds.H > 0 {
			return true
		}
	}
	return false
}

// TestPerfGitReview measures selection through the first rendered saved diff
// in an open Git panel. Checkpoints are in memory; no Git or RPC is involved.
func TestPerfGitReview(t *testing.T) {
	files, switches := 10, 10
	switch mode := os.Getenv("SAILRY_PERF"); mode {
	case "":
		t.Skip("set SAILRY_PERF=quick, full or soak")
	case "quick":
	case "full", "soak":
		files, switches = 200, 100
	default:
		t.Fatalf("invalid SAILRY_PERF: %q", mode)
	}
	files = gitPerfCount(t, "SAILRY_PERF_FILES", files)
	switches = gitPerfCount(t, "SAILRY_PERF_SWITCHES", switches)

	const lines = 192
	changes := make([]native.WorkspaceChange, files)
	patches := make(map[string]string, files)
	for i := range changes {
		path := fmt.Sprintf("app/Service/Function/Site%05dService.php", i)
		if i%2 == 0 {
			path = "sample-nested-project/" + path
		}
		var patch strings.Builder
		fmt.Fprintf(&patch, "@@ -1,%d +1,%d @@\n", lines, lines)
		for j := range lines {
			// Keep context between edits so both old and new lines appear
			// above the fold even in the narrow, unified layout.
			if j%4 == 0 {
				fmt.Fprintf(&patch, "-return previous%05d(%d);\n+return revised%05d(%d);\n", i, j, i, j)
			} else {
				fmt.Fprintf(&patch, " $value = lookup(%d);\n", j)
			}
		}
		patches[path] = patch.String()
		changes[i] = native.WorkspaceChange{Path: path, Added: lines / 4, Removed: lines / 4}
	}
	project := fixtures.NewProject("session", &fixtures.Workspace{}, &fixtures.Actions{})
	project.Data.Changes = changes
	var requested string
	binding := mount(project, native.GitWorkspaceHost{
		Context:    t.Context(),
		TurnReview: func() bool { return true },
		ReadFile:   func(string) {},
		Read: func(context.Context, protocol.Command, func(*ui.Context, protocol.Output, error)) {
			t.Fatal("review requested a working-tree read")
		},
		ReadCheckpointHunks: func(path string) {
			requested = path
			for i := range changes {
				if changes[i].Path == path && len(changes[i].Hunks) == 0 {
					changes[i].Hunks = native.ParseDiff(patches[path])
				}
			}
		},
	})
	defer binding.Release()
	project.SetGitWorkspace(binding)
	var panel native.PanelState
	panel.BindProject(project)
	tab := native.PanelTab{Kind: native.Changes}
	target := ui.NewSignal(tab)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.DynamicOn(target.Get, func(tab native.PanelTab) { renderPanel(c, &panel, tab) })
	}, 610, 910)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	running := en("activity_running")
	for step := range switches {
		// Spread selections across the list, alternating local and nested paths.
		i := step % files
		if i%2 == 1 {
			i = files - files%2 - i
		}
		path := changes[i].Path
		marker := fmt.Sprintf("revised%05d", i)
		requested = ""
		start := time.Now()
		tab.ID = path
		project.DiffOpen(path, "all")
		panel.Show(tab)
		target.Set(tab)
		for frame := 1; ; frame++ {
			tt.Frame()
			elapsed := time.Since(start)
			if requested == path && tt.HasText(path) && !tt.HasText(running) && gitPerfVisibleInsertion(tt, marker) {
				t.Logf("PERF %s %.6f", "git_review_ms", float64(elapsed)/float64(time.Millisecond))
				break
			}
			if frame == 8 {
				t.Fatalf("switch %d: expected %q with %q, requested %q, loading=%t, path visible=%t", step, path, marker, requested, tt.HasText(running), tt.HasText(path))
			}
		}
	}
}
