package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (th *thread) outgoingPress(body ui.Element, text string) {
	th.bindMessagePress(body, body, func() *messageSelection {
		part := messagePart{text: text, style: messageTextStyle(), bounds: func() ui.Rect {
			r := body.Bounds()
			r.X, r.Y, r.W = r.X+14, r.Y+10, r.W-28
			return r
		}}
		return &messageSelection{text: text, parts: []messagePart{part}, outgoing: true}
	})
}

func messageTextStyle() s.Attr {
	return s.Of(s.FontSize(16), s.LineHeight(1.5))
}

func (th *thread) resultPress(body ui.Element, visible, text string, code bool) {
	th.bindMessagePress(body, body, func() *messageSelection {
		style := s.Of(s.FontSize(15), s.LineHeight(1.45))
		if code {
			style = s.Of(s.Font("monospace"), s.FontSize(14))
		}
		return &messageSelection{text: text, parts: []messagePart{{text: visible, style: style, bounds: body.Bounds}}}
	})
}

func (th *thread) replyPress(body, view ui.Element, text func() string, parts func() []messagePart) {
	th.bindMessagePress(body, view, func() *messageSelection {
		return &messageSelection{text: text(), parts: parts()}
	})
}

// ObserveInput records the hit without taking over pointer capture from
// Markdown links, mouse selection or the list's pan gesture. MyGo cancels
// OnLongPress when the finger scrolls, releases early or is interrupted.
func (th *thread) bindMessagePress(body, view ui.Element, snapshot func() *messageSelection) {
	c := ui.Current()
	var at ui.Point
	var down bool
	body.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			down = true
			at.X, at.Y = body.LocalToWindow(ev.X, ev.Y)
		case ui.InputPointerUp:
			down = false
		}
	})
	hold := func(native *ui.SelectedText) {
		a := th.scroll.owner
		if a == nil || a.thread != th || !a.transcriptVisible() || !body.Valid() || th.ctx != nil && th.ctx.Err() != nil {
			return
		}
		m := snapshot()
		if m.text == "" || len(m.parts) == 0 && native == nil {
			return
		}
		m.body = body
		m.layout(c)
		if native != nil {
			m.nativeWord(c, *native)
		} else {
			m.word(at)
		}
		if m.start >= m.end {
			return
		}
		down = false
		body.Focus(ui.FocusOptions{PreventScroll: true, NoRing: true})
		th.selection = m
		a.changed()
	}
	press := func() { hold(nil) }
	body.OnLongPress(press)
	if view != body {
		view.OnLongPress(press)
		// A Markdown paragraph is itself selectable, so MyGo chooses its
		// word before looking for a parent's long press. It completes this
		// selection while the finger is still down. A mouse drag ends only
		// after InputPointerUp, and retains the native selection instead.
		ui.Effect(func() {
			if !view.Selecting() && down {
				if parts := view.SelectedTexts(); len(parts) == 1 && parts[0].Start < parts[0].End {
					hold(&parts[0])
				}
			}
		})
	}
}

func (a *app) messageSelectionView(c *ui.Context) {
	th := a.thread
	ui.DynamicOn(func() *messageSelection {
		a.observe()
		if a.thread != th || !a.transcriptVisible() {
			return nil
		}
		return th.selection
	}, func(m *messageSelection) {
		if m == nil {
			return
		}
		ui.OnCleanup(func() {
			if th.selection == m {
				th.clearMessageSelection()
			}
		})
		ui.Overlay(func() { a.selectionOverlay(c, th, m) })
	})
}

