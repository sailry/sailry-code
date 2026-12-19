package form

import (
	"cmp"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// SplitModelSearch leaves room for a channel and a complete result when
// the keyboard covers most of a wide window.
func SplitModelSearch(c *ui.Context) bool {
	width, height := availableSize(c)
	return width >= 480 && height < 250
}

// ModelList keeps the default action separate from the host's channels.
// A channel occupies one card, even when it spans many virtual rows.
func ModelList(c *ui.Context, models []inbox.ModelOption, initial func(*ui.Context), draw func(*ui.Context, inbox.ModelOption)) {
	root := modelPanel(c, len(models) > 0)
	root.Children(func() {
		if len(models) == 0 {
			if initial != nil {
				initial(c)
			}
			return
		}
		modelResults(c, root, func(owner searchOwner, query string) {
			filter := viewport.SearchFor(owner, query, 2*len(models))
			matches := viewport.FilterSnapshot(owner, filter, models, func(i int, m inbox.ModelOption) bool {
				return filter.Matches(i*2, wire.String(m.Model, "id"), wire.String(m.Model, "display_name")) ||
					filter.Matches(i*2+1, wire.String(m.Provider, "id"), wire.String(m.Provider, "name"))
			})
			if len(matches) == 0 {
				noMatches(c, i18n.T("model_no_matches"))
				return
			}
			defaultRow := initial
			if filter.Query() != "" {
				defaultRow = nil
			}
			modelRows(c, filter.Query(), matches, defaultRow, draw)
		})
	})
}

func modelRows(c *ui.Context, query string, models []inbox.ModelOption, initial func(*ui.Context), draw func(*ui.Context, inbox.ModelOption)) {
	count := len(models)
	if initial != nil {
		count++
	}
	cardList(c, query, count, func(c *ui.Context, index int) {
		i := index
		if initial != nil {
			if i == 0 {
				initial(c)
				return
			}
			i--
		}
		m := models[i]
		first := i == 0 || models[i-1].Provider["id"] != m.Provider["id"]
		last := i+1 == len(models) || models[i+1].Provider["id"] != m.Provider["id"]
		modelColumn(c).Children(func() {
			if first {
				title := cmp.Or(wire.String(m.Provider, "name"), wire.String(m.Provider, "id"))
				var gap float32
				if index > 0 {
					gap = 18
				}
				channelTitle(c, title, gap)
			}
			viewport.CardRow(c, first, last).Children(func() {
				if !first {
					modelDivider(c)
				}
				draw(c, m)
			})
		})
	})
}
