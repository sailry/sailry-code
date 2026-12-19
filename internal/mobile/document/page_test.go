package document

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestMarkupPagePosition(t *testing.T) {
	var r Reader
	body := Content{Format: Markdown, Text: "# Heading\n\n" + strings.Repeat("A line of text.\n\n", 120)}
	shown := true
	screen := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill()
		if shown {
			Page(c, "guide.md", func() {}, func() {
				r.Toggle(c)
				r.View(c, nil, body, Links{})
			})
		}
	}, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	settle := func() { screen.Frame(); screen.Advance(400 * time.Millisecond); screen.Frame() }
	toggle := func(label string) {
		t.Helper()
		if err := screen.Click(label); err != nil {
			t.Fatal(err, screen.Texts())
		}
		settle()
	}
	settle()
	if b, ok := screen.Find("Source"); !ok || b.Y < 48 || b.Y > 85 {
		t.Fatalf("reading controls not at the top of the safe area: %v", b)
	}
	screen.Scroll(188, 410, 0, 420)
	settle()
	y := r.scroll.Y
	if y < 200 {
		t.Fatal("preview did not scroll")
	}
	toggle("Source")
	if !r.ShowSource || !screen.HasText("# Heading") {
		t.Fatal("missing literal Markdown source", screen.Texts())
	}
	screen.Scroll(188, 410, 0, 720)
	settle()
	first, _ := r.source.Visible()
	if first == 0 {
		t.Fatal("source did not scroll")
	}
	toggle("Preview")
	if d := r.scroll.Y - y; d < -1 || d > 1 {
		t.Fatalf("source moved preview from %v to %v", y, r.scroll.Y)
	}
	shown = false
	settle()
	shown = true
	settle()
	if d := r.scroll.Y - y; d < -1 || d > 1 {
		t.Fatalf("return moved preview from %v to %v", y, r.scroll.Y)
	}
	toggle("Source")
	if after, _ := r.source.Visible(); after != first {
		t.Fatalf("source row changed: %d -> %d", first, after)
	}
}

func TestMarkupHTMLSourceBeforePreview(t *testing.T) {
	r := Reader{ShowSource: true}
	body := Content{Format: HTML, Text: "<script>let a=1</script>"}
	screen := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			r.Toggle(c)
			r.View(c, nil, body, Links{})
		})
	}, 320, 580)
	if !screen.HasText(body.Text) || screen.HasText("Couldn't load preview") {
		t.Fatal("expected literal HTML before preview")
	}
	if err := screen.Click("Preview"); err != nil {
		t.Fatal(err)
	}
	screen.Frame()
	if r.ShowSource || !screen.HasText("Couldn't load preview") {
		t.Fatal("missing fallback without a native window", screen.Texts())
	}
	if err := screen.Click("Source"); err != nil {
		t.Fatal(err)
	}
	screen.Frame()
	if !screen.HasText(body.Text) || screen.HasText("Couldn't load preview") {
		t.Fatal("could not return to the original HTML", screen.Texts())
	}
}

func TestMarkupPreviewLimit(t *testing.T) {
	for _, src := range []Source{{Path: "guide.md", Size: MaxText + 1}, {Path: "page.htm", Size: MaxHTML + 1}, {ArtifactID: "page", Size: MaxHTML + 1}} {
		_, err := Read(t.Context(), &testClient{}, src)
		if !errors.Is(err, ErrPreviewTooLarge) || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%+v: %v", src, err)
		}
	}
}
