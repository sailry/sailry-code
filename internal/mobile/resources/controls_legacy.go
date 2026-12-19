//go:build !mygo1

package resources

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func primary(c *ui.Context, label string) ui.Element {
	fill, ink := viewport.Primary(c.Theme())
	return ui.PrimaryButton(c, label).Background(fill).TextColor(ink)
}

func glyph(c *ui.Context, icon *ui.SVG, size float32, color ui.Color) {
	ui.Icon(c, icon).Size(size, size).Shrink(0).TextColor(color)
}
func tile(c *ui.Context, icon *ui.SVG, color ui.Color) {
	ui.Box(c).Size(38, 38).Shrink(0).Radius(12).Center().Background(color.Alpha(.1)).Children(func() { glyph(c, icon, 21, color) })
}
func arrow(c *ui.Context) {
	ui.Icon(c, backIcon).Size(15, 15).Shrink(0).Rotate(180).TextColor(c.Theme().TextMuted)
}
func divider(c *ui.Context) { ui.Box(c).Height(1).Shrink(0).MarginX(16).Background(c.Theme().Border) }
func badge(c *ui.Context, label string, ink ui.Color) {
	ui.Box(c).Shrink(0).Padding(4, 9).Radius(10).Background(ink.Alpha(.10)).Children(func() { text(c, label, 14, ink) })
}

func link(c *ui.Context, title string, color ui.Color, disabled bool, fn func()) {
	ui.Box(c.Key(title)).Height(44).MinWidth(44).Center().Shrink(0).Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(fn).Children(func() {
		if disabled {
			color = c.Theme().TextMuted
		}
		text(c, title, 15, color)
	})
}

func actionRow(c *ui.Context, icon *ui.SVG, title string, disabled, danger bool, fn func()) {
	t := c.Theme()
	ink := t.Text
	if danger {
		ink = t.Danger
	}
	if disabled {
		ink = t.TextMuted
	}
	ui.Row(c.Key(title)).Height(56).FillWidth().PaddingX(16).Gap(12).AlignItems(ui.Center).Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(fn).Children(func() {
		glyph(c, icon, 20, ink)
		text(c, title, 16, ink).Basis(0).Grow(1)
		if !danger {
			arrow(c)
		}
	})
}

func sectionCard(c *ui.Context, body func()) {
	viewport.Card(c).Children(body)
}

func (v *View) copyText(c *ui.Context, value string) {
	viewport.CopyText(c, v.ctx, value, func(notice string) { v.toast = notice })
}
