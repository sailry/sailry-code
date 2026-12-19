//go:build mygo1

package viewport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// Keep the cache in the mounted search component, outside the query binding.
type searchOwner = *TextSearch

func searchCache(owner searchOwner) *TextSearch { return owner }

var (
	centered   = s.Of(s.Align(s.Center), s.Justify(s.Center))
	singleLine = s.Of(s.SingleLine(true), s.Ellipsis("…"))
	flexColumn = s.Of(s.MinWidth(0), s.Grow(1), s.Basis(0))
)

func ClearSearch(_ *ui.Context, disabled bool, clear func()) {
	ui.Box().Key("clear-search").Style(s.Size(44), s.Shrink(0), centered).Role(ui.RoleButton).
		Label(i18n.T("common_clear_search")).Disabled(disabled).KeepFocus().OnClick(clear).Children(func() {
		ui.Icon(closeMark).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
	})
}

func PageTitle(c *ui.Context, title string, recovering func() bool) {
	ui.Row().Style(flexColumn, s.Gap(8), centered).Children(func() {
		ui.Text(title).Style(singleLine, s.MinWidth(0), s.Shrink(1), s.FontSize(18), s.TextColor(s.Palette.Text))
		if recovering != nil {
			ui.Show(recovering, func() { HeaderSpinner(c) })
		}
	})
}

func HeaderSpinner(*ui.Context) {
	ui.Spinner().Style(s.Size(16), s.Shrink(0), s.TextColor(s.Palette.TextMuted)).Label(i18n.T("common_loading"))
}

// Segments accepts either a fixed index or a signal's Get method so selection
// and busy state can change without replacing the hit targets.
func Segments[I int | func() int, D ui.BoolValue](_ *ui.Context, labels []string, selected I, disabled D, choose func(int)) {
	index, bound := any(selected).(func() int)
	if !bound {
		value := any(selected).(int)
		index = func() int { return value }
	}
	ui.Row().Role(ui.RoleTabList).Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.PaddingX(4), s.Gap(3), s.Radius(16), s.Background(s.Palette.SurfaceHover)).Children(func() {
		for i, label := range labels {
			active := func() bool { return index() == i }
			ui.Box().Key(i).Style(flexColumn, s.Height(s.Fill), centered).Role(ui.RoleTab).Label(label).
				AccessSelected(active).Disabled(disabled).OnClick(func() { choose(i) }).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(36), centered, s.Radius(12), ui.Animate(&ui.Transition{Colors: true}),
					s.TextColor(s.Palette.TextMuted), s.When(active, s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text),
						s.Shadow(s.BoxShadow{Y: 2, Blur: 4, Color: s.Palette.Text.Alpha(.06)}))).Children(func() {
					ui.Text(label).Style(s.FontSize(14), s.MinWidth(0), singleLine)
				})
			})
		}
	})
}

func LabelValue(_ *ui.Context, title, value string) {
	if value == "" {
		ui.Text(title).Style(s.FontSize(16), s.TextColor(s.Palette.Text), flexColumn, s.MaxLines(2))
		return
	}
	ui.Row().Style(flexColumn, s.Wrap(true), s.Justify(s.SpaceBetween), s.Align(s.Center), s.GapX(8), s.GapY(2)).Children(func() {
		ui.Text(title).Style(s.FontSize(16), s.TextColor(s.Palette.Text), s.MaxWidth(s.Fill), singleLine)
		ui.Text(value).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.MaxWidth(s.Fill), singleLine)
	})
}
