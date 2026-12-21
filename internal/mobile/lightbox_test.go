package mobile

import (
	"io"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func TestLightboxFromMessageAndPublication(t *testing.T) {
	a, v := threadTester(t, 2)
	th := a.thread
	th.draft = "Unsent notes"
	f := sampleAttachment("photos")
	th.items = []inbox.Message{{ID: "attachment", User: true, Files: []inbox.Attachment{f}}}
	a.changed()
	testResize(v, 320, 620)
	v.SetInsets(44, 0, 30, 0)
	v.Frame()
	tap(t, v, "Preview "+f.Name())
	p := a.reader
	if p == nil || !v.HasText("100%") || !v.HasText("Save attachment") || p.box.fitted.X <= 0 {
		t.Fatal(v.Texts())
	}
	for _, label := range []string{"Close", "Zoom out", "Zoom in", "Rotate clockwise", "Reset view", "Save attachment"} {
		if r, ok := v.Find(label); !ok || r.Y < 44 || r.Y+r.H > 590 || r.X < 0 || r.X+r.W > 320 || r.W < 44 || r.H < 44 {
			t.Fatalf("invalid control %s: %v", label, r)
		}
	}
	tap(t, v, "Zoom in")
	if !v.HasText("150%") || p.box.zoom != 1.5 {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Zoom out")
	tap(t, v, "Rotate clockwise")
	if p.box.angle != 90 || p.box.fitted.X > 320 || p.box.fitted.Y > p.box.viewport.Y {
		t.Fatal(p.box)
	}
	tap(t, v, "Reset view")
	if p.box.angle != 0 || p.box.zoom != 1 {
		t.Fatal(p.box)
	}
	tap(t, v, "Close")
	if a.reader != nil || th.draft != "Unsent notes" || p.ctx.Err() == nil {
		t.Fatal("message reader was not released")
	}
	parent := a.pushReader(th.ctx, document.Source{Path: "notes.md"})
	parent.view.Anchor = "keep"
	child := a.pushReader(th.ctx, document.Source{Path: "output.png"})
	child.content = document.Content{Format: document.Image, Bitmap: signInPreview().bitmap}
	a.changed()
	v.Frame()
	v.Frame()
	tap(t, v, "Rotate clockwise")
	tap(t, v, "Zoom in")
	testResize(v, 700, 350)
	v.SetInsets(0, 34, 16, 34)
	v.Frame()
	v.Advance(time.Second)
	if child.box.angle != 90 || child.box.zoom != 1.5 || child.box.viewport.X <= child.box.viewport.Y {
		t.Fatal(child.box)
	}
	a.back()
	if a.reader != parent || parent.ctx.Err() != nil || parent.view.Anchor != "keep" {
		t.Fatal("lost parent")
	}
}

func TestLightboxOriginalRetryGuards(t *testing.T) {
	a, v := threadTester(t, 2)
	a.client, a.demo, a.overview.Connected = &attachmentClient{}, nil, true
	spec := wire.Object{"name": "photo.png", "media_type": "image/png", "size": 128, "revision": "r"}
	f := inbox.Attachment{Item: wire.Object{"id": "img", "spec": spec}}
	thumb := &mediaAsset{id: "img", revision: "r", failed: true}
	a.thread.media.recent = []*mediaAsset{thumb}
	a.openMedia(f, "turn", "tree")
	p := a.reader
	title := i18n.T("attachment_view_original")
	for _, size := range []int64{-1, 0, document.Image.Limit() + 1} {
		spec["size"] = size
		a.changed()
		v.Frame()
		if v.HasText(title) || p.loading {
			t.Fatal("original offered for invalid size", size)
		}
	}
	spec["size"] = 128
	delete(spec, "revision")
	a.changed()
	v.Frame()
	if v.HasText(title) || p.loading {
		t.Fatal("unsigned attachment offered a download")
	}
	spec["revision"] = "r"
	p.issue = wire.ErrFileChanged
	a.retryThumbnail(p, thumb)
	if p.issue != wire.ErrFileChanged || len(a.thread.media.recent) != 1 {
		t.Fatal("stale retry discarded a newer error")
	}
	a.changed()
	v.Frame()
	if v.HasText(title) || v.HasText("Retry preview") {
		t.Fatal("changed attachment offered a retry")
	}
	p.issue = document.ErrUnavailable
	p.original = []byte("undecodable original")
	a.changed()
	v.Frame()
	if v.HasText(title) || !v.HasText("Retry preview") || !v.HasText("Save attachment") {
		t.Fatal("an undecodable original must not block thumbnail retry or save", v.Texts())
	}
	p.issue, p.original = io.ErrUnexpectedEOF, nil
	thumb.bitmap, thumb.failed = signInPreview().bitmap, false
	a.changed()
	v.Frame()
	tap(t, v, "Zoom in")
	tap(t, v, "Rotate clockwise")
	if !v.HasText(title) || p.loading || p.box.zoom != 1.5 || p.box.angle != 90 {
		t.Fatal("failed upgrade should keep the thumbnail interactive", v.Texts())
	}
	// Completing the upgrade must not reset the current transform. The
	// reader owns the original even if the connection is then lost.
	p.original = sampleAttachment("photos").Item["sample"].(*mediaAsset).data
	p.content, p.issue = document.Visual(document.Image, p.original)
	a.overview.Connected = false
	a.changed()
	v.Frame()
	if p.issue != nil || v.HasText(title) || !v.HasText("Save attachment") || p.box.zoom != 1.5 || p.box.angle != 90 {
		t.Fatal("lost the original or the active transform", p.issue, v.Texts())
	}
}

func TestLightboxContinuousTouch(t *testing.T) {
	a, v := threadTester(t, 2)
	p := a.pushReader(a.thread.ctx, document.Source{Path: "photo.png"})
	p.content = document.Content{Format: document.Image, Bitmap: signInPreview().bitmap}
	a.changed()
	testResize(v, 390, 760)
	v.Frame()
	v.Frame()
	p.box.scale(4, 0, 0)
	a.changed()
	v.Frame()
	testFingerDown(v, 155, 320)
	v.Frame()
	for i := 1; i <= 12; i++ {
		x, y := float32(i*6), float32(i*4)
		if i == 6 {
			// Replacing the preview must not release the current press.
			p.content.Bitmap = signInPreview().bitmap
			a.changed()
			v.Frame()
		}
		testFingerMove(v, 155+x, 320+y)
		v.Advance(16 * time.Millisecond)
		if p.box.pan.X != x || p.box.pan.Y != y {
			t.Fatalf("move %d: want %.0f,%.0f, got %+v", i, x, y, p.box)
		}
	}
	testFingerUp(v, 227, 368)
	v.Frame()
	if p.box.dragging {
		t.Fatal("gesture still active after release")
	}
	testFingerDown(v, 180, 350)
	testFingerMove(v, 180, 280)
	v.Frame()
	if p.box.pan != (ui.Point{X: 72, Y: -22}) {
		t.Fatalf("second vertical drag: %+v", p.box)
	}
	v.FingerCancel()
	v.Frame()
	if p.box.dragging || p.box.pan != (ui.Point{X: 72, Y: -22}) {
		t.Fatalf("system cancellation: %+v", p.box)
	}
}

func TestLightboxTouchAndPanBounds(t *testing.T) {
	var b lightbox
	b.fit(320, 480, 640, 480)
	testZoom(&b, 2, 220, 240)
	if b.pan.X != -60 || b.pan.Y != 0 || b.zoom != 2 {
		t.Fatal(b)
	}
	b.input(ui.InputEvent{Kind: ui.InputPointerDown, X: 50, Y: 25})
	testPan(&b, 900, 900)
	b.input(ui.InputEvent{Kind: ui.InputPointerUp})
	if b.pan.X != 160 || b.pan.Y != 0 || b.dragging {
		t.Fatal(b)
	}
	b.input(ui.InputEvent{Kind: ui.InputPointerDown, Clicks: 2, X: 80, Y: 70})
	if b.zoom != 1 || b.pan.X != 0 {
		t.Fatal(b)
	}
	b.scale(400, 0, 0)
	if b.zoom != 6 {
		t.Fatal(b)
	}
	b.scale(.001, 0, 0)
	if b.zoom != .5 {
		t.Fatal(b)
	}
}
func TestLightboxMovieFallback(t *testing.T) {
	a, v := threadTester(t, 2)
	p := a.pushReader(a.thread.ctx, document.Source{Path: "result.mov"})
	p.content = document.Content{Format: document.Movie, Video: []byte("unreadable")}
	a.changed()
	v.Frame()
	v.Frame()
	if !v.HasText("Close") || !v.HasText("Save attachment") || v.HasText("Rotate clockwise") {
		t.Fatal(v.Texts())
	}
	tap(t, v, "Close")
	large := inbox.Attachment{Item: wire.Object{"id": "big", "spec": wire.Object{"name": "clip.mp4", "media_type": "video/mp4", "size": 20 << 20, "revision": "v1"}}}
	client := &attachmentClient{}
	a.client, a.demo, a.overview.Connected = client, nil, true
	a.openMedia(large, "turn", "tree")
	a.changed()
	v.Frame()
	v.Frame()
	if client.calls != 0 || !v.HasText("Save attachment") || v.HasText("Zoom in") {
		t.Fatal(client.calls, v.Texts())
	}
}
