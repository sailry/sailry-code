package resources

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func outline(path string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'><path d='" + path + "'/></svg>"))
}

var (
	moreIcon    = outline("M5 12h.2m6.8 0h.2m6.8 0h.2")
	copyIcon    = viewport.CopyIcon
	arrowIcon   = outline("M4 12h16m-7-7 7 7-7 7")
	plugIcon    = outline("M3 3v4m4-4v4M2 7h6v2a3 3 0 0 1-6 0ZM5 12v4a3.5 3.5 0 0 0 7 0V8a3.5 3.5 0 0 1 7 0v4m-3 5v-2a3 3 0 0 1 6 0v2h-6Zm1 0v4m4-4v4")
	fileIcon    = outline("M14 3H6a1 1 0 0 0-1 1v16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1V8Zm0 0v5h5M9 12h6M9 16h6")
	pictureIcon = outline("M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM10 8a2 2 0 1 1-4 0 2 2 0 0 1 4 0ZM6 21l10-10 5 5")
	editIcon    = outline("M4 15 16 3a2 2 0 0 1 3 0l2 2a2 2 0 0 1 0 3L9 20l-6 1ZM14 5l5 5M13 21h8")
	shareIcon   = outline("M12 3v12M7 8l5-5 5 5M4 13v6a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-6")
	exportIcon  = outline("M5 19 19 5M8 5h11v11")
	trashIcon   = outline("M3 6h18M6 6l1 15h10l1-15m-9 0V3h6v3m-5 4v7m4-7v7")
	branchIcon  = outline("M6 3v13m3 2a3 3 0 1 1-6 0 3 3 0 0 1 6 0ZM21 6a3 3 0 1 1-6 0 3 3 0 0 1 6 0Zm-3 3c0 5-12 2-12 7")
	globeIcon   = outline("M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0ZM3 12h18M12 3c-5 4-5 14 0 18 5-4 5-14 0-18Z")
	plusIcon    = outline("M12 4v16M4 12h16")
	switchIcon  = outline("M4 8h16l-4-4m4 12H4l4 4")
	mergeIcon   = outline("M9 5a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Zm0 14a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Zm11 0a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0ZM6.5 8v8m0-8c0 5 11 2 11 8")
	checkIcon   = outline("M4 12l5 5L20 6")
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
