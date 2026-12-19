package resources

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
)

func TestMarkupSearchSourceAndEdit(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "files", nil, func() {})
	defer v.Close()
	const name = "README.md"
	v.sample[v.samplePath(name)] = "# Header\n" + strings.Repeat("line\n", 120) + "needle\n" + strings.Repeat("line\n", 100)
	v.openFileAt(name, 122)
	screen := ui.NewTester(v.Draw, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	settle := func() { screen.Frame(); screen.Advance(500 * time.Millisecond); screen.Frame() }
	click := func(label string) {
		t.Helper()
		if err := screen.Click(label); err != nil {
			t.Fatal(err, screen.Texts())
		}
		settle()
	}
	settle()
	hit, ok := screen.Find("122")
	if !ok || !v.reader.ShowSource || v.source.hitStart != 121 || screen.HasText("Expand") {
		t.Fatal("search did not open in full-page source mode", screen.Texts())
	}
	click("Preview")
	if !screen.HasText("Header") || v.reader.ShowSource {
		t.Fatal("missing rendered Markdown", screen.Texts())
	}
	click("Source")
	if after, ok := screen.Find("122"); !ok || after.Y != hit.Y || v.source.hitStart != 121 {
		t.Fatalf("search position lost: %v -> %v", hit, after)
	}
	click("More")
	click("Edit")
	if !v.editing || screen.HasText("Preview") || screen.HasText("Source") {
		t.Fatal("mode switch must not replace the editor")
	}
	click("Close")
	if after, ok := screen.Find("122"); !ok || after.Y != hit.Y || !v.reader.ShowSource {
		t.Fatalf("closing an unchanged editor lost the search hit: %v -> %v", hit, after)
	}
	click("More")
	click("Edit")
	v.draft += "edited"
	settle()
	click("Close")
	if v.ask == nil || !v.dirty() {
		t.Fatal("unsaved draft closed without confirmation")
	}
	click("Cancel")
	click("Save")
	if v.dirty() || v.editing || !screen.HasText("Source") || !strings.HasSuffix(v.draft, "edited") {
		t.Fatal("save did not return to the updated preview")
	}
}

func TestMarkupHTMLFileSource(t *testing.T) {
	v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
	const name, text = "page.htm", "<h1>Hello</h1>"
	h.result = object{"kind": "file_content", "data": object{"path": name, "text": text, "truncated": false, "revision": "rev"}}
	v.openFile(name)
	h.receive(t)
	screen := ui.NewTester(v.Draw, 390, 844)
	if !screen.HasText("Couldn't load preview") || screen.HasText("Expand") {
		t.Fatal("expected full-page HTML fallback without a WebView", screen.Texts())
	}
	if err := screen.Click("Source"); err != nil {
		t.Fatal(err)
	}
	screen.Frame()
	if !screen.HasText(text) || !screen.HasText("Preview") || v.dirty() || v.editing || !v.canEdit() {
		t.Fatal("expected unmodified HTML source", screen.Texts())
	}
}

func TestMarkupFileLimits(t *testing.T) {
	for _, tc := range []struct {
		name, text, message string
		truncated           bool
	}{
		{"guide.md", strings.Repeat("abc\n", document.MaxText/4+1), document.Markdown.LimitMessage(), false},
		{"report.html", "<h1>Partial", "Only part of the source is available. Preview requires the full file", true},
	} {
		v, h := open(t, "files", object{"kind": "directory", "data": object{"path": ""}})
		h.result = object{"kind": "file_content", "data": object{"path": tc.name, "text": tc.text, "truncated": tc.truncated, "revision": "rev"}}
		v.openFile(tc.name)
		h.receive(t)
		screen := ui.NewTester(v.Draw, 320, 540)
		labels := screen.Texts()
		if !slices.Contains(labels, tc.message) || slices.Contains(labels, "Preview") || slices.Contains(labels, "Source") || len(v.chunks) == 0 || v.draft != tc.text || v.canEdit() == tc.truncated {
			t.Errorf("unexpected fallback for %s: %v", tc.name, screen.Texts())
		}
	}
}
