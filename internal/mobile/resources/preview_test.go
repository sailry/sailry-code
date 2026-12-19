package resources

import (
	"path"
	"testing"

	"github.com/sailry/sailry-code/internal/mobile/document"
)

func TestFilePreviewKeepsBrowser(t *testing.T) {
	v := &View{tree: "tree", folder: "docs", query: "report"}
	var got document.Source
	v.OpenPreview = func(source document.Source) { got = source }
	for _, name := range []string{"docs/chart.jpg", "docs/chart.svg", "docs/report.PDF"} {
		if !v.openBinary(name) || got.Worktree != "tree" || got.Path != name || got.Name != path.Base(name) {
			t.Fatal(name, got)
		}
		if v.file != nil || v.folder != "docs" || v.query != "report" || v.busy {
			t.Fatal("reader disturbed the file browser")
		}
	}
}
