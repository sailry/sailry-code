package resources

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestSearchHitOpensSourceAndKeepsResultsPosition(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "files", nil, func() {})
	defer v.Close()
	const name = "README.md"
	v.sample[v.samplePath(name)] = strings.Repeat("\u20ac", 800) + "\n" + strings.Repeat("plain\n", 148) + "needle\n" + strings.Repeat("plain\n", 100)
	v.query = "needle"
	v.search()
	list := wire.Objects(v.matches, "matches")
	if len(list) != 1 || list[0]["line_number"] != 150 {
		t.Fatal(list)
	}
	var results []object
	for i := range 60 {
		results = append(results, object{"path": fmt.Sprintf("result-%d", i), "line_number": i + 1, "line": "needle"})
	}
	results[35] = list[0]
	v.matches["matches"] = results
	screen := ui.NewTester(v.Draw, 390, 844)
	settle := func() { screen.Frame(); screen.Advance(450 * time.Millisecond); screen.Frame() }
	settle()
	v.list.ScrollTo(35, ui.Center)
	settle()
	before, ok := screen.Find(name)
	if !ok || before.Y < 180 {
		t.Fatalf("missing scrolled result: %v", before)
	}
	if err := screen.Click(name); err != nil {
		t.Fatal(err)
	}
	settle()
	first, last := v.content.Visible()
	if v.path != name || v.source.hitStart != 151 || v.source.hitEnd != 152 || first <= 0 || first > 151 || last < 151 || !screen.HasText("150") {
		t.Fatalf("hit %d:%d, visible %d:%d, preview %v", v.source.hitStart, v.source.hitEnd, first, last, screen.Texts())
	}
	v.content.ScrollTo(0, ui.Start)
	settle()
	if first, _ := v.content.Visible(); first != 0 {
		t.Fatal("opening position kept overriding user scrolling")
	}
	if !v.Back() {
		t.Fatal("back exited results")
	}
	settle()
	after, ok := screen.Find(name)
	if !ok || after.Y != before.Y || v.query != "needle" || v.source.hitEnd != 0 {
		t.Fatalf("lost search position: %v -> %v", before, after)
	}
	v.openFile(name)
	if v.chunks != nil || v.source.hitEnd != 0 {
		t.Fatal("ordinary Markdown preview inherited search state")
	}
}

func TestSearchHitChunksAndBounds(t *testing.T) {
	v := &View{}
	v.path, v.file = "example.txt", object{}
	v.draft = "start\n" + strings.Repeat("a", 2100) + "\nend"
	v.readAt(2)
	if v.source.hitStart != 1 || v.source.hitEnd != 4 {
		t.Fatalf("incomplete highlight: %d:%d", v.source.hitStart, v.source.hitEnd)
	}
	for _, line := range []int64{-1, 0, 4, 1 << 60} {
		v.readAt(line)
		if v.source.hitEnd != 0 {
			t.Fatalf("invalid line %d was highlighted", line)
		}
	}
}

// Queue the refresh reply without applying it, so UI actions can overtake it.
func savedSearch(t *testing.T, refreshed object) (*View, *host, func()) {
	t.Helper()
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	v.query = "  needle  "
	h.result = object{"kind": "search_results", "data": object{"matches": []object{{"path": "a.txt", "line_number": json.Number("2"), "line": "needle"}}}}
	v.search()
	h.receive(t)
	h.result = object{"kind": "file_content", "data": object{"path": "a.txt", "revision": "old", "text": "first\nneedle", "truncated": false}}
	screen := ui.NewTester(v.Draw, 390, 844)
	screen.Frame()
	if err := screen.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	h.receive(t)
	if v.source.hitStart != 1 || v.source.hitEnd != 2 {
		t.Fatal("host line number not applied")
	}
	v.editing, v.draft = true, "first\nchanged"
	h.result = object{"kind": "file_written", "data": object{"path": "a.txt", "revision": "new"}}
	v.save()
	select {
	case saved := <-h.updates:
		h.result = refreshed
		saved()
	case <-time.After(3 * time.Second):
		t.Fatal("missing save reply")
	}
	select {
	case apply := <-h.updates:
		cmd := h.last(t, "search_files")
		if cmd["worktree"] != v.tree || cmd["options"].(object)["query"] != "needle" || v.dirty() || v.editing || v.busy || v.file["revision"] != "new" {
			t.Fatalf("invalid post-save refresh: %v", cmd)
		}
		return v, h, apply
	case <-time.After(3 * time.Second):
		t.Fatal("missing automatic search")
	}
	return nil, nil, nil
}

func TestSaveRefreshesSearch(t *testing.T) {
	v, _, apply := savedSearch(t, object{"kind": "search_results", "data": object{"matches": []object{}}})
	if !v.Back() || v.file != nil || v.matches == nil {
		t.Fatal("refresh blocked return to results")
	}
	apply()
	if v.matches == nil || len(wire.Objects(v.matches, "matches")) != 0 || v.refreshFailed || v.query != "  needle  " {
		t.Fatalf("removed hit still present or search lost: %v", v.matches)
	}
}

func TestFailedRefreshDoesNotKeepObsoleteHitsOrUndoSave(t *testing.T) {
	v, _, apply := savedSearch(t, object{"kind": "unexpected"})
	apply()
	if !v.refreshFailed || len(wire.Objects(v.matches, "matches")) != 0 || v.dirty() || v.file["revision"] != "new" || !v.Back() || v.matches == nil {
		t.Fatal("failed refresh retained stale results or invalidated a successful save")
	}
}

func TestLateSearchRefreshCannotReplaceNewResults(t *testing.T) {
	v, h, apply := savedSearch(t, object{"kind": "search_results", "data": object{"matches": []object{{"path": "obsolete"}}}})
	v.Back()
	v.query = "needle"
	h.result = object{"kind": "search_results", "data": object{"matches": []object{{"path": "new"}}}}
	v.search()
	h.receive(t)
	apply()
	if rows := wire.Objects(v.matches, "matches"); len(rows) != 1 || rows[0]["path"] != "new" {
		t.Fatalf("late refresh replaced another search for the same query: %v", rows)
	}
}
