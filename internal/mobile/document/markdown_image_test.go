package document

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestMarkdownImageClicks(t *testing.T) {
	origin := Origin{Session: "chat", Turn: "turn", Worktree: "tree", Path: "docs/guide.md"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var opened []string
	links := Links{Context: ctx, Origin: origin, Open: func(c *ui.Context, o Origin, raw string) {
		if c == nil || o != origin {
			t.Errorf("incorrect image origin: %+v", o)
		}
		opened = append(opened, raw)
	}}
	const text = `![Photo](../photo.png) ![Chart](sailry-image:call/0)

![Logo][ref]

[ref]: mark.svg "Logo title"

![Web](https://example.com/photo.png)

![Outside](../../photo.png)

![Document](notes.md)

![Local](local.png) ![Remote](https://example.com/x.png)

![HTML](sailry-artifact://12345678-1234-1234-1234-123456789abc)

Before ![Mixed](mixed.png) after

[![Explicit](inline.png)](guide.md)

[Website](https://example.com)`
	view := ui.NewTester(func(c *ui.Context) {
		col := ui.Column(c).Fill()
		col.Children(func() { markdown.View(c, text, links.Markdown(c, col)).Selectable() })
	}, 390, 844)
	for _, label := range []string{"Photo", "Chart", "Logo", "Web", "Outside", "Document", "Local", "Remote", "HTML", "Before [Mixed] after", "[Explicit]", "Website"} {
		r, ok := view.Find(label)
		if !ok {
			t.Fatalf("missing %q; texts: %v", label, view.Texts())
		}
		if label == "Before [Mixed] after" {
			view.ClickAt(r.X+75, r.Y+r.H/2)
		} else {
			view.ClickAt(r.X+12, r.Y+r.H/2)
		}
	}
	cancel()
	if err := view.Click("Photo"); err != nil {
		t.Fatal(err)
	}
	want := []string{"../photo.png", "sailry-image:call/0", "mark.svg", "guide.md", "https://example.com"}
	if !slices.Equal(opened, want) {
		t.Fatalf("opened %q, want %q", opened, want)
	}
}

func TestMarkdownImageAutomaticDownloadLimit(t *testing.T) {
	const size = (5 << 20) + 1
	client := new(testClient)
	asked, cancelled := 0, 0
	client.command = func(_ context.Context, req obj) (obj, error) {
		switch req["kind"] {
		case "download_file":
			asked++
			return obj{"kind": "file_download", "data": obj{"worktree": "tree", "path": "large.png", "size": size, "revision": strings.Repeat("a", 64), "stream": "s"}}, nil
		case "cancel_file_transfer":
			cancelled++
			return obj{}, nil
		default:
			t.Fatal(req)
			return nil, ErrUnavailable
		}
	}
	file := Source{Session: "s", Worktree: "tree", Path: "large.png", Size: size}
	links := Links{Origin: Origin{Session: "s", Worktree: "tree"}, Client: client, Published: []Source{file}}
	if _, err := links.loader(t.Context())(file.Path); err == nil || asked != 0 || client.downloads != 0 || !links.localImage(file.Path) {
		t.Fatal("known large image must remain tappable without fetching")
	}
	links.Published = nil
	if _, err := links.loader(t.Context())(file.Path); err == nil || asked != 1 || cancelled != 1 || client.downloads != 0 {
		t.Fatal("unknown size must stop at the descriptor", asked, cancelled, client.downloads)
	}
	// A direct open is not subject to the passive limit. The fake payload
	// is deliberately empty; only the stream count matters here.
	_, _ = Read(t.Context(), client, file)
	if asked != 2 || client.downloads != 1 {
		t.Fatal("explicit open was blocked")
	}
}

func TestMarkdownImageCacheAndNetworkBoundary(t *testing.T) {
	pixel := color.RGBA{R: 255, B: 255, A: 255}
	bitmap := image.NewRGBA(image.Rect(0, 0, 132, 76))
	draw.Draw(bitmap, bitmap.Bounds(), image.NewUniform(pixel), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, bitmap); err != nil {
		t.Fatal(err)
	}
	client := &testClient{body: buf.Bytes()}
	var requests atomic.Int32
	client.command = func(_ context.Context, req obj) (obj, error) {
		requests.Add(1)
		data := req["data"].(obj)
		if req["kind"] != "download_file" || data["path"] != "img/mark.png" || data["worktree"] != "tree" {
			t.Errorf("unexpected request: %v", req)
			return nil, ErrUnavailable
		}
		return obj{"kind": "file_download", "data": obj{"worktree": "tree", "path": data["path"], "stamp": "published", "revision": strings.Repeat("a", 64), "stream": "stream", "size": len(client.body)}}, nil
	}
	var opened []string
	links := Links{Context: t.Context(), Client: client, Origin: Origin{Worktree: "tree", Session: "chat"},
		Published: []Source{{Session: "chat", Worktree: "tree", Path: "img/mark.png", FileRevision: "published"}},
		Open:      func(_ *ui.Context, _ Origin, raw string) { opened = append(opened, raw) },
	}
	const text = `Select this text

![Mark][icon]

[![Explicit](ignored.png)](guide.md)

![Again](img/mark.png) ![External](https://example.com/mark.png)

![Loopback](http://localhost/mark.png)

![Network](//server/mark.png)

[icon]: img/mark.png`
	var selected bool
	view := ui.NewTester(func(c *ui.Context) {
		col := ui.Column(c).Fill()
		col.Children(func() {
			md := markdown.View(c, text, links.Markdown(c, col)).Selectable()
			selected = len(md.SelectedTexts()) != 0
		})
	}, 390, 844)
	var x, y float32
	for deadline := time.Now().Add(2 * time.Second); ; {
		view.Frame()
		r, ok := view.Find("Mark")
		x, y = r.X+66, r.Y+38
		if ok && view.Image().RGBAAt(int(x), int(y)) == pixel {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bitmap not displayed: %v, %v, requests=%d", r, view.Texts(), requests.Load())
		}
		time.Sleep(time.Millisecond)
	}
	r, _ := view.Find("Select this text")
	view.Press(r.X+3, r.Y+r.H/2)
	view.Move(x, y)
	view.Release(x, y)
	view.Frame()
	if !selected || len(opened) != 0 {
		t.Fatalf("drag selection: selected=%v, opened=%q", selected, opened)
	}
	view.ClickAt(x, y)
	if !slices.Equal(opened, []string{"img/mark.png"}) {
		t.Fatalf("bitmap click after text selection: %q", opened)
	}
	view.FingerDown(x, y)
	view.Advance(50 * time.Millisecond)
	view.FingerUp(x, y)
	view.Advance(800 * time.Millisecond)
	r, _ = view.Find("[Explicit]")
	view.ClickAt(r.X+20, r.Y+r.H/2)
	for _, label := range []string{"Again", "External", "Loopback", "Network"} {
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 1 || !slices.Equal(opened, []string{"img/mark.png", "img/mark.png", "guide.md"}) {
		t.Fatalf("requests: %d; opened: %q", requests.Load(), opened)
	}
}
