package form

import (
	"cmp"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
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

// SplitModelSearch leaves room for a channel and a complete result when
// the keyboard covers most of a wide window.
func SplitModelSearch(c *ui.Context) bool {
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	return w-left-right >= 480 && h-top-bottom < 250
}

// ModelList keeps the default action separate from the host's channels.
// A channel occupies one card, even when it spans many virtual rows.
func ModelList(c *ui.Context, models []inbox.ModelOption, initial func(*ui.Context), draw func(*ui.Context, inbox.ModelOption)) {
	root := ui.Column(c.Key("models")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0).Gap(10)
	split := len(models) > 0 && SplitModelSearch(c)
	if split {
		root.Row()
	}
	query := ui.Local(root, "query", func() string { return "" })
	root.Children(func() {
		if len(models) == 0 {
			if initial != nil {
				initial(c)
			}
			return
		}
		bar := ModelSearch(c, query)
		if split {
			bar.WidthPercent(36).MaxWidth(260)
		}
		filter := viewport.SearchFor(bar, *query, 2*len(models))
		matches := viewport.FilterSnapshot(bar, filter, models, func(i int, m inbox.ModelOption) bool {
			return filter.Matches(i*2, wire.String(m.Model, "id"), wire.String(m.Model, "display_name")) ||
				filter.Matches(i*2+1, wire.String(m.Provider, "id"), wire.String(m.Provider, "name"))
		})
		if filter.Query() != "" {
			initial = nil
		}
		if len(matches) == 0 {
			ui.Text(c, i18n.T("model_no_matches")).FillWidth().MinWidth(0).Shrink(1).PaddingY(16).TextAlign(ui.Center).FontSize(15).TextColor(c.Theme().TextMuted)
			return
		}
		modelRows(c.Key(filter.Query()), matches, initial, draw)
	})
}

func modelRows(c *ui.Context, models []inbox.ModelOption, initial func(*ui.Context), draw func(*ui.Context, inbox.ModelOption)) {
	count := len(models)
	if initial != nil {
		count++
	}
	viewport.CardList(c, nil, count).Rows(func(row ui.ListRow) {
		c, i := row.Context, row.Index
		if initial != nil {
			if i == 0 {
				initial(c)
				return
			}
			i--
		}
		m, t := models[i], c.Theme()
		first := i == 0 || models[i-1].Provider["id"] != m.Provider["id"]
		last := i+1 == len(models) || models[i+1].Provider["id"] != m.Provider["id"]
		ui.Column(c).FillWidth().Children(func() {
			if first {
				title := cmp.Or(wire.String(m.Provider, "name"), wire.String(m.Provider, "id"))
				var gap float32
				if row.Index > 0 {
					gap = 18
				}
				ui.Text(c, title).FontSize(14).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Padding(gap, 5, 8, 5)
			}
			viewport.CardRow(c, first, last).Children(func() {
				if !first {
					ui.Box(c).Height(1).MarginX(16).Background(t.Border)
				}
				draw(c, m)
			})
		})
	})
}
