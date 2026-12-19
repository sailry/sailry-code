//go:build mygo1

package form

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// ModelSearch keeps one native editor mounted while its actions change.
func ModelSearch(c *ui.Context, query *ui.Signal[string]) ui.Element {
	bar := ui.Row().Key("model-search").Style(s.Width(s.Fill), s.Height(44), s.Shrink(0), s.PaddingLeft(13), s.Radius(14), s.Background(s.Palette.Surface), s.Align(s.Center), s.Gap(6))
	bar.Children(func() {
		ui.Icon(viewport.SearchIcon).Style(s.Size(18), s.TextColor(s.Palette.TextMuted))
		title := i18n.T("model_search_models")
		input := Input(query).Placeholder(title).Keyboard(ui.KeyboardSearch)
		input.Label(title).Style(s.Height(44), s.FontSize(15), s.Grow(1), s.Basis(0), s.MinWidth(0), s.BorderWidth(0), s.Background(s.Transparent))
		ui.Show(func() bool { return query.Get() != "" && !input.Composing() }, func() {
			viewport.ClearSearch(c, false, func() { query.Set("") })
		})
	})
	return bar
}

func availableSize(c *ui.Context) (float32, float32) {
	size, in := c.Size().Get(), c.SafeArea().Get()
	return size.Width - in.Left - in.Right, size.Height - in.Top - in.Bottom
}

func modelPanel(c *ui.Context, search bool) ui.Element {
	return ui.Column().Key("models").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.MinWidth(0), s.Gap(10),
		s.When(func() bool { return search && SplitModelSearch(c) }, s.Direction(s.Horizontal)))
}

type searchOwner = *viewport.TextSearch

func modelResults(c *ui.Context, _ ui.Element, results func(searchOwner, string)) {
	query := ui.NewSignal("")
	ModelSearch(c, query).Style(s.When(func() bool { return SplitModelSearch(c) }, s.Width(s.Percent(36)), s.MaxWidth(260)))
	var cache viewport.TextSearch
	ui.DynamicOn(query.Get, func(q string) { results(&cache, q) })
}

func noMatches(_ *ui.Context, title string) {
	ui.Text(title).Style(s.Width(s.Fill), s.MinWidth(0), s.Shrink(1), s.PaddingY(16), s.TextAlign(s.Center), s.FontSize(15), s.TextColor(s.Palette.TextMuted))
}

func cardList(c *ui.Context, _ string, count int, draw func(*ui.Context, int)) {
	viewport.CardList(c, nil, count, func(i int) { draw(ui.Current(), i) })
}

func modelColumn(*ui.Context) ui.Element { return ui.Column().Style(s.Width(s.Fill)) }

func channelTitle(_ *ui.Context, title string, gap float32) {
	ui.Text(title).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.Padding(gap, 5, 8, 5))
}

func modelDivider(*ui.Context) {
	ui.Box().Style(s.Height(1), s.MarginX(16), s.Background(s.Palette.Border))
}
