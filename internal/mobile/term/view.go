package term

import (
	"image/color"
	"math"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	cellWidth  = 8
	cellHeight = 20
)

type palette [16]termColor

func colors(t *ui.Theme) palette {
	result := palette{t.Surface, t.Danger, t.Success, t.Warning, t.Accent, t.Accent.Mix(t.Danger, .5), t.Accent.Mix(t.Success, .5), t.Text}
	for i := 0; i < 8; i++ {
		result[8+i] = result[i].Mix(t.Text, .2)
	}
	result[8] = t.TextMuted
	return result
}
func appearance(t *ui.Theme) object {
	rgb := func(c termColor) protocol.TerminalRgb { return protocol.TerminalRgb{Red: c.R, Green: c.G, Blue: c.B} }
	scheme := "light"
	if t.Dark {
		scheme = "dark"
	}
	var palette [16]protocol.TerminalRgb
	for i, c := range colors(t) {
		palette[i] = rgb(c)
	}
	return object{"foreground": rgb(t.Text), "background": rgb(t.Surface), "palette": palette, "color_scheme": scheme}
}

func (v *View) resize(c *ui.Context, b ui.Rect, next func(), after func(time.Duration)) {
	if v.sample != nil && v.screen.vt != nil {
		if b.W < cellWidth || b.H < cellHeight {
			next()
			return
		}
		view := size{min(500, int(b.W/cellWidth)), min(200, int(b.H/cellHeight))}
		if view != v.screen.size {
			v.screen.vt.Resize(view.cols, view.rows)
			v.screen.size = view
			v.sample.repaint(v)
			v.scrollY(math.MaxFloat32)
			v.changed()
		}
		return
	}
	if v.client == nil || v.worktree == "" || v.ctx.Err() != nil {
		return
	}
	if b.W < cellWidth || b.H < cellHeight {
		if !v.started {
			next()
		}
		return
	}
	view := size{min(int(b.W/cellWidth), 500), min(int(b.H/cellHeight), 200)}
	if !v.started {
		v.viewport = view
		v.appearanceSet, v.dark = true, c.Theme().Dark
		v.started = true
		go v.start(view, appearance(c.Theme()))
		return
	}
	if !v.controls() {
		return
	}
	if !v.appearanceSet || v.dark != c.Theme().Dark {
		v.appearanceSet, v.dark = true, c.Theme().Dark
		v.enqueue("set_terminal_appearance", object{"appearance": appearance(c.Theme())})
	}
	if v.paste != "" || view == v.viewport {
		v.pending = size{}
		return
	}
	if v.pending != view {
		v.pending = view
		v.due = c.Now().Add(160 * time.Millisecond)
	}
	if delay := v.due.Sub(c.Now()); delay > 0 {
		after(delay)
		return
	}
	v.viewport = view
	v.enqueue("resize_terminal", object{"viewport": view.viewport()})
}

func (p palette) ink(c color.Color, fallback termColor) termColor {
	switch index := c.(type) {
	case ansi.BasicColor:
		if index < 16 {
			return p[index]
		}
	case ansi.IndexedColor:
		if index < 16 {
			return p[index]
		}
	}
	if c == nil {
		return fallback
	}
	r, g, b, _ := c.RGBA()
	return rgb(uint8(r>>8), uint8(g>>8), uint8(b>>8))
}

