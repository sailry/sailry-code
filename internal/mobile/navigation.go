package mobile

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Only navigation changes the page identity. Live messages, keyboard insets,
// loading indicators and scroll offsets must never replay a transition.
type pageKey struct {
	page  route
	depth int
}

func (a *app) navigationKey() pageKey {
	depth := 0
	switch a.page {
	case devices, themes, archived, composeChat:
		depth = 1
	case pairing:
		if a.handlesBack() && (a.host != nil || len(a.peers) > 0) {
			depth = 2
		}
		if a.code && !a.busy {
			depth++
		}
	case scanning:
		depth = 4
	case contact, project:
		depth = 2
		if a.page == contact && a.thread != nil && a.thread.profile != nil {
			depth = 5
		}
		if a.page == contact && a.groupParent.ID != "" {
			depth++
		}
	case chat:
		depth = 4
		switch a.thread.menu {
		case "", "attach", "members", "quick", "media", "queue", "message":
		case "options", "rename", "archive":
			depth++
		default:
			depth += 2
		}
	case terminal, details:
		depth = 7
		if a.panel != nil {
			depth += 3 * a.panel.depth
			if nested, ok := a.panel.subpage.(interface{ NavigationDepth() int }); ok {
				depth += nested.NavigationDepth()
			}
		}
	}
	return pageKey{a.page, depth}
}

type pageMotion struct {
	current     pageKey
	enter, exit ui.Motion
}

var reveal = ui.ElementTransition{
	Duration: 170 * time.Millisecond, Colors: true,
	Enter: &ui.Motion{Collapse: true}, Exit: &ui.Motion{Collapse: true},
}

var pageEase = ui.CubicBezier(.24, .72, .26, 1)

// Ask MyGo to arbitrate horizontal drags with nested scrollers. Keep the
// page stationary until release so navigation owns the only exit animation.
func swipeBack(page ui.Element, width float32) bool {
	page.Draggable(nil, ui.DraggableOptions{Axis: ui.Horizontal, Bounds: &ui.Rect{}, Rigid: true})
	distance := ui.Local(page, "back-swipe", func() ui.Point { return ui.Point{} })
	if dx, dy, held := page.Dragged(); held {
		distance.X += dx
		distance.Y += dy
		return false
	}
	d := *distance
	*distance = ui.Point{}
	vx, _, ended := page.DragEnded()
	if !ended || d.X < 48 || float64(d.X) < 2*math.Abs(float64(d.Y)) {
		return false
	}
	return d.X >= min(120, width*.25) || vx >= 600
}

// Slide a new page above its parent. The outgoing layer is a noninteractive
// drawing retained by MyGo, never a second running view or subscription.
func (a *app) navigation(c *ui.Context) {
	key := a.navigationKey()
	top, right, _, left := c.SafeArea()
	stack := ui.Column(c).Fill().ClipInset(-top, -right, 0, -left, 0)
	// Layout can rebuild several times during one transition. Keep its
	// direction until the next navigation, including an immediate reversal.
	motion := ui.Local(stack, "page", func() pageMotion { return pageMotion{current: key} })
	if key != motion.current {
		front := ui.Motion{XPercent: 100, Opacity: 1}
		back := ui.Motion{XPercent: -18, Opacity: 1}
		switch {
		case key.depth > motion.current.depth:
			motion.enter, motion.exit = front, back
		case key.depth < motion.current.depth:
			motion.enter, motion.exit = back, front
		default:
			motion.enter, motion.exit = ui.Motion{}, ui.Motion{}
		}
		motion.current = key
	}
	stack.ChildExit(motion.exit).Children(func() {
		page := ui.Column(c.Key(key)).Fill().Background(c.Theme().Background).ZIndex(key.depth)
		width, _ := c.Size()
		back := a.handlesBack() && swipeBack(page, width)
		if !c.Preferences().ReduceMotion {
			change := ui.ElementTransition{Duration: 240 * time.Millisecond, Ease: pageEase, Colors: true, Enter: &motion.enter}
			// Native camera surfaces and live terminal painters are released on back.
			if a.page != scanning && a.page != terminal {
				change.Exit = &ui.Motion{}
			}
			page.Transition(change)
		}
		page.Children(func() {
			pageWash(c, left, top)
			if a.page == scanning || a.page == terminal {
				a.drawPage(c)
				return
			}
			width := float32(viewport.PageWidth)
			if a.page == pairing {
				width = 520
			}
			// Keep the same subtree mounted when a window folds or resizes.
			ui.Column(c.Key("content")).Fill().MaxWidth(width).AlignSelf(ui.Center).Children(func() {
				a.drawPage(c)
			})
		})
		// Finish drawing the outgoing page before releasing its resources.
		if back && a.navigationKey() == key && a.handlesBack() {
			a.back()
			c.AnimationFrame()
		}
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
		a.headerAction(c, i18n.T("chat_terminal"), func() { a.terminal.HeaderAction(c) })
		a.terminal.Draw(c)
	case home:
		// The dock stays in place while only the selected tab changes.
		ui.Column(c.Key(a.tab)).Fill().Transition(ui.ElementTransition{
			Duration: 135 * time.Millisecond, ExitDuration: 65 * time.Millisecond, AfterExits: true, Colors: true,
			Enter: &ui.Motion{Y: 6}, Exit: &ui.Motion{},
		}).Children(func() { a.pageContent(c) })
		a.dock(c)
	default:
		a.pageContent(c)
	}
}
