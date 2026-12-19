package resources

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPatchGuttersAndCounts(t *testing.T) {
	lines, adds, removes := parsePatch("--- a/source\n+++ b/source\n@@ -3,2 +4,2 @@\n before\n--- old\n+++ new\n\\ No newline at end of file\n@@ -22 +25 @@\n-" + strings.Repeat("🌳", 700) + "\n+finish\n")
	if adds != 2 || removes != 2 || lines[3].left != 3 || lines[3].right != 4 || lines[4].left != 4 || lines[5].right != 5 || lines[8].left != 22 || lines[9].left != 0 || lines[len(lines)-1].right != 25 {
		t.Fatalf("bad source positions: %+v", lines)
	}
}

func TestDocumentDrawer(t *testing.T) {
	sample := object{}
	v := New(t.Context(), nil, object{"id": "atlas", "sample": sample}, "files", nil, func() {})
	defer v.Close()
	screen := ui.NewTester(v.Draw, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	settle := func() { screen.Frame(); screen.Advance(700 * time.Millisecond); screen.Frame() }
	click := func(label string) {
		t.Helper()
		if err := screen.Click(label); err != nil {
			t.Fatalf("click %q: %v %v", label, err, screen.Texts())
		}
		settle()
	}
	drag := func(y, dy float32) {
		screen.FingerDown(196, y)
		for i := 1; i <= 10; i++ {
			screen.Advance(22 * time.Millisecond)
			screen.FingerMove(196, y+dy*float32(i)/10)
		}
		screen.FingerUp(196, y+dy)
		settle()
	}
	settle()
	// Markup opens a full page; plain source files still use the drawer.
	click("go.mod")
	if !v.canEdit() || v.NavigationDepth() != 0 {
		t.Fatal("opened as a separate page")
	}
	before, ok := screen.Find("Expand")
	if !ok {
		t.Fatalf("missing handle %v", screen.Texts())
	}
	drag(before.Y+10, -100)
	after, ok := screen.Find("Collapse")
	if !ok || after.Y >= before.Y-30 {
		t.Fatalf("did not expand: %v -> %v", before, after)
	}
	click("More")
	click("Edit")
	v.draft += "\nUpdates"
	settle()
	drag(after.Y+10, 360)
	if v.ask == nil || !v.dirty() {
		t.Fatal("swipe dismissed edits without confirmation")
	}
	click("Cancel")
	screen.SetInsets(48, 0, 325, 0)
	settle()
	save, ok := screen.Find("Save")
	if !ok || save.Y+save.H > 844-325 {
		t.Fatalf("keyboard covered save: %v", save)
	}
	click("Save")
	if v.dirty() || v.editing || !v.Back() {
		t.Fatal("save did not return to the preview")
	}
	v.openExample("go.mod")
	if !strings.HasSuffix(v.draft, "Updates") {
		t.Fatal("lost local edits")
	}
}
