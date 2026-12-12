package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestCombinedDiffReleasesRemovedPaths(t *testing.T) {
	p := repositoryFor(t, &native.WorkspaceData{})
	p.Git.Show(allChanges)
	p.view.diffOpen = map[string]bool{}
	var complete func()
	p.host.Read = func(_ context.Context, _ protocol.Command, done func(*ui.Context, protocol.Output, error)) {
		raw, err := json.Marshal(protocol.GitDiff{Path: p.Data.Changes[0].Path, Scope: protocol.GitDiffScopeAll, Text: "@@ -1 +1 @@\n-before\n+after\n"})
		if err != nil {
			t.Fatal(err)
		}
		complete = func() {
			done(nil, protocol.Output{Data: protocol.NativeModuleResult{Output: raw}}, nil)
		}
	}
	for i := range 200 {
		path := fmt.Sprintf("source-%d.go", i)
		p.projectStatus(protocol.GitStatus{Entries: []protocol.GitEntry{{Path: path}}})
		p.view.diffOpen[path] = true
		p.readDiff(path, "all")
		complete()
		p.prune()
		if !p.diffs["all/"+path] || len(p.Data.Changes[0].Hunks) != 1 {
			t.Fatal("discarded the visible diff")
		}
	}
	if len(p.diffs) != 1 || len(p.diffContents) != 1 || len(p.manualDiffs) != 1 || len(p.view.diffOpen) != 1 {
		t.Fatalf("after 200 changes: diffs=%d hunks=%d patches=%d overrides=%d", len(p.diffs), len(p.diffContents), len(p.manualDiffs), len(p.view.diffOpen))
	}
	p.readDiff("source-199.go", "staged")
	p.projectStatus(protocol.GitStatus{})
	p.prune()
	complete()
	if len(p.diffContents) != 0 || len(p.manualDiffs) != 0 {
		t.Fatal("late response restored a removed patch")
	}
}
