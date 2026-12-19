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
	screen, show := overlayTester(t, func(c *ui.Context) {
		Page(c, "guide.md", func() {}, func() {
			r.Toggle(c)
			r.View(c, nil, body, Links{})
		})
	})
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
	scrollTest(screen, 188, 410, 420)
	settle()
	y := previewY(&r)
	if y < 200 {
		t.Fatal("preview did not scroll")
	}
	toggle("Source")
	if !r.ShowSource || !screen.HasText("# Heading") {
		t.Fatal("missing literal Markdown source", screen.Texts())
	}
	scrollTest(screen, 188, 410, 720)
	settle()
	first, _ := sourceVisible(&r)
	if first == 0 {
		t.Fatal("source did not scroll")
	}
	toggle("Preview")
	if d := previewY(&r) - y; d < -1 || d > 1 {
		t.Fatalf("source moved preview from %v to %v", y, previewY(&r))
	}
	show(false)
	settle()
	show(true)
	settle()
	if d := previewY(&r) - y; d < -1 || d > 1 {
		t.Fatalf("return moved preview from %v to %v", y, previewY(&r))
	}
	toggle("Source")
	if after, _ := sourceVisible(&r); after != first {
		t.Fatalf("source row changed: %d -> %d", first, after)
	}
}

func TestMarkupRepeatAnchor(t *testing.T) {
	var r Reader
	body := Content{Format: Markdown, Text: "[Jump](#details)\n\n" + strings.Repeat("Introduction.\n\n", 40) + "## Details\n\n" + strings.Repeat("Content.\n\n", 40)}
	links := Links{Context: t.Context(), Open: func(_ *ui.Context, _ Origin, dest string) { t.Errorf("local anchor escaped the document: %s", dest) }}
	screen := columnTester(t, func(c *ui.Context, _ ui.Element) { r.View(c, nil, body, links) }, 390, 640)
	for attempt := range 2 {
		b, ok := screen.Find("Jump")
		if !ok {
			t.Fatal("missing jump link")
		}
		clickTest(screen, b.X+12, b.Y+b.H/2)
		screen.Advance(500 * time.Millisecond)
		screen.Frame()
		if y := previewY(&r); y < 640 {
			t.Fatalf("jump %d did not scroll: %v", attempt+1, y)
		}
		scrollTest(screen, 180, 300, -4000)
		screen.Advance(500 * time.Millisecond)
		screen.Frame()
		if y := previewY(&r); y > 1 {
			t.Fatalf("did not return to link: %v", y)
		}
	}
}

func TestMarkupHTMLSourceBeforePreview(t *testing.T) {
	r := Reader{ShowSource: true}
	body := Content{Format: HTML, Text: "<script>let a=1</script>"}
	screen := columnTester(t, func(c *ui.Context, _ ui.Element) {
		r.Toggle(c)
		r.View(c, nil, body, Links{})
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
