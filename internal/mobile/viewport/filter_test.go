package viewport

import (
	"slices"
	"testing"
)

func TestSnapshotSearchDoesNotRescanDuringScroll(t *testing.T) {
	source := []string{"alpha", "beta", "delta"}
	query := "beta"
	var found []string
	checked := 0
	frame := filterFrames(t, func(bar searchOwner) {
		search := SearchFor(bar, query, len(source))
		found = FilterSnapshot(bar, search, source, func(i int, v string) bool {
			checked++
			return search.Matches(i, v, "")
		})
	})
	for range 12 {
		frame()
	}
	if !slices.Equal(found, []string{"beta"}) || checked != 3 {
		t.Fatalf("%v after %d checks", found, checked)
	}
	source = []string{"alpha", "delta", "beta-2"}
	frame()
	if !slices.Equal(found, []string{"beta-2"}) || checked != 6 {
		t.Fatal("stale catalog")
	}
	query = ""
	frame()
	if !slices.Equal(found, source) || checked != 6 {
		t.Fatal("empty query scanned the catalog")
	}
}
