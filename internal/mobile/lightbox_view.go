package mobile

import (
	"bytes"
	"errors"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type visualPreview struct {
	body    document.Content
	loading bool
	issue   error
	noSave  bool
}

func visualPreviewEqual(a, b visualPreview) bool {
	return a.body.Format == b.body.Format &&
		a.body.FileRevision == b.body.FileRevision &&
		a.body.FileStamp == b.body.FileStamp &&
		a.body.FileSize == b.body.FileSize &&
		a.body.Text == b.body.Text &&
		bytes.Equal(a.body.Video, b.body.Video) &&
		a.body.Bitmap == b.body.Bitmap &&
		a.body.Vector == b.body.Vector &&
		a.loading == b.loading &&
		a.issue == b.issue &&
		a.noSave == b.noSave
}

type lightboxBindings struct {
	app   *app
	image *ui.Memo[ui.ImageSource]
}

func boxButton(c *ui.Context, name string, mark *ui.SVG, disabled bool, action func()) {
	target := ui.Box().Key(name).Style(s.Size(44), mediaCenter, s.Shrink(0)).Disabled(disabled)
	if disabled {
		target.Style(s.Opacity(.35))
	}
	button(target, name, action).Children(func() { icon(c, mark, 21, outgoingText) })
}

func previewButton(c *ui.Context, title string, action func()) {
	button(ui.Box().Key(title).Style(s.Height(44), s.AlignSelf(s.Center), s.PaddingX(18), s.Radius(22), s.Background(outgoingText.Alpha(.16)), mediaCenter), title, action).Children(func() { label(c, title, 15, outgoingText) })
}

func (a *app) originalButton(c *ui.Context, p *linkedDocument) {
	ui.Show(func() bool { a.observe(); return a.canViewOriginal(p) }, func() {
		previewButton(c, i18n.T("attachment_view_original"), a.action(func() { a.viewOriginal(p) }))
	})
}

func (b *lightbox) controls(c *ui.Context) {
	a := b.app
	zoom := ui.NewMemo(func() float32 { a.observe(); return b.zoom })
	ui.Row().Style(s.Height(50), s.Shrink(0), s.AlignSelf(s.Center), s.Radius(25), s.Background(outgoingText.Alpha(.09)), s.PaddingX(5), mediaCenter).Children(func() {
		ui.DynamicOn(func() bool { return zoom.Get() <= .5 }, func(disabled bool) {
			boxButton(c, i18n.T("viewer_less"), zoomLess, disabled, a.action(func() { b.scale(1/1.5, 0, 0) }))
		})
		ui.Box().Style(s.Width(58), mediaCenter).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("%.0f%%", 100*zoom.Get()) }).Style(s.FontSize(14), s.TextColor(outgoingText))
		})
		ui.DynamicOn(func() bool { return zoom.Get() >= 6 }, func(disabled bool) {
			boxButton(c, i18n.T("viewer_more"), zoomMore, disabled, a.action(func() { b.scale(1.5, 0, 0) }))
		})
		ui.Box().Style(s.Size(1, 18), s.MarginX(5), s.Background(outgoingText.Alpha(.2)))
		boxButton(c, i18n.T("viewer_rotate"), rotateMedia, false, a.action(func() { b.angle = (b.angle + 90) % 360; b.pan = ui.Point{} }))
		boxButton(c, i18n.T("viewer_reset"), resetMedia, false, a.action(func() { b.angle, b.zoom, b.pan, b.dragging = 0, 1, ui.Point{}, false }))
	})
}

func (b *lightbox) input(ev ui.InputEvent) bool {
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		b.press(ev.X, ev.Y, ev.Clicks)
	case ui.InputPointerUp:
		b.dragging = false
	default:
		return false
	}
	return true
}

func (b *lightbox) pinch(ev ui.Pinch) {
	b.dragging = false
	b.scale(ev.Scale, ev.X-b.viewport.X/2, ev.Y-b.viewport.Y/2)
}

