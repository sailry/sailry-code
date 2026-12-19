//go:build mygo1

package resources

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func primary(c *ui.Context, label string) ui.Element {
	return ui.PrimaryButton(label).Style(primaryColors(c))
}

func glyph(c *ui.Context, icon *ui.SVG, size float32, color s.Color) {
	ui.Icon(icon).Style(s.Width(size), s.Height(size), s.Shrink(0), s.TextColor(color))
}
func tile(c *ui.Context, icon *ui.SVG, color s.Color) {
	ui.Box().Style(s.Size(38, 38), s.Shrink(0), s.Radius(12), centered, s.Background(color.Alpha(.1))).Children(func() { glyph(c, icon, 21, color) })
}
func arrow(c *ui.Context) {
	ui.Icon(backIcon).Style(s.Size(15, 15), s.Shrink(0), s.Pose(s.Transform{Rotate: 180}), s.TextColor(s.Palette.TextMuted))
}
func divider(c *ui.Context) {
	ui.Box().Style(s.Height(1), s.Shrink(0), s.MarginX(16), s.Background(s.Palette.Border))
}
func badge(c *ui.Context, label string, ink s.Color) {
	ui.Box().Style(s.Shrink(0), s.Padding(4, 9), s.Radius(10), s.Background(ink.Alpha(.10))).Children(func() { text(c, label, 14, ink) })
}

func (v *View) link[D s.BoolValue](c *ui.Context, title string, color s.Color, disabled D, fn func()) {
	ui.Box().Key(title).Style(s.Height(44), s.MinWidth(44), centered, s.Shrink(0)).KeepFocus().Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(v.event(fn)).Children(func() {
		text(c, title, 15, color).Style(s.When(disabled, s.TextColor(s.Palette.TextMuted)))
	})
}

func (v *View) actionRow[D s.BoolValue](c *ui.Context, icon *ui.SVG, title string, disabled D, danger bool, fn func()) {
	t := &s.Palette
	ink := t.Text
	if danger {
		ink = t.Danger
	}

	ui.Row().Key(title).Style(s.Height(56), s.Width(s.Fill), s.PaddingX(16), s.Gap(12), s.Align(s.Center)).Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(v.event(fn)).Children(func() {
		ui.Icon(icon).Style(s.Size(20), s.Shrink(0), s.TextColor(ink), s.When(disabled, s.TextColor(t.TextMuted)))
		text(c, title, 16, ink).Style(s.When(disabled, s.TextColor(t.TextMuted)), s.Basis(0), s.Grow(1))
		if !danger {
			arrow(c)
		}
	})
}

func sectionCard(c *ui.Context, body func()) {
	viewport.Card(c).Children(body)
}

func (v *View) copyText(c *ui.Context, value string) {
	owner := v.signals
	viewport.CopyText(c, v.ctx, value, func(notice string) {
		if v.signals == owner {
			c.Toast(notice)
		}
	})
}

func primaryColors(c *ui.Context) s.Attr {
	return s.Of(s.Background(func() s.Color { fill, _ := viewport.Primary(c.Theme()); return fill }), s.TextColor(func() s.Color { _, ink := viewport.Primary(c.Theme()); return ink }))
}
