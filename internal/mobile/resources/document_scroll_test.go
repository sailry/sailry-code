package resources

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestEditViewportAndCaret(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "files", nil, func() {})
	defer v.Close()
	v.openExample("README.md")
	v.draft = strings.Repeat("short line\n", 160)
	v.editing = true
	screen := ui.NewTester(v.Draw, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	screen.Frame()
	screen.Advance(420 * time.Millisecond)
	for _, inset := range []float32{34, 324} {
		screen.SetInsets(48, 0, inset, 0)
		screen.Frame()
		screen.Advance(400 * time.Millisecond)
		field, ok := screen.Find("File contents")
		if !ok || field.X > 16 || field.X+field.W < 374 || field.Y+field.H > 844-inset {
			t.Fatalf("text scroll area must extend to the card, inset %v: %v", inset, field)
		}
		screen.Move(field.X+field.W-6, field.Y+45)
		screen.Advance(200 * time.Millisecond)
		im := screen.Image()
		// The scrollbar is the only ink at this edge in a short-line file.
		x := int(field.X+field.W) - 7
		top := im.RGBAAt(x, int(field.Y)+30)
		middle := im.RGBAAt(x, int(field.Y+field.H/2))
		if top == middle {
			t.Fatalf("expected the thumb at the upper card edge, inset %v: %v %v", inset, top, middle)
		}
	}
	screen.ClickAt(36, 200)
	screen.Type("first")
	screen.Frame()
	screen.Type("second")
	if !strings.Contains(v.draft, "firstsecond") || strings.Index(v.draft, "firstsecond") > 100 {
		t.Fatalf("new field jumped or reset the selection: %q", v.draft[:80])
	}
}

func TestDocumentDrawerLeavesPathInBrowser(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "name": "Workspace", "sample": object{}, "art": []byte("<svg viewBox='0 0 24 24'><circle cx='12' cy='12' r='4'/></svg>")}, "files", nil, func() {})
	defer v.Close()
	browser := ui.NewTester(v.Draw, 390, 844)
	if !browser.HasText("Workspace") || !browser.HasText("harbor-api") {
		t.Fatalf("browser lost its project path: %v", browser.Texts())
	}
	for _, file := range []string{"internal/auth/login.go", "README.md", "public.svg"} {
		v.openExample(file)
		if v.path != file || v.file == nil {
			t.Fatalf("no sample for %s", file)
		}
		for _, edit := range []bool{false, true} {
			if edit && !v.canEdit() {
				continue
			}
			v.editing = edit
			drawer := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.drawDetail(c) }) }, 320, 580)
			labels := drawer.Texts()
			if !slices.Contains(labels, v.detailTitle()) || slices.Contains(labels, "Workspace") || slices.Contains(labels, "harbor-api") || slices.Contains(labels, "internal") || slices.Contains(labels, "auth") {
				t.Errorf("unexpected path or missing title in %s: %v", file, drawer.Texts())
			}
		}
	}
}

func TestFolderTrailReturnsToAncestorInBrowser(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "name": "Workspace", "sample": object{}}, "files", nil, func() {})
	defer v.Close()
	v.directory("internal/auth", nil)
	screen := ui.NewTester(v.Draw, 390, 844)
	for _, step := range []struct{ label, folder string }{{"internal", "internal"}, {"harbor-api", ""}} {
		screen.Frame()
		if err := screen.Click(step.label); err != nil || v.folder != step.folder || v.file != nil {
			t.Fatalf("clicking %s led to %q: %v", step.label, v.folder, err)
		}
	}
}
