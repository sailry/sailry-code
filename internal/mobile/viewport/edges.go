// Package viewport keeps scrolling content separate from the fixed chrome.
package viewport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PageWidth bounds the reading column, independently of orientation and
// device type. The window background and modal scrim still cover the screen.
const PageWidth = 760

func ContentWidth(c *ui.Context) float32 {
	w, _ := windowSize(c)
	_, right, _, left := safeArea(c)
	return min(PageWidth, max(0, w-left-right))
}

// Scroll and List keep the fade local to the two exposed edges. A gradient
// mask on a moving subtree forces the renderer to rasterize every nested clip
// again on each touch or navigation frame.
func Scroll(c *ui.Context) ui.Element {
	return Fade(c, verticalScroll(c), nil, 0)
}

func Fade(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32) ui.Element {
	// A solid overlay would cut through the light page's background gradient.
	return edges(c, e, s, func() float32 { return cover }, false)
}

// Surface fades rows inside an opaque card, including under a floating dock.
func Surface(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32) ui.Element {
	return edges(c, e, s, func() float32 { return cover }, true)
}

// LiveSurface samples the dock clearance at paint time. Keyboard motion
// changes the fade without replacing the list or its scroll owner.
func LiveSurface(c *ui.Context, e ui.Element, s *ui.ScrollState, cover func() float32) ui.Element {
	return edges(c, e, s, cover, true)
}

// ChatFade tracks the list's pixel offset independently of its row anchor.
func ChatFade(c *ui.Context, e ui.Element) ui.Element {
	return scrollEdges(c, e, nil, func() float32 { return 0 }, false, func(p *ui.Painter, r ui.Rect, color s.Color) {
		// Keep the exposed side gutters and their page wash untouched.
		if r.W <= 24 {
			return
		}
		r.X += 12
		r.W -= 24
		p.FillGradient(r, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
			{Color: color.Alpha(.52)},
			{Color: color.Alpha(.22), At: .32},
			{Color: color.Alpha(.06), At: .72},
			{Color: color.Alpha(0), At: 1},
		}}, 0)
	})
}

func edgeColor(p *ui.Painter, surface bool) s.Color {
	if surface {
		return p.Theme().Surface
	}
	return p.Theme().Background
}

func edges(c *ui.Context, e ui.Element, st *ui.ScrollState, cover func() float32, surface bool) ui.Element {
	return scrollEdges(c, e, st, cover, surface, func(p *ui.Painter, r ui.Rect, color s.Color) {
		if surface || p.Theme().Dark {
			p.FillGradient(r, ui.LinearGradient{Angle: 180, From: color, To: color.Alpha(0)}, 0)
		}
	})
}

func scrollEdges(c *ui.Context, e ui.Element, st *ui.ScrollState, cover func() float32, surface bool, drawTop func(*ui.Painter, ui.Rect, s.Color)) ui.Element {
	if st == nil {
		st = ui.NewScrollState()
	}
	return trackEdges(c, e, st).DrawOver(func(p *ui.Painter, r ui.Rect) {
		// The final scroll region may extend under the system bar.
		height := c.Size().Peek().Height
		bottom := c.SafeArea().Peek().Bottom
		r.H = min(r.H, height-bottom-r.Y)
		if r.H <= 0 {
			return
		}
		color := edgeColor(p, surface)
		y, maxY := verticalOffset(st)
		if top := min(max(0, y), 16, r.H*.15); top > 0 {
			drawTop(p, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top}, color)
		}
		drawBottom(p, r, maxY-y, cover(), color)
	})
}

func drawBottom(p *ui.Painter, r ui.Rect, remaining, cover float32, color s.Color) {
	fade := min(max(0, remaining), 18, r.H*.15)
	if cover > 0 {
		fade = min(cover, r.H*.4)
	}
	if fade > 0 {
		p.FillGradient(ui.Rect{X: r.X, Y: r.Y + r.H - fade, W: r.W, H: fade}, ui.LinearGradient{Angle: 180, From: color.Alpha(0), To: color}, 0)
	}
}

// Inbox clips the entire virtual list at the card edge after the shortcuts
// disappear. This clip stays still while Android stretches the list at either end.
func Inbox(c *ui.Context, e ui.Element, s *ui.ScrollState, cover, header, collapse float32, pinned bool) {
	if pinned {
		clipInbox(e, header)
	}
	card := func(r ui.Rect, y float32) ui.Rect {
		skip := max(0, collapse-y) + header
		return ui.Rect{X: r.X + 10, Y: r.Y + skip, W: r.W - 20, H: r.H - skip}
	}
	trackEdges(c, e, s).Draw(func(p *ui.Painter, r ui.Rect) {
		y, _ := verticalOffset(s)
		box := card(r, y)
		if box.H > 0 {
			p.Fill(box, p.Theme().Surface, 23)
		}
	}).DrawOver(func(p *ui.Painter, r ui.Rect) {
		y, _ := verticalOffset(s)
		box := card(r, y)
		if box.H <= 0 {
			return
		}
		ink := p.Theme().Surface
		if pinned && y > collapse {
			cap := box
			cap.H = min(cap.H, 46)
			p.FillGradient(cap, ui.LinearGradient{Angle: 180, Stops: []ui.GradientStop{
				{Color: ink}, {Color: ink.Alpha(0), At: .42}, {Color: ink.Alpha(0), At: 1},
			}}, 23)
		}
		// Round the bottom fade too, so it cannot square off the card
		// underneath the floating dock.
		fade := min(cover, box.H*.4)
		if fade > 0 {
			box.Y += box.H - fade
			box.H = fade
			p.FillGradient(box, ui.LinearGradient{Angle: 180, From: ink.Alpha(0), To: ink}, 23)
		}
	})
}

const CardGap = 12

func Card(c *ui.Context) ui.Element {
	return CardRow(c, true, true)
}

// CardRow draws one section across virtual rows. Round only the two
// exposed ends so long groups do not have to lay out every row at once.
func CardRow(c *ui.Context, first, last bool) ui.Element {
	var top, bottom float32
	if first {
		top = 22
	}
	if last {
		bottom = 22
	}
	return cardRow(c, top, bottom)
}

// Strip lets input controls scroll without fading a key at either limit.
func Strip(c *ui.Context) ui.Element {
	return strip(c, false)
}

func SurfaceStrip(c *ui.Context) ui.Element {
	return strip(c, true)
}

func strip(c *ui.Context, surface bool) ui.Element {
	e := horizontalScroll(c)
	s := ui.NewScrollState()
	return trackEdges(c, e, s).DrawOver(func(p *ui.Painter, r ui.Rect) {
		color := edgeColor(p, surface)
		x, maxX := horizontalOffset(s)
		if l := min(18, max(0, x), r.W*.15); l > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: l, H: r.H}, ui.LinearGradient{Angle: 90, From: color, To: color.Alpha(0)}, 0)
		}
		if right := min(18, max(0, maxX-x), r.W*.15); right > 0 {
			p.FillGradient(ui.Rect{X: r.X + r.W - right, Y: r.Y, W: right, H: r.H}, ui.LinearGradient{Angle: 90, From: color.Alpha(0), To: color}, 0)
		}
	})
}