// Paint only cells within the visible rectangle. A glyph's measured width
// never moves the following cell, including after a wide CJK character.
func (v *View) paint(p *ui.Painter, r ui.Rect) {
	v.mu.Lock()
	defer v.mu.Unlock()
	e := v.screen.vt
	if e == nil {
		return
	}
	history := v.screen.history()
	x, y := v.offsets()
	start := int(y / cellHeight)
	left := max(0, int(x/cellWidth)-1)
	pos := e.CursorPosition()
	t := p.Theme()
	palette := colors(t)
	p.Clip(r, 0, func() {
		for row := start; row < min(history+v.screen.rows, start+int(r.H/cellHeight)+2); row++ {
			for col := left; col < min(v.screen.cols, left+int(r.W/cellWidth)+3); col++ {
				var cell *uv.Cell
				if row < history {
					cell = e.ScrollbackCellAt(col, row)
				} else {
					cell = e.CellAt(col, row-history)
				}
				if cell == nil {
					continue
				}
				b := ui.Rect{X: r.X + float32(col*cellWidth) - x, Y: r.Y + float32(row*cellHeight) - y, W: float32(max(1, cell.Width) * cellWidth), H: cellHeight}
				fg, bg := palette.ink(cell.Style.Fg, t.Text), palette.ink(cell.Style.Bg, t.Surface)
				attrs := cell.Style.Attrs
				if attrs&uv.AttrReverse != 0 {
					fg, bg = bg, fg
				}
				if attrs&uv.AttrFaint != 0 {
					fg = fg.Mix(bg, .4)
				}
				if bg != t.Surface {
					p.Fill(b, bg, 0)
				}
				if col == pos.X && row == pos.Y+history && !v.ended && !e.CursorHidden() {
					if v.composing != "" {
						p.RichText(b.X, b.Y+2, 0, glyph(v.composing, "", t.Accent, true, false, false))
						continue
					}
					if v.controls() {
						p.Fill(b, t.Accent, 1)
						fg = t.AccentText
					} else {
						drawCursor(p, b, t.Accent)
					}
				}
				if cell.Content != "" && cell.Content != " " && attrs&uv.AttrConceal == 0 {
					p.RichText(b.X, b.Y+2, 0, glyph(cell.Content, "monospace", fg, cell.Style.Underline != uv.UnderlineNone, attrs&uv.AttrItalic != 0, attrs&uv.AttrStrikethrough != 0))
				}
				if cell.Width > 1 {
					col += int(cell.Width) - 1
				}
			}
		}
	})
}

var keys = []struct {
	label, code string
	key         ui.Key
}{
	{"Esc", "\x1b", ui.KeyEscape}, {"Tab", "\t", ui.KeyTab}, {"Ctrl+C", "\x03", ui.KeyUnknown},
	{"←", "\x1b[D", ui.KeyLeft}, {"↓", "\x1b[B", ui.KeyDown}, {"↑", "\x1b[A", ui.KeyUp}, {"→", "\x1b[C", ui.KeyRight},
	{"Bksp", "\x7f", ui.KeyBackspace}, {"Enter", "\r", ui.KeyEnter},
	{"Home", "\x1b[H", ui.KeyHome}, {"End", "\x1b[F", ui.KeyEnd},
	{"PgUp", "\x1b[5~", ui.KeyPageUp}, {"PgDn", "\x1b[6~", ui.KeyPageDown}, {"Del", "\x1b[3~", ui.KeyDelete},
	{"Ctrl+D", "\x04", ui.KeyUnknown}, {"Ctrl+L", "\x0c", ui.KeyUnknown}, {"Ctrl+Z", "\x1a", ui.KeyUnknown},
}

func (v *View) key(code string) {
	v.scrollY(math.MaxFloat32)
	if v.sample != nil {
		v.sample.key(v, code)
		return
	}
	if v.screen.applicationCursor && len(code) == 3 && strings.HasPrefix(code, "\x1b[") {
		code = "\x1bO" + code[2:]
	}
	bytes := make([]int, len(code))
	for i := range len(code) {
		bytes[i] = int(code[i])
	}
	v.enqueue("input_terminal", object{"inputs": []object{}, "bytes": bytes})
}

func (v *View) input(ev ui.InputEvent) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.controls() {
		return false
	}
	defer v.changed()
	if v.paste != "" {
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
			v.paste = ""
		}
		return ev.Kind == ui.InputKeyDown || ev.Kind == ui.InputText || ev.Kind == ui.InputCompose || ev.Kind == ui.InputCommand
	}
	switch ev.Kind {
	case ui.InputCommand:
		if ev.Text == "copy" || ev.Text == "paste" {
			v.command = ev.Text
			return true
		}
		return false
	case ui.InputCompose:
		v.composing = ev.Text
		return true
	case ui.InputText:
		v.composing = ""
		if ev.Text == "" {
			return false
		}
		if ev.Text == "\r" || ev.Text == "\n" {
			v.key("\r")
		} else {
			v.enter(ev.Text, false)
		}
		return true
	case ui.InputKeyDown:
		if v.composing != "" {
			return false
		}
		if ev.Mods == ui.Ctrl && ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
			v.key(string(rune(ev.Key - ui.KeyA + 1)))
			return true
		}
		for _, key := range keys {
			if key.key != ui.KeyUnknown && ev.Key == key.key {
				v.key(key.code)
				return true
			}
		}
	}
	return false
}
