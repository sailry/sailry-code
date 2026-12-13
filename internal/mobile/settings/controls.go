package settings

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func outline(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'>" + paths + "</svg>"))
}

var (
	backIcon       = outline("<path d='M15 6l-6 6 6 6'/>")
	closeIcon      = outline("<path d='m6 6 12 12M6 18 18 6'/>")
	refreshIcon    = outline("<path d='M20 11a8 8 0 0 0-13.5-5L4 9m0-5v5h5M4 13a8 8 0 0 0 13.5 5l2.5-3m0 5v-5h-5'/>")
	modelIcon      = outline("<rect x='5' y='5' width='14' height='14' rx='2'/><path d='M9 9h6v6H9zM8 2v3m4-3v3m4-3v3M8 19v3m4-3v3m4-3v3M2 8h3m-3 4h3m-3 4h3M19 8h3m-3 4h3m-3 4h3'/>")
	globeIcon      = outline("<circle cx='12' cy='12' r='10'/><ellipse cx='12' cy='12' rx='4' ry='10'/><path d='M2 12h20'/>")
	serverIcon     = outline("<rect x='2' y='3' width='20' height='7' rx='2'/><rect x='2' y='14' width='20' height='7' rx='2'/><path d='M6 6.5h1M6 17.5h1'/>")
	configIcon     = outline("<path d='M4 7h1m6 0h9M4 17h9m6 0h1'/><circle cx='8' cy='7' r='3'/><circle cx='16' cy='17' r='3'/>")
	plusIcon       = outline("<path d='M5 12h14M12 5v14'/>")
	checkIcon      = outline("<path d='m5 12 5 5 9-10'/>")
	unselectedIcon = outline("<circle cx='12' cy='12' r='10'/>")
	selectedIcon   = outline("<circle cx='12' cy='12' r='10'/><path d='m8 12 3 3 5-6'/>")
	chartIcon      = outline("<path d='M5 20v-6m7 6V4m7 16V9'/>")
)

func glyph(c *ui.Context, icon *ui.SVG, size float32, tint ui.Color) {
	ui.Icon(c, icon).Size(size, size).Shrink(0).TextColor(tint)
}
func tile(c *ui.Context, icon *ui.SVG, color ui.Color) {
	ui.Box(c).Size(38, 38).Shrink(0).Center().Background(color.Alpha(.11)).Radius(13).Children(func() { glyph(c, icon, 20, color) })
}
func circle(c *ui.Context, title string, icon *ui.SVG, disabled bool, action func()) {
	t := c.Theme()
	ui.Box(c.Key(title)).Size(44, 44).Shrink(0).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(action).Children(func() { glyph(c, icon, 20, t.Text) })
}
func separator(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Background(c.Theme().Border)
}
func text(c *ui.Context, s string, size float32, ink ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(ink).MinWidth(0).SingleLine()
}

func card(c *ui.Context, body func()) {
	viewport.Card(c).Padding(16).Gap(10).Children(body)
}
func sheetBody(c *ui.Context, body func()) {
	viewport.Frame(c).Children(func() {
		viewport.Surface(c, ui.Scroll(c), nil, 0).Fill().Children(func() {
			ui.Column(c).FillWidth().Padding(6, 16, 16, 16).Children(body)
		})
	})
}
func badge(c *ui.Context, value string, color ui.Color) {
	ui.Box(c).Radius(10).Padding(4, 9).Background(color.Alpha(.1)).Children(func() { text(c, value, 14, color) })
}
func info(c *ui.Context, title, detail string) {
	t := c.Theme()
	ui.Column(c).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
		text(c, title, 16, t.Text)
		if detail != "" {
			text(c, detail, 14, t.TextMuted)
		}
	})
}
func arrow(c *ui.Context) {
	ui.Icon(c, backIcon).Size(17, 17).Rotate(180).TextColor(c.Theme().TextMuted)
}
func button(c *ui.Context, title string, color ui.Color, fn func()) {
	ui.Row(c.Key(title)).Height(44).MinWidth(44).Center().KeepFocus().Role(ui.RoleButton).Label(title).OnClick(fn).Children(func() { text(c, title, 15, color) })
}

