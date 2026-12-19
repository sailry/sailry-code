package mobile

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
)

var (
	rotateMedia = glyph("<path d='M21 10a9 9 0 1 0-2 8M21 4v6h-6'/>")
	resetMedia  = glyph("<path d='M3 9V4h5m8 0h5v5m0 6v5h-5M8 20H3v-5'/>")
	zoomMore    = glyph("<path d='M5 12h14M12 5v14'/>")
	zoomLess    = glyph("<path d='M5 12h14'/>")
)

func isVisual(f document.Format) bool {
	return f == document.Image || f == document.Vector || f == document.Movie
}

// Each reader owns one transform. Pan is in viewport points, independent
// of orientation. A quarter turn recomputes the fit, not just the angle.
type lightbox struct {
	lightboxBindings
	zoom             float32
	angle            int
	pan, drag        ui.Point
	dragging         bool
	viewport, fitted ui.Point
}

func (b *lightbox) fit(w, h, iw, ih float32) {
	if b.zoom == 0 {
		b.zoom = 1
	}
	if b.angle%180 != 0 {
		iw, ih = ih, iw
	}
	b.viewport = ui.Point{X: w, Y: h}
	factor := min(w/max(iw, 1), h/max(ih, 1))
	b.fitted = ui.Point{X: iw * factor, Y: ih * factor}
	b.constrain()
}

func (b *lightbox) constrain() {
	x := max(0, (b.fitted.X*b.zoom-b.viewport.X)/2)
	y := max(0, (b.fitted.Y*b.zoom-b.viewport.Y)/2)
	b.pan.X = min(x, max(-x, b.pan.X))
	b.pan.Y = min(y, max(-y, b.pan.Y))
}

func (b *lightbox) scale(factor, x, y float32) {
	if !(factor > 0) || b.zoom <= 0 {
		return
	}
	z := max(float32(.5), min(6, b.zoom*factor))
	b.pan.X = (b.pan.X-x)*z/b.zoom + x
	b.pan.Y = (b.pan.Y-y)*z/b.zoom + y
	b.zoom = z
	b.constrain()
}

func (b *lightbox) press(x, y float32, clicks int) {
	b.drag, b.dragging = ui.Point{X: x, Y: y}, true
	if clicks == 2 {
		if b.zoom > 1 {
			b.zoom, b.pan = 1, ui.Point{}
		} else {
			b.scale(2/b.zoom, x-b.viewport.X/2, y-b.viewport.Y/2)
		}
	}
}

func (b *lightbox) move(x, y float32) bool {
	if !b.dragging {
		return false
	}
	b.pan.X += x - b.drag.X
	b.pan.Y += y - b.drag.Y
	b.drag = ui.Point{X: x, Y: y}
	b.constrain()
	return true
}

func movieMime(name, media string) string {
	kind, _, _ := strings.Cut(strings.ToLower(media), ";")
	switch kind {
	case "video/mp4", "video/webm", "video/quicktime":
		return kind
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	}
	return "video/mp4"
}
