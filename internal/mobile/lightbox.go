package mobile

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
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

func (b *lightbox) input(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputZoom:
		b.dragging = false
		b.scale(ev.Scale, ev.X-b.viewport.X/2, ev.Y-b.viewport.Y/2)
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		b.drag, b.dragging = ui.Point{X: ev.X, Y: ev.Y}, true
		if ev.Clicks == 2 {
			if b.zoom > 1 {
				b.zoom, b.pan = 1, ui.Point{}
			} else {
				b.scale(2/b.zoom, ev.X-b.viewport.X/2, ev.Y-b.viewport.Y/2)
			}
		}
	case ui.InputPointerMove:
		if !b.dragging {
			return false
		}
		b.pan.X += ev.X - b.drag.X
		b.pan.Y += ev.Y - b.drag.Y
		b.drag = ui.Point{X: ev.X, Y: ev.Y}
		b.constrain()
	case ui.InputPointerUp:
		b.dragging = false
	default:
		return false
	}
	return true
}

func boxButton(c *ui.Context, name string, mark *ui.SVG, disabled bool, action func()) {
	target := ui.Box(c.Key(name)).Size(44, 44).Center().Shrink(0).Disabled(disabled)
	if disabled {
		target.Opacity(.35)
	}
	button(target, name, action).Children(func() { icon(c, mark, 21, outgoingText) })
}

func previewButton(c *ui.Context, title string, action func()) {
	button(ui.Box(c.Key(title)).Height(44).AlignSelf(ui.Center).PaddingX(18).Radius(22).Background(outgoingText.Alpha(.16)).Center(), title, action).Children(func() { label(c, title, 15, outgoingText) })
}

func (a *app) originalButton(c *ui.Context, p *linkedDocument) {
	if a.canViewOriginal(p) {
		previewButton(c, i18n.T("attachment_view_original"), func() { a.viewOriginal(p) })
	}
}

func (b *lightbox) controls(c *ui.Context) {
	ui.Row(c).Height(50).Shrink(0).AlignSelf(ui.Center).Radius(25).Background(outgoingText.Alpha(.09)).PaddingX(5).Center().Children(func() {
		boxButton(c, i18n.T("viewer_less"), zoomLess, b.zoom <= .5, func() { b.scale(1/1.5, 0, 0) })
		ui.Box(c).Width(58).Center().Children(func() { label(c, fmt.Sprintf("%.0f%%", 100*b.zoom), 14, outgoingText) })
		boxButton(c, i18n.T("viewer_more"), zoomMore, b.zoom >= 6, func() { b.scale(1.5, 0, 0) })
		ui.Box(c).Size(1, 18).MarginX(5).Background(outgoingText.Alpha(.2))
		boxButton(c, i18n.T("viewer_rotate"), rotateMedia, false, func() { b.angle = (b.angle + 90) % 360; b.pan = ui.Point{} })
		boxButton(c, i18n.T("viewer_reset"), resetMedia, false, func() { *b = lightbox{zoom: 1} })
	})
}

