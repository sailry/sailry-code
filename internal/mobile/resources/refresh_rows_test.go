package resources

import (
	"fmt"
	"testing"
	"time"
)

// A remote refresh may deserialize equivalent objects into fresh maps.
func TestEqualResourceRepliesRetainRows(t *testing.T) {
	for _, section := range []string{"files", "git", "search"} {
		t.Run(section, func(t *testing.T) {
			revision := 0
			result := func(first string) object {
				revision++
				var entries []object
				for i := range 30 {
					name := fmt.Sprintf("row%02d.txt", i)
					if i == 0 {
						name = first
					}
					switch section {
					case "files":
						entries = append(entries, object{"kind": "file", "name": name, "size": 42})
					case "search":
						entries = append(entries, object{"path": name, "line_number": 9, "line": "needle"})
					case "git":
						entries = append(entries, object{"path": name, "unstaged": "modified"})
					}
				}
				switch section {
				case "files":
					return object{"kind": "directory", "data": object{"path": "", "entries": entries, "revision": fmt.Sprint(revision)}}
				case "search":
					return object{"kind": "search_results", "data": object{"matches": entries, "scanned_files": revision + 30}}
				default:
					return object{"kind": "native_module_result", "data": object{"output": object{"kind": "ready", "branch": "main", "index_revision": fmt.Sprint(revision), "entries": entries}}}
				}
			}
			const first = "row00.txt"
			var v *View
			var h *host
			if section == "search" {
				v, h = open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
				v.query = "needle"
				h.result = result(first)
				v.search()
				h.receive(t)
			} else {
				v, h = open(t, section, result(first))
			}
			screen := newTester(t, v, 390, 844)
			screen.Frame()
			if !screen.HasText(first) {
				t.Fatalf("missing first row: %q", screen.Texts())
			}
			screen.Scroll(190, 560, 0, 460)
			screen.Advance(time.Second)
			scroll := v.list.scroll().Y()
			if scroll == 0 {
				t.Fatal("list did not scroll")
			}
			refresh := func(name string) {
				h.result = result(name)
				switch section {
				case "files":
					v.reloadFiles()
				case "search":
					v.refreshMatches()
				case "git":
					v.inspect()
				}
				h.receive(t)
				screen.Frame()
			}
			before := len(screen.Remakes())
			for range 4 {
				refresh(first)
			}
			for _, r := range screen.Remakes()[before:] {
				if r.Remade() {
					t.Errorf("unchanged %s rows replaced %d nodes at %s", section, r.Made, r.At)
				}
			}
			if v.list.scroll().Y() != scroll {
				t.Errorf("refresh lost offset: %v -> %v", scroll, v.list.scroll().Y())
			}
			if section == "git" && v.guard()["expected_index"] != fmt.Sprint(revision) {
				t.Fatal("unchanged rows retained a stale index revision")
			}
			// Updating an offscreen row must neither remount the viewport
			// nor leave the old data in a lazy row when it scrolls into view.
			before = len(screen.Remakes())
			refresh("outside.txt")
			for _, r := range screen.Remakes()[before:] {
				if r.Remade() {
					t.Fatalf("offscreen edit replaced %d nodes at %s", r.Made, r.At)
				}
			}
			screen.Scroll(190, 560, 0, -1000)
			screen.Advance(time.Second)
			if !screen.HasText("outside.txt") {
				t.Fatalf("stale row on scroll: %q", screen.Texts())
			}
			refresh("updated.txt")
			if !screen.HasText("updated.txt") || screen.HasText(first) {
				t.Fatalf("changed row did not refresh: %q", screen.Texts())
			}
		})
	}
}
