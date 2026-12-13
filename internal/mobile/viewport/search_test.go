package viewport

import "testing"

func TestSearchInvalidatesOnlyChangedRows(t *testing.T) {
	var cache TextSearch
	cache.Prepare("SUN", 2)
	if !cache.Matches(0, "Title", "Sunset") || cache.Matches(1, "Moon", "stars") {
		t.Fatal("initial results")
	}
	if cache.Matches(0, "Title", "Rain") || !cache.Matches(1, "Sunday", "stars") {
		t.Fatal("stale result after an edit")
	}
	cache.Prepare("day ST", 2)
	if !cache.Matches(1, "Sunday", "stars") {
		t.Fatal("did not search across the title and preview")
	}
	cache.Prepare("day ST", 1)
	if cache.bytes != len("title rain") {
		t.Fatal("removed results kept in memory")
	}
	cache.Prepare("  ", 1)
	if cache.bytes != 0 || len(cache.rows) != 0 {
		t.Fatal("cache retained after clearing query")
	}
}
