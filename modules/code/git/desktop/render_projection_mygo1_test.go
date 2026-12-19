//go:build mygo1

package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func TestGitProjectionRefreshesTextAndInPlaceStatus(t *testing.T) {
	file := native.WorkspaceChange{Path: "a", Unstaged: "M", Hunks: []native.WorkspaceHunk{{Lines: []native.WorkspaceDiffLine{{Kind: native.DiffAdded, Text: "first"}}}}}
	var shown string
	var row *changeRow
	var cache changeProjection
	revision := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		box := ui.Column().Key("file")
		ui.Effect(func() {
			revision.Get()
			_, shown = native.DiffTexts(box, file)
			rows := cache.rowsFor([]native.WorkspaceChange{file}, changeNav{grouping: "none"})
			if len(rows) != 1 {
				t.Fatal("expected one status row")
			}
			row = rows[0]
		})
	}, 200, 200)
	defer tt.Close()
	revision.Set(revision.Peek() + 1)
	tt.Frame()
	first := row
	if shown != "first\n" || row.entry.Hunks != nil {
		t.Fatal("initial diff or sidebar projection is incorrect")
	}
	file.Hunks = []native.WorkspaceHunk{{Lines: []native.WorkspaceDiffLine{{Kind: native.DiffAdded, Text: "replacement"}}}}
	revision.Set(revision.Peek() + 1)
	tt.Frame()
	if shown != "replacement\n" || row != first {
		t.Fatal("replacing hunks should update the editor, not rebuild status rows")
	}
	file.Unstaged = "D"
	revision.Set(revision.Peek() + 1)
	tt.Frame()
	if row.entry.Unstaged != "D" {
		t.Fatal("in-place status update was not shown")
	}
	file.Hunks = nil
	revision.Set(revision.Peek() + 1)
	tt.Frame()
	if shown != "\n" {
		t.Fatal("empty diff retained the old editor input")
	}
}
