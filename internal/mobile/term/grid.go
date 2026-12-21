package term

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type termColor = s.Color

var rgb = s.RGB

func (v *View) scrollY(y float32)                        { v.scroll.ScrollTo(v.scroll.X(), y) }
func (v *View) offsets() (float32, float32)              { return v.scroll.X(), v.scroll.Y() }
func readClipboard(c *ui.Context) string                 { return c.Clipboard().Text() }
func drawCursor(p *ui.Painter, b ui.Rect, ink termColor) { p.Border(b, ink, 1, 1) }
func glyph(text, font string, ink termColor, underline, italic, strike bool) ui.Span {
	return ui.Span{Text: text, Style: s.Of(s.Font(font), s.FontSize(14), s.TextColor(ink), s.Underline(underline), s.Italic(italic), s.Strikethrough(strike))}
}

// A terminal owns no editable document. Report only the window-space caret to
// the IME, and forward commits and composition separately to the input queue.
type terminalInput struct {
	v    *View
	c    *ui.Context
	grid ui.Element
}

// Request literal shell input from the staged mobile keyboard adapter.
func (terminalInput) LiteralInput() bool { return true }

func (t terminalInput) InsertText(text string, _ bool, _, _ int) {
	t.v.input(ui.InputEvent{Kind: ui.InputText, Text: text})
}
func (t terminalInput) Compose(text string, caret int, _ bool, _, _ int) {
	t.v.input(ui.InputEvent{Kind: ui.InputCompose, Text: text, Caret: caret})
}
func (t terminalInput) EndComposition() { t.Compose("", 0, false, 0, 0) }
func (t terminalInput) TextInputState() ui.TextInputState {
	v := t.v
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.screen.vt == nil || !v.controls() {
		return ui.TextInputState{}
	}
	pos := v.screen.vt.CursorPosition()
	x, y := v.offsets()
	x, y = t.grid.LocalToWindow(float32(pos.X*cellWidth)-x, float32((pos.Y+v.screen.history())*cellHeight)-y)
	return ui.TextInputState{Caret: ui.Rect{X: x, Y: y, W: cellWidth, H: cellHeight}}
}
func (t terminalInput) Command(name string, run bool) bool {
	v := t.v
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.controls() || v.paste != "" || (name != "copy" && name != "paste") {
		return false
	}
	if run {
		if name == "copy" {
			v.copyVisible(t.c, t.grid.Bounds())
		} else {
			v.pasteClipboard(t.c)
			v.changed()
		}
	}
	return true
}

func (v *View) grid(c *ui.Context, state ui.Reader[panelState], active bool) ui.Element {
	grid := viewport.Surface(c, ui.Column().Key("terminal-grid").Style(s.Overflow(s.ScrollBoth), s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)), v.scroll, 0).Label(i18n.T("chat_terminal"))
	grid.OnLongPress(func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.paste == "" {
			v.copyVisible(c, grid.Bounds())
		}
	}).Draw(v.paint)
	// Only measured size, appearance and input ownership drive host updates.
	// A paint or a burst of terminal output must not start an RPC.
	type viewportKey struct {
		size                      ui.Size
		theme                     *ui.Theme
		pasting, connected, ready bool
		generation                uint64
	}
	bounds := grid.Size()
	ui.Watch(func() viewportKey {
		snapshot := state.Get()
		return viewportKey{bounds.Get(), c.Theme(), snapshot.paste != "", snapshot.connected, snapshot.ready, snapshot.generation}
	}, func(key, _ viewportKey) {
		cancelled := false
		var stop func()
		var schedule func(time.Duration)
		schedule = func(delay time.Duration) {
			if cancelled {
				return
			}
			if stop != nil {
				stop()
			}
			stop = c.After(delay, func() {
				v.mu.Lock()
				defer v.mu.Unlock()
				if cancelled {
					return
				}
				stop = nil
				v.resize(c, bounds.Peek(), key.theme, schedule)
			})
		}
		ui.OnCleanup(func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			cancelled = true
			if stop != nil {
				stop()
				stop = nil
			}
		})
		v.mu.Lock()
		defer v.mu.Unlock()
		v.resize(c, key.size, key.theme, schedule)
	})
	if active {
		grid.TextClient(terminalInput{v, c, grid}).FocusRing(false).OnKey(func(ev ui.KeyEvent) bool {
			return v.input(ui.InputEvent{Kind: ui.InputKeyDown, Key: ev.Key, Mods: ev.Mods, Repeat: ev.Repeat})
		})
		ui.Watch(func() bool { return state.Get().focus }, func(focus, _ bool) {
			if !focus {
				return
			}
			v.mu.Lock()
			ok := v.controls() && v.focus
			v.focus = false
			v.changed()
			v.mu.Unlock()
			if ok {
				grid.Focus()
			}
		})
	}
	grid.Children(func() {
		ui.Box().Style(s.Width(func() float32 { return float32(state.Get().cols * cellWidth) }), s.Height(func() float32 { a := state.Get(); return float32((a.rows + a.history) * cellHeight) }), s.Shrink(0))
	})
	// Keep following the bottom on output or keyboard resize, but do not
	// pull a reader away from scrollback when the next frame arrives.
	type position struct{ y, end float32 }
	first := true
	ui.Watch(func() position {
		return position{v.scroll.Y(), v.scroll.MaxY()}
	}, func(now, prev position) {
		if !first && now.end > prev.end && prev.y >= prev.end-1 && now.y < now.end-1 {
			v.scrollY(math.MaxFloat32)
		}
		first = false
	})
	ui.Effect(func() {
		v.updates.Get()
		v.offsets()
		c.Theme()
		grid.Repaint()
	})
	return grid
}