// The canvas, rather than a particular bitmap, owns the press. Replacing a
// thumbnail therefore keeps a drag and its original coordinate system alive.
func (b *lightbox) picture(area ui.Element) {
	a, source := b.app, b.image
	// beta.14 clears the last touch coordinate before canceling a press.
	// Undo the resulting move to the window origin only on cancellation;
	// a normal drag or release at that same point is still valid.
	var beforeOrigin ui.Point
	var movedToOrigin bool
	area.OnPointer(func(ev ui.PointerEvent) {
		if source.Peek() == nil || ev.Button != 0 {
			return
		}
		in := ui.InputEvent{X: ev.X, Y: ev.Y, Button: ev.Button, Clicks: ev.Clicks}
		switch ev.Kind {
		case ui.PointerPress:
			movedToOrigin = false
			in.Kind = ui.InputPointerDown
		case ui.PointerMove:
			movedToOrigin = ev.Window == (ui.Point{})
			if movedToOrigin {
				beforeOrigin = b.pan
			}
			if b.move(ev.X, ev.Y) {
				a.changed()
			}
			return
		case ui.PointerRelease, ui.PointerCancel:
			if ev.Kind == ui.PointerCancel && b.dragging && movedToOrigin {
				b.pan = beforeOrigin
			}
			in.Kind = ui.InputPointerUp
		}
		if b.input(in) {
			a.changed()
		}
	}).OnPinch(func(ev ui.Pinch) {
		if source.Peek() == nil {
			return
		}
		b.pinch(ev)
		a.changed()
	})
	size := area.Size()
	ui.Show(func() bool { return source.Get() != nil }, func() {
		type geometry struct {
			width, height, iw, ih float32
			angle                 int
		}
		fitted := ui.NewSignal(ui.Point{})
		ui.Watch(func() geometry {
			a.observe()
			r := size.Get()
			g := geometry{width: r.Width, height: r.Height, angle: b.angle}
			switch src := source.Get().(type) {
			case *ui.Bitmap:
				w, h := src.Size()
				g.iw, g.ih = float32(w), float32(h)
			case *ui.SVG:
				g.iw, g.ih = src.Size()
			}
			return g
		}, func(g, _ geometry) {
			if g.width <= 0 || g.height <= 0 || g.iw <= 0 || g.ih <= 0 {
				fitted.Set(ui.Point{})
				return
			}
			b.fit(g.width, g.height, g.iw, g.ih)
			fitted.Set(b.fitted)
		})
		ui.Image(source).Fit(ui.Contain).PassThrough(true).Style(s.Position(s.Absolute), s.Dynamic(func() s.Attr {
			a.observe()
			r, fit := size.Get(), fitted.Get()
			w, h := fit.X*b.zoom, fit.Y*b.zoom
			if b.angle%180 != 0 {
				w, h = h, w
			}
			return s.Of(s.Width(w), s.Height(h), s.Left((r.Width-w)/2+b.pan.X), s.Top((r.Height-h)/2+b.pan.Y), s.Rotate(float32(b.angle)))
		}))
	})
}