func action(c *ui.Context, title string, icon *ui.SVG, fill, ink ui.Color, disabled bool, fn func()) {
	row := ui.Row(c.Key(title)).Grow(1).MinHeight(48).Shrink(0).Center().Gap(6).Radius(15).Background(fill).KeepFocus().Role(ui.RoleButton).Label(title).Disabled(disabled).OnClick(fn)
	if disabled {
		row.Opacity(.5)
	}
	row.Children(func() {
		if icon != nil {
			glyph(c, icon, 18, ink)
		}
		text(c, title, 16, ink)
	})
}

func primary(c *ui.Context, title string, disabled bool, fn func()) {
	fill, ink := viewport.Primary(c.Theme())
	ui.Row(c).FillWidth().Shrink(0).Height(48).Children(func() { action(c, title, nil, fill, ink, disabled, fn) })
}

func soft(c *ui.Context, title string, icon *ui.SVG, tint ui.Color, fn func()) {
	ui.Row(c).FillWidth().Height(48).Children(func() { action(c, title, icon, tint.Alpha(.10), tint, false, fn) })
}

func row(c *ui.Context, icon *ui.SVG, title, value string, action func()) {
	t := c.Theme()
	r := ui.Row(c).FillWidth().AlignItems(ui.Center).MinHeight(46).Gap(10)
	if action != nil {
		r.Role(ui.RoleButton).Label(title).OnClick(action)
	}
	r.Children(func() {
		if icon != nil {
			glyph(c, icon, 20, t.Text)
		}
		viewport.LabelValue(c, title, value)
		if action != nil {
			arrow(c)
		}
	})
}

func field(c *ui.Context, inputs *form.Fields, label string, value *string, multi bool) ui.Element {
	text(c, label, 14, c.Theme().TextMuted)
	return inputs.Editor(c.Key(label), value, multi).Label(label).FontSize(16).Height(46).FillWidth().Radius(13).Border(0, c.Theme().Border).Background(c.Theme().SurfaceHover)
}

func chip(c *ui.Context, title string, on bool, tap func()) {
	t := c.Theme()
	fg, bg := t.Text, t.SurfaceHover
	if on {
		fg, bg = t.Accent, t.Accent.Alpha(.11)
	}
	ui.Row(c.Key(title)).Height(44).MinWidth(44).Center().PaddingX(11).Gap(4).Radius(12).Background(bg).Transition(ui.ElementTransition{Colors: true}).Role(ui.RoleButton).Label(title).AccessSelected(on).OnClick(tap).Children(func() {
		if on {
			glyph(c, checkIcon, 15, fg)
		}
		text(c, title, 14, fg)
	})
}

func toggle(c *ui.Context, title string, current bool, change func(bool)) {
	ui.SwitchBase(c.Key(title), &current).Label(title).MinHeight(44).AlignItems(ui.Center).OnChange(func() { change(current) }).Children(func() {
		text(c, title, 16, c.Theme().Text).Grow(1).Basis(0)
		ui.Switch(c, &current).Size(44, 26).Radius(13).IgnoreInput(true).AccessHidden(true)
	})
}

func empty(c *ui.Context, icon *ui.SVG, title, label string, run func()) {
	t := c.Theme()
	ui.Column(c).Fill().Center().Gap(14).Padding(0, 12, 40, 12).Children(func() {
		ui.Box(c).Size(56, 56).Center().Radius(20).Background(t.Accent.Alpha(.1)).Children(func() { glyph(c, icon, 25, t.Accent) })
		ui.Text(c, title).FontSize(17).TextColor(t.Text).TextAlign(ui.Center)
		ui.Row(c).PaddingX(13).Height(44).Center().Radius(14).Background(t.Accent.Alpha(.1)).Role(ui.RoleButton).Label(label).OnClick(run).Children(func() {
			text(c, label, 15, t.Accent)
		})
	})
}

func segments(c *ui.Context, labels []string, selected int, choose func(int)) {
	viewport.Segments(c, labels, selected, false, func(i int) {
		if i != selected {
			choose(i)
		}
	})
}
