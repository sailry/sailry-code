//go:build mygo1

package mobile

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

var reveal = s.Of(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 170 * time.Millisecond}, Colors: true, Height: true}), s.Enter(s.Collapse(true)), s.Exit(s.Collapse(true)))
var pageEase = ui.CubicBezier(.24, .72, .26, 1)

// Let the engine choose between a horizontal scroller and the page. Keep
// the page stationary until release and ignore a cancelled platform gesture.
func swipeBack(page ui.Element, back func()) {
	var start, end ui.Point
	var released bool
	page.Draggable(nil, ui.DraggableOptions{Axis: s.Horizontal, Bounds: &ui.Rect{}, Rigid: true, OnDragEnd: func(v ui.Point) {
		dx, dy := end.X-start.X, end.Y-start.Y
		if released && dx >= 48 && float64(dx) >= 2*math.Abs(float64(dy)) && (dx >= min(120, page.LayoutBounds().W*.25) || v.X >= 600) {
			back()
		}
	}}).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			start = ev.Window
		}
		end = ev.Window
		released = ev.Kind == ui.PointerRelease
	})
}

type screenKey struct {
	pageKey
	owner  *pageOwner
	thread *thread
	bot    string
	locale string
}

func (a *app) screen() screenKey {
	a.observe()
	key := screenKey{pageKey: a.navigationKey(), locale: a.language.Get()}
	switch a.page {
	case details:
		// Nested detail pages own their own mounted editors and transitions.
		key.owner = a.panel
		key.depth = 7 + 3*a.panel.depth
	case chat:
		key.thread = a.thread
	case contact:
		key.bot = a.bot.ID
	}
	return key
}
func (a *app) navigation(c *ui.Context) {
	current := ui.NewMemo(a.screen)
	depth := current.Peek().depth
	front, back := s.TranslatePercent(100, 0), s.TranslatePercent(-18, 0)
	stack := ui.Column().Style(s.Size(s.Fill), s.ClipInset(func() s.Inset {
		in := c.SafeArea().Get()
		return s.Inset{Top: -in.Top, Left: -in.Left, Right: -in.Right}
	}))
	stack.ChildExit(s.Dynamic(func() s.Attr {
		switch next := current.Peek().depth; {
		case next > depth:
			return back
		case next < depth:
			return front
		}
		return s.X(0)
	}))
	stack.Children(func() {
		ui.DynamicOn(current.Get, func(k screenKey) {
			enter := s.X(0)
			if k.depth > depth {
				enter = front
			} else if k.depth < depth {
				enter = back
			}
			depth = k.depth
			page := ui.Column().Style(s.Size(s.Fill), s.Background(s.Palette.Background), s.ZIndex(k.depth))
			if k.page != terminal && k.page != scanning {
				page.Style(ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: pageEase}, Pose: true, Colors: true}), s.Enter(enter), s.Exit(s.X(0)))
			}
			swipeBack(page, func() {
				if current.Peek() == k && a.handlesBack() {
					a.back()
				}
			})
			page.Children(func() {
				pageWash(c)
				if k.page == scanning || k.page == terminal {
					a.drawPage(c)
					return
				}
				width := float32(viewport.PageWidth)
				if k.page == pairing {
					width = 520
				}
				ui.Column().Style(s.Size(s.Fill), s.MaxWidth(width), s.AlignSelf(s.Center)).Children(func() { a.drawPage(c) })
			})
		})
	})
}
func (a *app) drawPage(c *ui.Context) {
	switch a.page {
	case pairing, scanning:
		a.pairView(c)
	case details:
		a.panel.Draw(c)
	case chat:
		a.chatView(c)
	case terminal:
		v := a.terminal
		a.headerAction(c, i18n.T("chat_terminal"), func() { v.HeaderAction(c) })
		v.Draw(c)
	case home:
		ui.DynamicOn(func() int { a.observe(); return a.tab }, func(tab int) {
			ui.Column().Key(tab).Style(s.Size(s.Fill), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 135 * time.Millisecond}, ExitDuration: 65 * time.Millisecond, AfterExits: true, Pose: true, Colors: true}), s.Enter(s.Y(6)), s.Exit(s.Y(0))).Children(func() { a.pageContent(c) })
		})
		a.dock(c)
	default:
		a.pageContent(c)
	}
}