// MyGo's system edit handles are input-only. Keep the original bubble in
// the list and draw only the highlight and the two draggable endpoints.
func (a *app) selectionOverlay(c *ui.Context, th *thread, m *messageSelection) {
	t := &s.Palette
	current := func() bool { return a.thread == th && th.selection == m && a.transcriptVisible() }
	dismiss := func() {
		if current() {
			th.clearMessageSelection()
			a.changed()
		}
	}
	type position struct{ start, end, clip, menu ui.Rect }
	locate := func() position {
		v := position{start: m.caret(m.start, false), end: m.caret(m.end, true)}
		if th.scroll.list != nil {
			v.clip = th.scroll.list.Bounds()
		}
		in, size := c.SafeArea().Peek(), c.Size().Peek()
		left, right := in.Left+6, size.Width-in.Right-6
		w := min(232, max(0, right-left))
		start, end := v.start, v.end
		if start.Empty() {
			start = end
		}
		if end.Empty() {
			end = start
		}
		x := max(left, min((start.X+end.X-w)/2, right-w))
		y := start.Y - 66
		if y < in.Top+4 {
			y = end.Y + end.H + 20
			if y > size.Height-in.Bottom-50 {
				y = v.clip.Y
			}
		}
		v.menu = ui.Rect{X: x, Y: max(in.Top+4, min(y, size.Height-in.Bottom-50)), W: w, H: 46}
		return v
	}
	pos := ui.NewSignal(locate())
	dragging := ui.NewSignal(false)
	layer := ui.Box().Style(s.Position(s.Absolute), s.Insets(0)).PassThrough(true).OnPressOutside(dismiss)
	layer.Draw(func(p *ui.Painter, _ ui.Rect) {
		v := pos.Peek()
		ink := t.Accent.Alpha(.25)
		if m.outgoing {
			ink = outgoingText.Alpha(.3)
		}
		for _, part := range m.parts {
			if part.r.Intersect(v.clip).Empty() || part.layout == nil {
				continue
			}
			lo, hi := max(0, m.start-part.at), min(len(part.layout.Runes), m.end-part.at)
			if lo >= hi {
				continue
			}
			for _, r := range part.layout.SelectionVisual(lo, hi, false) {
				box := ui.Rect{X: part.r.X + r.X, Y: part.r.Y + r.Y, W: r.W, H: r.H}
				if visible := box.Intersect(v.clip); !visible.Empty() {
					p.Fill(visible, ink, 2)
				}
			}
		}
		bar := t.Accent
		if m.outgoing {
			bar = outgoingText
		}
		for _, r := range []ui.Rect{v.start, v.end} {
			if visible := r.Intersect(v.clip); !visible.Empty() {
				p.Fill(visible, bar, 1)
			}
		}
	})
	update := func() { pos.Set(locate()); layer.Repaint() }
	ui.AfterFrame(func() {
		if !current() {
			return
		}
		if !m.body.Valid() || th.scroll.list == nil || m.body.Bounds().Intersect(th.scroll.list.Bounds()).Empty() {
			dismiss()
			return
		}
		changed := m.layout(c)
		v := locate()
		if v.start.Empty() && v.end.Empty() {
			// The selection's anchors were unmounted (for example, a
			// streaming code fence turned into a structured report).
			dismiss()
			return
		}
		if changed || v != pos.Peek() {
			pos.Set(v)
			layer.Repaint()
		}
	})
	layer.Children(func() {
		for _, start := range []bool{true, false} {
			knob := func() ui.Point {
				v := pos.Get()
				r, y := v.end, v.end.Y+v.end.H+5
				if start {
					r, y = v.start, v.start.Y-5
				}
				if r.Intersect(v.clip).Empty() {
					return ui.Point{X: -40, Y: -40}
				}
				// Keep the knob grabbable when the line is partly clipped.
				return ui.Point{X: max(v.clip.X+7, min(r.X+1, v.clip.X+v.clip.W-7)), Y: max(v.clip.Y+7, min(y, v.clip.Y+v.clip.H-7))}
			}
			ui.Box().KeepFocus().Style(s.Position(s.Absolute), s.Size(40), centerContent,
				s.Left(func() float32 { return knob().X - 20 }), s.Top(func() float32 { return knob().Y - 20 })).
				Hidden(func() bool { return !pos.Get().clip.Contains(knob()) }).OnPointer(func(ev ui.PointerEvent) {
				if !current() {
					return
				}
				switch ev.Kind {
				case ui.PointerPress:
					dragging.Set(true)
				case ui.PointerMove:
					point := ev.Window
					if start {
						point.Y += 12
					} else {
						point.Y -= 12
					}
					clip := pos.Peek().clip
					point.Y = max(clip.Y+5, min(point.Y, clip.Y+clip.H-5))
					m.drag(point, start)
					update()
				case ui.PointerRelease, ui.PointerCancel:
					dragging.Set(false)
				}
			}).Children(func() {
				ui.Box().Style(s.Size(14), s.Radius(7), s.Background(t.Accent), s.BorderWidth(1), s.BorderColor(t.Surface))
			})
		}
		ui.Row().Hidden(dragging).Style(s.Position(s.Absolute), s.Left(func() float32 { return pos.Get().menu.X }),
			s.Top(func() float32 { return pos.Get().menu.Y }), s.Width(func() float32 { return pos.Get().menu.W }),
			s.Height(46), s.PaddingX(3), s.Background(t.Surface), s.BorderWidth(1), s.BorderColor(t.Border), s.Radius(14),
			s.Shadow(s.BoxShadow{Y: 3, Blur: 14, Color: dockShadow})).Children(func() {
			action := func(title string, run func()) ui.Element {
				return button(ui.Box().Style(s.Height(44), s.Grow(1), s.Basis(0), s.MinWidth(0), centerContent), title, func() {
					if current() {
						run()
					}
				}).Children(func() { label(c, title, 15, t.Text) })
			}
			action(i18n.T("common_copy"), func() {
				text := m.selected()
				if text == "" {
					return
				}
				viewport.CopyTextThen(c, th.ctx, text, func(notice string, copied bool) {
					if !current() {
						return
					}
					a.alerts.toast = notice
					if copied {
						th.clearMessageSelection()
					}
					a.changed()
				})
			})
			action(i18n.T("chat_select_all"), func() {
				m.start, m.end, m.all = 0, m.length(), true
				update()
			})
			action(i18n.T("message_quote"), func() {
				if text := m.selected(); text != "" && a.canQuote() {
					a.quoteText(text)
					dismiss()
				}
			}).Disabled(func() bool { a.observe(); return !current() || !a.canQuote() })
		})
	})
}