func (a *app) lightboxView(c *ui.Context, p *linkedDocument, name string, preview func() visualPreview, close, retry, save func()) {
	b := &p.box
	if b.zoom == 0 {
		b.zoom = 1
	}
	b.app = a
	ui.OnCleanup(func() { b.lightboxBindings = lightboxBindings{}; b.dragging = false })
	// Selectors below read a shared snapshot; the canvas itself is never keyed
	// by a frame, transform, save result, thumbnail, or download progress.
	state := ui.NewMemoFunc(preview, visualPreviewEqual)
	b.image = ui.NewMemo(func() ui.ImageSource {
		content := state.Get().body
		if content.Bitmap != nil {
			return content.Bitmap
		}
		if content.Vector != nil {
			return content.Vector
		}
		return nil
	})
	ui.Overlay(func() {
		root := ui.Column().Style(s.Position(s.Absolute), s.Insets(0), s.Background(boxShade), s.Padding(func() s.Edges {
			in := c.SafeArea().Get()
			return s.Pad(in.Top, in.Right, in.Bottom+8, in.Left)
		})).Modal().Role(ui.RoleDialog).Label(name).OverlayShortcut(0, ui.KeyEscape, close)
		root.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Shrink(0), s.PaddingX(6), s.Gap(6), s.Align(s.Center)).Children(func() {
				boxButton(c, i18n.T("common_close"), closeIcon, false, close)
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(2)).Children(func() {
					label(c, name, 16, outgoingText).Style(s.Ellipsis("…"))
					ui.DynamicOn(func() string {
						a.observe()
						switch {
						case p.saved:
							return i18n.T("attachment_saved")
						case p.failed:
							return i18n.T("attachment_retry_save")
						case p.attachment != nil:
							return attachmentSize(*p.attachment)
						default:
							return publicationInfo(p.source)
						}
					}, func(meta string) {
						if meta != "" {
							label(c, meta, 14, outgoingText.Alpha(.7))
						}
					})
				})
				type status struct {
					saveState
					disabled bool
				}
				ui.DynamicOn(func() status { a.observe(); return status{p.saveState, state.Get().noSave} }, func(st status) {
					switch {
					case st.saving:
						ui.Spinner().Style(s.Size(20), s.MarginX(12), s.TextColor(outgoingText)).Label(i18n.T("common_saving"))
					case st.saved:
						boxButton(c, i18n.T("attachment_saved"), check, true, save)
					default:
						title := i18n.T("attachment_save")
						if st.failed {
							title = i18n.T("attachment_retry_save")
						}
						boxButton(c, title, saveIcon, st.disabled, a.action(save))
					}
				})
			})
			stage := ui.Column().Key("canvas").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Overflow(s.Clip), mediaCenter, s.Gap(12))
			movie := ui.NewSignal(false)
			stage.Children(func() {
				b.picture(stage)
				ui.Show(func() bool { return len(state.Get().body.Video) > 0 }, func() {
					mime := p.source.MediaType
					if p.attachment != nil {
						mime = p.attachment.MediaType()
					}
					video := state.Peek().body.Video
					ui.Box().Style(s.Size(s.Fill), mediaCenter, s.Scale(func() float32 { a.observe(); return b.zoom }), s.Rotate(func() float32 { a.observe(); return float32(b.angle) })).Children(func() {
						ok := document.MovieView(c, a.win, video, movieMime(name, mime), 1, 0, 0, 0)
						ui.AfterFrame(func() { movie.Set(ok) })
						if !ok {
							label(c, i18n.T("attachment_preview_unavailable"), 15, outgoingText)
						}
					})
				})
				type notice struct {
					message        string
					retry, loading bool
				}
				ui.DynamicOn(func() notice {
					st := state.Get()
					switch {
					case b.image.Get() != nil || len(st.body.Video) > 0:
						return notice{}
					case st.loading:
						return notice{loading: true}
					case errors.Is(st.issue, wire.ErrFileChanged):
						return notice{message: i18n.T("file_changed_remotely")}
					case errors.Is(st.issue, document.ErrUnavailable):
						return notice{message: i18n.T("attachment_preview_unavailable"), retry: a.canRetryThumbnail(p)}
					case st.noSave && p.attachment != nil:
						return notice{message: i18n.T("attachment_not_available_offline")}
					default:
						return notice{message: i18n.T("attachment_preview_failed"), retry: true}
					}
				}, func(n notice) {
					if n.loading {
						ui.Spinner().Style(s.Size(24), s.TextColor(outgoingText)).Label(i18n.T("attachment_loading_preview"))
						return
					}
					if n.message != "" {
						label(c, n.message, 15, outgoingText)
					}
					if n.retry && retry != nil {
						previewButton(c, i18n.T("attachment_retry_preview"), a.action(retry))
						a.originalButton(c, p)
					}
				})
			})
			ui.Show(func() bool { return b.image.Get() != nil || len(state.Get().body.Video) > 0 && movie.Get() }, func() {
				ui.Show(func() bool { return state.Get().issue != nil }, func() { a.originalButton(c, p) })
				b.controls(c)
			})
		})
	})
}
