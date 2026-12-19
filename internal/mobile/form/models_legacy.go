//go:build !mygo1

package form

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// ModelSearch is shared by model discovery and the chat and assistant pickers.
func ModelSearch(c *ui.Context, query *string) ui.Element {
	t := c.Theme()
	bar := ui.Row(c.Key("model-search")).FillWidth().Height(44).Shrink(0).PaddingLeft(13).Radius(14).Background(t.Surface).AlignItems(ui.Center).Gap(6)
	bar.Children(func() {
		ui.Icon(c, viewport.SearchIcon).Size(18, 18).TextColor(t.TextMuted)
		title := i18n.T("model_search_models")
		input := Input(c, query).Label(title).Placeholder(title).Height(44).FontSize(15).Grow(1).Basis(0).MinWidth(0).
			Keyboard(ui.KeyboardSearch).Border(0, t.Border).Background(ui.Transparent)
		if *query != "" && !input.Composing() {
			viewport.ClearSearch(c, false, func() { *query = "" })
		}
	})
	return bar
}

func availableSize(c *ui.Context) (float32, float32) {
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	return w - left - right, h - top - bottom
}

func modelPanel(c *ui.Context, search bool) ui.Element {
	root := ui.Column(c.Key("models")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0).Gap(10)
	if search && SplitModelSearch(c) {
		root.Row()
	}
	return root
}

type searchOwner = ui.Element

func modelResults(c *ui.Context, root ui.Element, results func(searchOwner, string)) {
	query := ui.Local(root, "query", func() string { return "" })
	bar := ModelSearch(c, query)
	if SplitModelSearch(c) {
		bar.WidthPercent(36).MaxWidth(260)
	}
	results(bar, *query)
}

func noMatches(c *ui.Context, title string) {
	ui.Text(c, title).FillWidth().MinWidth(0).Shrink(1).PaddingY(16).TextAlign(ui.Center).FontSize(15).TextColor(c.Theme().TextMuted)
}

func cardList(c *ui.Context, query string, count int, draw func(*ui.Context, int)) {
	viewport.CardList(c.Key(query), nil, count).Rows(func(row ui.ListRow) { draw(row.Context, row.Index) })
}

func modelColumn(c *ui.Context) ui.Element { return ui.Column(c).FillWidth() }

func channelTitle(c *ui.Context, title string, gap float32) {
	ui.Text(c, title).FontSize(14).TextColor(c.Theme().TextMuted).SingleLine().Ellipsis("…").Padding(gap, 5, 8, 5)
}

func modelDivider(c *ui.Context) { ui.Box(c).Height(1).MarginX(16).Background(c.Theme().Border) }
