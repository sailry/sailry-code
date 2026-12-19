//go:build !mygo1

package viewport

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func ClearSearch(c *ui.Context, disabled bool, clear func()) {
	ui.Box(c.Key("clear-search")).Size(44, 44).Shrink(0).Center().Role(ui.RoleButton).Label(i18n.T("common_clear_search")).Disabled(disabled).KeepFocus().OnClick(clear).Children(func() {
		ui.Icon(c, closeMark).Size(18, 18).TextColor(c.Theme().TextMuted)
	})
}

type searchOwner = ui.Element

func searchCache(owner searchOwner) *TextSearch {
	return ui.Local(owner, "search", func() TextSearch { return TextSearch{} })
}

// PageTitle keeps the navigation controls stationary during recovery.
func PageTitle(c *ui.Context, title string, recovering func() bool) {
	ui.Row(c).MinWidth(0).Grow(1).Basis(0).Gap(8).Center().Children(func() {
		ui.Text(c, title).SingleLine().MinWidth(0).Shrink(1).Ellipsis("…").FontSize(18).TextColor(c.Theme().Text)
		if recovering != nil && recovering() {
			HeaderSpinner(c)
		}
	})
}

func HeaderSpinner(c *ui.Context) {
	ui.Spinner(c).Size(16, 16).Shrink(0).TextColor(c.Theme().TextMuted).Label(i18n.T("common_loading"))
}

// Segments keeps the ink inset while the full height responds to touch.
func Segments(c *ui.Context, labels []string, selected int, disabled bool, choose func(int)) {
	t := c.Theme()
	ui.Row(c).Role(ui.RoleTabList).FillWidth().Height(44).Shrink(0).PaddingX(4).Gap(3).Radius(16).Background(t.SurfaceHover).Children(func() {
		for i, label := range labels {
			ui.Box(c.Key(i)).Grow(1).Basis(0).MinWidth(0).FillHeight().Center().Role(ui.RoleTab).
				Label(label).AccessSelected(i == selected).Disabled(disabled).OnClick(func() { choose(i) }).Children(func() {
				ink := t.TextMuted
				pill := ui.Row(c).FillWidth().Height(36).Center().Radius(12).Transition(ui.ElementTransition{Colors: true})
				if i == selected {
					ink = t.Text
					pill.Background(t.Surface).Shadow(0, 2, 4, 0, t.Text.Alpha(.06))
				}
				pill.Children(func() {
					ui.Text(c, label).FontSize(14).TextColor(ink).MinWidth(0).SingleLine().Ellipsis("…")
				})
			})
		}
	})
}

// LabelValue lets the value drop below the label before either is clipped.
// The parent row owns the leading icon, disclosure arrow and hit target.
func LabelValue(c *ui.Context, title, value string) {
	t := c.Theme()
	if value == "" {
		ui.Text(c, title).FontSize(16).TextColor(t.Text).MinWidth(0).Grow(1).Basis(0).MaxLines(2)
		return
	}
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Wrap().Justify(ui.SpaceBetween).AlignItems(ui.Center).GapX(8).GapY(2).Children(func() {
		ui.Text(c, title).FontSize(16).TextColor(t.Text).MaxWidthPercent(100).SingleLine().Ellipsis("…")
		ui.Text(c, value).FontSize(14).TextColor(t.TextMuted).MaxWidthPercent(100).SingleLine().Ellipsis("…")
	})
}
