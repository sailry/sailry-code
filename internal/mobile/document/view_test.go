//go:build mobileui

// The packaged MyGo touch implementation is staged by the mobile test runner.
package document

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func TestMarkdownNavigationInDrawer(t *testing.T) {
	origin := Origin{Session: "chat", Turn: "turn", Worktree: "tree", Path: "docs/guide.md"}
	var reader Reader
	var opened []string
	ctx := t.Context()
	links := Links{Context: ctx, Origin: origin, Open: func(c *ui.Context, o Origin, dest string) {
		if o != origin {
			t.Errorf("incorrect link origin: %+v", o)
		}
		opened = append(opened, dest)
	}}
	view, _ := overlayTester(t, func(c *ui.Context) {
		viewport.Drawer(c, "guide.md", .87, func() {}, func() {
			viewport.DrawerHeader(c, "guide.md", "216 B", func() {})
			reader.View(c, nil, Content{Format: Markdown, Text: "# Delivery notes\n\n**Ready** to preview. All files belong to this session.\n\n[Open HTML](page.html)\n\n[Open screenshot](photo.png)\n\n![Chart](sailry-image:call/0)"}, links)
			testActionBar(c)
		})
	})
	view.SetInsets(48, 0, 34, 0)
	view.Advance(time.Second)
	view.Frame()
	for _, text := range []string{"Open HTML", "Open screenshot", "Chart"} {
		r, ok := view.Find(text)
		if !ok {
			t.Fatalf("missing link %q: %v", text, view.Texts())
		}
		x, y := r.X+32, r.Y+r.H/2
		tapTest(view, x, y)
		view.Frame()
	}
	if len(opened) != 3 || opened[0] != "page.html" || opened[1] != "photo.png" || opened[2] != "sailry-image:call/0" {
		t.Fatalf("tapped links: %v", opened)
	}
}

func TestMarkdownNavigationInDrawerPreservesScroll(t *testing.T) {
	parent := Reader{Anchor: "details"}
	body := Content{Format: Markdown, Text: strings.Repeat("Introduction.\n\n", 14) + "## Details\n\n" + strings.Repeat("Content.\n\n", 40)}
	v, show := overlayTester(t, func(c *ui.Context) {
		viewport.Drawer(c, "guide.md", .87, func() {}, func() {
			parent.View(c, nil, body, Links{})
		})
	})
	settle := func() {
		v.Frame()
		for range 5 {
			v.Advance(180 * time.Millisecond)
		}
	}
	settle()
	scrollTest(v, 185, 450, 235)
	settle()
	y := previewY(&parent)
	if y < 200 || parent.Anchor != "" {
		t.Fatalf("reading position did not advance: %v", y)
	}
	show(false)
	settle()
	show(true)
	settle()
	if diff := previewY(&parent) - y; diff < -1 || diff > 1 {
		t.Fatalf("return moved from %v to %v", y, previewY(&parent))
	}
}
