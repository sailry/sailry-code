//go:build mygo1

package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

var (
	centered = s.Of(s.Align(s.Center), s.Justify(s.Center))
	flex     = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0))
	fillBody = s.Of(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
	editor   = s.Of(s.FontSize(16), s.Width(s.Fill), s.Radius(13), s.BorderWidth(0), s.Background(s.Palette.SurfaceHover))
)

func glyph(icon *ui.SVG, size float32, tint s.Color) {
	ui.Icon(icon).Style(s.Size(size), s.Shrink(0), s.TextColor(tint))
}
func tile(icon *ui.SVG, color s.Color) {
	ui.Box().Style(s.Size(38), s.Shrink(0), centered, s.Background(color.Alpha(.11)), s.Radius(13)).Children(func() { glyph(icon, 20, color) })
}
func circle(title string, icon *ui.SVG, action func()) ui.Element {
	r := ui.Box().Style(s.Size(44), s.Shrink(0), centered, s.Radius(22), s.Background(s.Palette.Surface)).Role(ui.RoleButton).Label(title).OnClick(action)
	r.Children(func() { glyph(icon, 20, s.Palette.Text) })
	return r
}
func separator() { ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.Palette.Border)) }
func text(_ *ui.Context, value string, size float32, ink s.Color) ui.Element {
	return ui.Text(value).Style(s.FontSize(size), s.TextColor(ink), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
}
func card(c *ui.Context, body func()) {
	viewport.Card(c).Style(s.Padding(16), s.Gap(10)).Children(body)
}
func sheetBody(c *ui.Context, body func()) {
	viewport.Frame(c).Children(func() {
		viewport.Surface(c, ui.ScrollView(), nil, 0).Style(s.Size(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(6, 16, 16, 16)).Children(body)
		})
	})
}
func badge(c *ui.Context, value string, color s.Color) {
	ui.Box().Style(s.Radius(10), s.Padding(4, 9), s.Background(color.Alpha(.1))).Children(func() { text(c, value, 14, color) })
}
func info(c *ui.Context, title, detail string) {
	ui.Column().Style(flex, s.Gap(4)).Children(func() {
		text(c, title, 16, s.Palette.Text)
		if detail != "" {
			text(c, detail, 14, s.Palette.TextMuted)
		}
	})
}
func arrow() { ui.Icon(backIcon).Style(s.Size(17), s.Rotate(180), s.TextColor(s.Palette.TextMuted)) }
func button(c *ui.Context, title string, fn func()) ui.Element {
	r := ui.Row().Style(s.Height(44), s.MinWidth(44), centered).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn)
	r.Children(func() { text(c, title, 15, s.Palette.Accent) })
	return r
}
func action(c *ui.Context, title string, icon *ui.SVG, fill, ink s.Color, disabled func() bool, fn func()) {
	r := ui.Row().Style(s.Grow(1), s.MinHeight(48), s.Shrink(0), centered, s.Gap(6), s.Radius(15), s.Background(fill), s.TextColor(ink)).KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn)
	if disabled != nil {
		r.Disabled(disabled).Style(s.When(disabled, s.Opacity(.5)))
	}
	r.Children(func() {
		if icon != nil {
			glyph(icon, 18, ink)
		}
		text(c, title, 16, ink)
	})
}
func primary(c *ui.Context, title string, disabled func() bool, fn func()) {
	ui.Row().Style(s.Width(s.Fill), s.Shrink(0), s.Height(48)).Children(func() {
		ui.DynamicOn(c.Theme, func(t *ui.Theme) {
			fill, ink := viewport.Primary(t)
			action(c, title, nil, fill, ink, disabled, fn)
		})
	})
}
func soft(c *ui.Context, title string, icon *ui.SVG, tint s.Color, fn func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(48)).Children(func() { action(c, title, icon, tint.Alpha(.1), tint, nil, fn) })
}
func row(c *ui.Context, icon *ui.SVG, title, value string, action func()) {
	r := ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.MinHeight(46), s.Gap(10))
	if action != nil {
		r.Role(ui.RoleButton).Label(title).OnClick(action)
	}
	r.Children(func() {
		if icon != nil {
			glyph(icon, 20, s.Palette.Text)
		}
		viewport.LabelValue(c, title, value)
		if action != nil {
			arrow()
		}
	})
}

// Keep the editor's signal local to its mount. Only committed user edits
// update the draft, which also survives a protocol change or a hidden page.
func field(c *ui.Context, inputs *form.Fields, label string, value *string) *ui.TextInputElement {
	text(c, label, 14, s.Palette.TextMuted)
	sig := ui.NewSignal(*value)
	input := inputs.Input(sig).OnChange(func() { *value = sig.Peek() })
	input.Label(label).Style(editor, s.Height(46))
	return input
}
func capabilityLabel(c *ui.Context, title string) { text(c, title, 14, s.Palette.Text) }
func chipRow(_ *ui.Context, body func())          { ui.Row().Style(s.Wrap(true), s.Gap(5)).Children(body) }
func chip(c *ui.Context, title string, on bool, tap func()) {
	t := &s.Palette
	fg, bg := t.Text, t.SurfaceHover
	if on {
		fg, bg = t.Accent, t.Accent.Alpha(.11)
	}
	ui.Row().Style(s.Height(44), s.MinWidth(44), centered, s.PaddingX(11), s.Gap(4), s.Radius(12), s.Background(bg)).Role(ui.RoleButton).Label(title).AccessSelected(on).OnClick(tap).Children(func() {
		if on {
			glyph(checkIcon, 15, fg)
		}
		text(c, title, 14, fg)
	})
}
func toggle(c *ui.Context, title string, current bool, change func(bool)) {
	on := ui.NewSignal(current)
	ui.SwitchBase(on).Label(title).Style(s.MinHeight(44), s.Align(s.Center)).OnChange(func() { change(on.Peek()) }).Children(func() {
		text(c, title, 16, s.Palette.Text).Style(flex)
		ui.Switch(on, "").Style(s.Width(44), s.Height(26), s.Radius(13)).IgnoreInput(true).AccessHidden(true)
	})
}
func empty(c *ui.Context, icon *ui.SVG, title, label string, run func()) {
	t := &s.Palette
	ui.Column().Style(s.Size(s.Fill), centered, s.Gap(14), s.Padding(0, 12, 40, 12)).Children(func() {
		ui.Box().Style(s.Size(56), centered, s.Radius(20), s.Background(t.Accent.Alpha(.1))).Children(func() { glyph(icon, 25, t.Accent) })
		ui.Text(title).Style(s.FontSize(17), s.TextColor(t.Text), s.TextAlign(s.Center))
		ui.Row().Style(s.PaddingX(13), s.Height(44), centered, s.Radius(14), s.Background(t.Accent.Alpha(.1))).Role(ui.RoleButton).Label(label).OnClick(run).Children(func() { text(c, label, 15, t.Accent) })
	})
}
