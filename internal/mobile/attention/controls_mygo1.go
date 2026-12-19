//go:build mygo1

package attention

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewColor = s.Color
type viewTheme = s.Colors

var (
	centered   = s.Of(s.Align(s.Center), s.Justify(s.Center))
	fillBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
	flexWidth  = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0))
	singleLine = s.Of(s.SingleLine(true), s.Ellipsis("…"))
)

func icon(glyph *ui.SVG, size float32, ink s.Color) {
	ui.Icon(glyph).Style(s.Size(size), s.Shrink(0), s.TextColor(ink))
}
func tile(glyph *ui.SVG, size float32, ink s.Color) {
	ui.Box().Style(s.Size(size), s.Radius(size*.34), s.Shrink(0), centered, s.Background(ink.Alpha(.1))).Children(func() { icon(glyph, size*.52, ink) })
}
func label(text string, color s.Color) {
	if text != "" {
		ui.Text(text).Style(s.FontSize(15), s.LineHeight(1.45), s.TextColor(color)).Selectable()
	}
}
func panel(c *ui.Context, body func()) {
	viewport.Card(c).Style(s.Padding(16), s.Gap(12)).Children(body)
}
func divider(indent float32) {
	ui.Box().Style(s.Height(1), s.MarginLeft(indent), s.Background(s.Palette.Border))
}
func badge[V ui.StringValue](title V, color s.Color) {
	ui.Box().Style(s.Shrink(0), s.Padding(5, 8), s.Radius(10), s.Background(color.Alpha(.1))).Children(func() { ui.Text(title).Style(s.FontSize(14), s.TextColor(color), s.SingleLine(true)) })
}
func button(title string, color s.Color, fn func()) {
	ui.Row().Style(centered, s.MinHeight(44), s.Padding(6, 14), s.Radius(14), s.Background(color.Alpha(.1))).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.TextColor(color), s.TextAlign(s.Center))
	})
}

// Only committed edits enter the draft; marked text stays with the mounted editor.
func fieldInput[V ui.StringValue](inputs *form.Fields, name V, dst *string, multi bool) *ui.Signal[string] {
	value := ui.NewSignal(*dst)
	var field ui.Element
	if multi {
		field = inputs.TextArea(value).Placeholder(name).Style(s.Height(96))
	} else {
		field = inputs.Input(value).Placeholder(name).Style(s.Height(46))
	}
	field.Label(name).OnChange(func() { *dst = value.Peek() }).Style(s.FontSize(16), s.Width(s.Fill), s.Radius(13), s.BorderWidth(0), s.Background(s.Palette.SurfaceHover))
	return value
}
func actionButton[C s.ColorValue](title string, fg, bg C, fn func()) ui.Element {
	b := ui.Row().Key(title).Style(centered, flexWidth, s.MinHeight(48), s.Padding(5, 8), s.Radius(16), s.Background(bg)).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn)
	b.Children(func() { ui.Text(title).Style(s.FontSize(16), s.TextAlign(s.Center), s.TextColor(fg), s.MaxLines(2)) })
	return b
}
func primary(c *ui.Context, title string, run func()) ui.Element {
	ink := func() s.Color { _, text := viewport.Primary(c.Theme()); return text }
	fill := func() s.Color { bg, _ := viewport.Primary(c.Theme()); return bg }
	return actionButton(title, ink, fill, run)
}
func secondary(title string, run func()) { actionButton(title, s.Palette.Text, s.Palette.Surface, run) }
func (v *View) formPage(c *ui.Context, body, footer func()) {
	busy := func() bool { return v.signals.state.Get().blocked }
	viewport.Scroll(c).Style(fillBody).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(10, 16, 22, 16), s.Gap(14)).Disabled(busy).Children(body)
	})
	if footer != nil {
		ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Padding(6, 16, 10, 16), s.Gap(10)).Disabled(busy).Children(footer)
	}
}
func empty(glyph *ui.SVG, title, action string, run func()) {
	t := &s.Palette
	ui.Column().Style(fillBody, centered, s.Gap(16), s.Padding(16)).Children(func() {
		tile(glyph, 54, t.Accent)
		ui.Text(title).Style(s.FontSize(17), s.TextColor(t.Text), s.TextAlign(s.Center))
		if run != nil {
			button(action, t.Accent, run)
		}
	})
}
func arrow() {
	ui.Icon(backIcon).Style(s.Size(16), s.Shrink(0), s.Rotate(180), s.TextColor(s.Palette.TextMuted))
}
