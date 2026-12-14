// Package viewport keeps scrolling content separate from the fixed chrome.
package viewport

import "github.com/egoist/mygo/ui"

// PageWidth bounds the reading column, independently of orientation and
// device type. The window background and modal scrim still cover the screen.
const PageWidth = 760

func ContentWidth(c *ui.Context) float32 {
	w, _ := c.Size()
	_, right, _, left := c.SafeArea()
	return min(PageWidth, max(0, w-left-right))
}

// Scroll and List keep the fade local to the two exposed edges. A gradient
// mask on a moving subtree forces the renderer to rasterize every nested clip
// again on each touch or navigation frame.
func Scroll(c *ui.Context) ui.Element {
	return Fade(c, ui.Scroll(c), nil, 0)
}

func List(c *ui.Context, s *ui.ListState, n int, row ...func(int)) ui.Element {
	return Surface(c, ui.List(c, s, n, row...), nil, 0)
}

func Fade(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32) ui.Element {
	// A solid overlay would cut through the light page's background gradient.
	return edges(c, e, s, cover, c.Theme().Background, c.Theme().Dark)
}

// Surface fades rows inside an opaque card, including under a floating dock.
func Surface(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32) ui.Element {
	return edges(c, e, s, cover, c.Theme().Surface, true)
}

// ChatFade tracks the list's pixel offset independently of its row anchor.
func ChatFade(c *ui.Context, e ui.Element) ui.Element {
	color := c.Theme().Background
	return scrollEdges(c, e, nil, 0, color, func(p *ui.Painter, r ui.Rect) {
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

func edges(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32, color ui.Color, fadeTop bool) ui.Element {
	var drawTop func(*ui.Painter, ui.Rect)
	if fadeTop {
		drawTop = func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{Angle: 180, From: color, To: color.Alpha(0)}, 0)
		}
	}
	return scrollEdges(c, e, s, cover, color, drawTop)
}

func scrollEdges(c *ui.Context, e ui.Element, s *ui.ScrollState, cover float32, color ui.Color, drawTop func(*ui.Painter, ui.Rect)) ui.Element {
	if s == nil {
		s = ui.Local(e, "edge", func() ui.ScrollState { return ui.ScrollState{} })
	}
	_, height := c.Size()
	_, _, bottom, _ := c.SafeArea()
	return e.TrackScroll(s).Scrollbars(false).DrawOver(func(p *ui.Painter, r ui.Rect) {
		// The final scroll region may extend under the system bar.
		r.H = min(r.H, height-bottom-r.Y)
		if r.H <= 0 {
			return
		}
		if top := min(max(0, s.Y), 16, r.H*.15); drawTop != nil && top > 0 {
			drawTop(p, ui.Rect{X: r.X, Y: r.Y, W: r.W, H: top})
		}
		drawBottom(p, r, s, cover, color)
	})
}

func drawBottom(p *ui.Painter, r ui.Rect, s *ui.ScrollState, cover float32, color ui.Color) {
	fade := min(max(0, s.MaxY-s.Y), 18, r.H*.15)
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
		e.ClipInset(header, 10, 0, 10, 23)
	}
	ink := c.Theme().Surface
	card := func(r ui.Rect) ui.Rect {
		skip := max(0, collapse-s.Y) + header
		return ui.Rect{X: r.X + 10, Y: r.Y + skip, W: r.W - 20, H: r.H - skip}
	}
	e.TrackScroll(s).Scrollbars(false).Draw(func(p *ui.Painter, r ui.Rect) {
		box := card(r)
		if box.H > 0 {
			p.Fill(box, ink, 23)
		}
	}).DrawOver(func(p *ui.Painter, r ui.Rect) {
		box := card(r)
		if box.H <= 0 {
			return
		}
		if pinned && s.Y > collapse {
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
	return ui.Column(c).FillWidth().Background(c.Theme().Surface).Radius(top, top, bottom, bottom)
}

// Sections keeps the clipping boundary still while finite cards scroll.
func Sections(c *ui.Context) ui.Element {
	return Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}

func CardList(c *ui.Context, state *ui.ListState, n int, row ...func(int)) ui.Element {
	return Fade(c, ui.List(c, state, n, row...), nil, 0).Fill().MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}

// Frame clips the moving rows, never the stationary background or controls.
func Frame(c *ui.Context) ui.Element {
	return Card(c).Grow(1).Basis(0).MinHeight(0).ClipInset(0, 0, 0, 0, 22)
}

// Strip lets input controls scroll without fading a key at either limit.
func Strip(c *ui.Context) ui.Element {
	return strip(c, c.Theme().Background)
}

func SurfaceStrip(c *ui.Context) ui.Element {
	return strip(c, c.Theme().Surface)
}

func strip(c *ui.Context, color ui.Color) ui.Element {
	e := ui.ScrollHorizontal(c).Scrollbars(false)
	s := ui.Local(e, "strip", func() ui.ScrollState { return ui.ScrollState{} })
	return e.TrackScroll(s).DrawOver(func(p *ui.Painter, r ui.Rect) {
		if l := min(18, max(0, s.X), r.W*.15); l > 0 {
			p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: l, H: r.H}, ui.LinearGradient{Angle: 90, From: color, To: color.Alpha(0)}, 0)
		}
		if right := min(18, max(0, s.MaxX-s.X), r.W*.15); right > 0 {
			p.FillGradient(ui.Rect{X: r.X + r.W - right, Y: r.Y, W: right, H: r.H}, ui.LinearGradient{Angle: 90, From: color.Alpha(0), To: color}, 0)
		}
	})
}
