//go:build !mygo1

package attention

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func icon(c *ui.Context, glyph *ui.SVG, size float32, ink ui.Color) {
	ui.Icon(c, glyph).Size(size, size).Shrink(0).TextColor(ink)
}

func tile(c *ui.Context, glyph *ui.SVG, size float32, ink ui.Color) {
	ui.Box(c).Size(size, size).Radius(size * .34).Shrink(0).Center().Background(ink.Alpha(.1)).Children(func() {
		icon(c, glyph, size*.52, ink)
	})
}

func label(c *ui.Context, text string, color ui.Color) {
	if text != "" {
		ui.Text(c, text).FontSize(15).LineHeight(1.45).TextColor(color).Selectable()
	}
}

func panel(c *ui.Context, body func()) {
	viewport.Card(c).Padding(16).Gap(12).Children(body)
}

func divider(c *ui.Context, indent float32) {
	ui.Box(c).Height(1).MarginLeft(indent).Background(c.Theme().Border)
}

func badge(c *ui.Context, title string, color ui.Color) {
	ui.Box(c).Shrink(0).Padding(5, 8).Radius(10).Background(color.Alpha(.10)).Children(func() {
		ui.Text(c, title).FontSize(14).TextColor(color).SingleLine()
	})
}

func button(c *ui.Context, title string, color ui.Color, fn func()) {
	ui.Row(c).Center().MinHeight(44).Padding(6, 14).Radius(14).Background(color.Alpha(.1)).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn).Children(func() {
		ui.Text(c, title).FontSize(15).TextColor(color).TextAlign(ui.Center)
	})
}

func fieldInput(c *ui.Context, inputs *form.Fields, name string, text *string, multi bool) ui.Element {
	e := inputs.Editor(c, text, multi).FontSize(16).Label(name).Placeholder(name).FillWidth().Radius(13).Height(46).Border(0, c.Theme().Border).Background(c.Theme().SurfaceHover)
	if multi {
		e.Height(96)
	}
	return e
}

func actionButton(c *ui.Context, title string, fg, bg ui.Color, fn func()) ui.Element {
	b := ui.Row(c.Key(title)).Center().Grow(1).Basis(0).MinWidth(0).MinHeight(48).Padding(5, 8).Radius(16).Background(bg).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn)
	b.Children(func() {
		ui.Text(c, title).FontSize(16).TextAlign(ui.Center).TextColor(fg).MaxLines(2)
	})
	return b
}

func primary(c *ui.Context, title string, run func()) {
	fill, ink := viewport.Primary(c.Theme())
	actionButton(c, title, ink, fill, run)
}

func secondary(c *ui.Context, title string, run func()) {
	t := c.Theme()
	actionButton(c, title, t.Text, t.Surface, run)
}

func (v *View) formPage(c *ui.Context, body, footer func()) {
	viewport.Scroll(c).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(10, 16, 22, 16).Gap(14).Disabled(v.blocked()).Children(body)
	})
	if footer != nil {
		ui.Row(c).FillWidth().Shrink(0).Padding(6, 16, 10, 16).Gap(10).Disabled(v.blocked()).Children(footer)
	}
}

func empty(c *ui.Context, glyph *ui.SVG, title, action string, run func()) {
	t := c.Theme()
	ui.Column(c).Fill().Center().Gap(16).Padding(16).Children(func() {
		tile(c, glyph, 54, t.Accent)
		ui.Text(c, title).FontSize(17).TextColor(t.Text).TextAlign(ui.Center)
		if run != nil {
			button(c, action, t.Accent, run)
		}
	})
}

func arrow(c *ui.Context) {
	ui.Icon(c, backIcon).Size(16, 16).Shrink(0).Rotate(180).TextColor(c.Theme().TextMuted)
}