func (b *lightbox) picture(c *ui.Context, area ui.Element, body document.Content) {
	r := area.Bounds()
	if r.W <= 0 || r.H <= 0 {
		if b.viewport.X == 0 {
			b.viewport.X = -1
			c.Invalidate()
		}
		return
	}
	var iw, ih float32
	if body.Bitmap != nil {
		w, h := body.Bitmap.Size()
		iw, ih = float32(w), float32(h)
	} else {
		iw, ih = body.Vector.Size()
	}
	b.fit(r.W, r.H, iw, ih)
	// Track the press so touch scrolling cannot cancel the image drag
	// once the finger crosses the system's movement threshold.
	area.PressedPointer()
	area.HandleInput(b.input)
	w, h := b.fitted.X*b.zoom, b.fitted.Y*b.zoom
	if b.angle%180 != 0 {
		w, h = h, w
	}
	var pic ui.Element
	if body.Bitmap != nil {
		pic = ui.Image(c, body.Bitmap).Fit(ui.Contain)
	} else {
		pic = ui.Icon(c, body.Vector)
	}
	pic.Absolute().Size(w, h).Left((r.W-w)/2 + b.pan.X).Top((r.H-h)/2 + b.pan.Y).Rotate(float32(b.angle)).IgnoreInput(true)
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

func (a *app) lightboxView(c *ui.Context, p *linkedDocument, name string, body document.Content, loading bool, issue error, close, retry func(), noSave bool, save func()) {
	b := &p.box
	if b.zoom == 0 {
		b.zoom = 1
	}
	top, right, bottom, left := c.SafeArea()
	meta := publicationInfo(p.source)
	mime := p.source.MediaType
	if p.attachment != nil {
		meta = attachmentSize(*p.attachment)
		mime = p.attachment.MediaType()
	}
	if p.saved {
		meta = i18n.T("attachment_saved")
	} else if p.failed {
		meta = i18n.T("attachment_retry_save")
	}
	ui.Overlay(c, func() {
		root := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(boxShade).Modal().Role(ui.RoleDialog).Label(name).Padding(top, right, bottom+8, left)
		if root.OverlayShortcut(0, ui.KeyEscape) {
			close()
			return
		}
		root.Children(func() {
			ui.Row(c).FillWidth().Height(56).Shrink(0).PaddingX(6).Gap(6).AlignItems(ui.Center).Children(func() {
				boxButton(c, i18n.T("common_close"), closeIcon, false, close)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(2).Children(func() {
					label(c, name, 16, outgoingText).Ellipsis("…")
					if meta != "" {
						label(c, meta, 14, outgoingText.Alpha(.7))
					}
				})
				switch {
				case p.saving:
					ui.Spinner(c).Size(20, 20).MarginX(12).TextColor(outgoingText).Label(i18n.T("common_saving"))
				case p.saved:
					boxButton(c, i18n.T("attachment_saved"), check, true, save)
				default:
					title := i18n.T("attachment_save")
					if p.failed {
						title = i18n.T("attachment_retry_save")
					}
					boxButton(c, title, saveIcon, noSave, save)
				}
			})
			stage := ui.Column(c.Key("canvas")).FillWidth().Grow(1).Basis(0).MinHeight(0).Clip().Center().Gap(12)
			shown := false
			stage.Children(func() {
				switch {
				case body.Bitmap != nil || body.Vector != nil:
					b.picture(c, stage, body)
					shown = true
				case len(body.Video) > 0:
					shown = document.MovieView(c, a.win, body.Video, movieMime(name, mime), b.zoom, b.angle, b.pan.X, b.pan.Y)
					if !shown {
						label(c, i18n.T("attachment_preview_unavailable"), 15, outgoingText)
					}
				case loading:
					ui.Spinner(c).Size(24, 24).TextColor(outgoingText).Label(i18n.T("attachment_loading_preview"))
				default:
					message := i18n.T("attachment_preview_failed")
					switch {
					case errors.Is(issue, wire.ErrFileChanged):
						message = i18n.T("file_changed_remotely")
						retry = nil
					case errors.Is(issue, document.ErrUnavailable):
						message = i18n.T("attachment_preview_unavailable")
						// Even an undecodable original can have a usable thumbnail.
						if !a.canRetryThumbnail(p) {
							retry = nil
						}
					case noSave && p.attachment != nil:
						message = i18n.T("attachment_not_available_offline")
						retry = nil
					}
					label(c, message, 15, outgoingText)
					if retry != nil {
						previewButton(c, i18n.T("attachment_retry_preview"), retry)
						a.originalButton(c, p)
					}
				}
			})
			if shown {
				if issue != nil {
					a.originalButton(c, p)
				}
				b.controls(c)
			}
		})
	})
}
