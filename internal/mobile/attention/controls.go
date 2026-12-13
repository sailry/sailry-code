package attention

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func outline(body string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linecap='round' stroke-linejoin='round'>" + body + "</svg>"))
}

var (
	backIcon    = outline("<path d='m15 6-6 6 6 6'/>")
	refreshIcon = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
	taskIcon    = outline("<path d='m3 6 2 2 4-4m3 2h9M3 13l2 2 4-4m3 2h9M3 20h6m3 0h9'/>")
	errorIcon   = outline("<circle cx='12' cy='12' r='9'/><path d='M12 7v6m0 3v.2'/>")
	alertIcon   = outline("<path d='M12 2 4 5v7c0 5 4 8 8 10 4-2 8-5 8-10V5zM12 7v5m0 3v.1'/>")
	waitIcon    = outline("<path d='M2 12h5l3-9 4 18 3-9h5'/>")
	chatIcon    = outline("<path d='M5 18a9 9 0 1 1 3 2.2L3 21zM8 12h.1M12 12h.1M16 12h.1'/>")
	checkIcon   = outline("<circle cx='12' cy='12' r='9'/><path d='m8 12 3 3 5-6'/>")
	offIcon     = outline("<circle cx='12' cy='12' r='9'/>")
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
