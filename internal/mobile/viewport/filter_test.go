package viewport

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSnapshotSearchDoesNotRescanDuringScroll(t *testing.T) {
	source := []string{"alpha", "beta", "delta"}
	query := "beta"
	var found []string
	checked := 0
	v := ui.NewTester(func(c *ui.Context) {
		bar := ui.Box(c)
		search := SearchFor(bar, query, len(source))
		found = FilterSnapshot(bar, search, source, func(i int, v string) bool {
			checked++
			return search.Matches(i, v, "")
		})
	}, 320, 600)
	for range 12 {
		v.Frame()
	}
	if !slices.Equal(found, []string{"beta"}) || checked != 3 {
		t.Fatalf("%v after %d checks", found, checked)
	}
	source = []string{"alpha", "delta", "beta-2"}
	v.Frame()
	if !slices.Equal(found, []string{"beta-2"}) || checked != 6 {
		t.Fatal("stale catalog")
	}
	query = ""
	v.Frame()
	if !slices.Equal(found, source) || checked != 6 {
		t.Fatal("empty query scanned the catalog")
	}
}
