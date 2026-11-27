package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderBoard draws the three status lanes side by side, at least as tall as
// the panel so an empty board keeps its columns; a narrow window wraps them.
// A filtered board without cards says so and offers all projects.
func renderBoard(c *ui.Context, s screen, a screenActions) {
	ui.Scroll(c.Key("board")).Fill().Children(func() {
		ui.Column(c).FillWidth().MinHeightPercent(100).Padding(padPanel).Gap(gapColumn).Children(func() {
			if s.Project != boardAllProjects && len(s.Items) == 0 && s.CanWrite {
				filterEmpty(c, a)
			}
			ui.Row(c.Key("cols")).FillWidth().Grow(1).Wrap().Gap(gapColumn).AlignItems(ui.Stretch).Children(func() {
				boardColumn(c, "todo", s, a, service.Todo)
				boardColumn(c, "wip", s, a, service.InProgress)
				boardColumn(c, "done", s, a, service.Done)
			})
		})
	})
}

func filterEmpty(c *ui.Context, a screenActions) {
	p := theme.Of(c)
	ui.Row(c.Key("filter-empty")).FillWidth().Wrap().Gap(12).Padding(10, 12).Radius(p.Radius).
		Border(1, p.Separator()).AlignItems(ui.Center).Children(func() {
		ui.Text(c, i18n.T(c, "assistant_filter_empty")).FontSize(13).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(160)
		kit.Secondary(c.Key("all"), i18n.T(c, "assistant_show_all")).OnClick(func() {
			if a.SelectProject != nil {
				a.SelectProject(boardAllProjects)
			}
		})
	})
}

// boardColumn is one status lane on an inset fill: a header with the status
// dot and count, the composer on To do, then cards or the lane's empty state.
func boardColumn(c *ui.Context, key string, s screen, a screenActions, status service.Status) {
	p := theme.Of(c)
	var count int
	for _, item := range s.Items {
		if item.Status == status {
			count++
		}
	}
	ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(columnMin).MinHeight(laneMinHeight).
		Radius(p.RadiusLg).Background(p.Muted).Padding(8).Gap(8).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(8).Padding(4, 4).AlignItems(ui.Center).Children(func() {
			statusDot(c, status)
			ui.Text(c, statusLabel(c, status)).FontSize(13).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, fmt.Sprint(count)).FontSize(12).TextColor(p.MutedForeground).SingleLine().Shrink(0)
		})
		if status == service.Todo {
			boardComposer(c, s, a)
		}
		if count == 0 {
			laneEmpty(c, s, status)
			return
		}
		for _, item := range s.Items {
			if item.Status == status {
				boardCard(c, item, s, a)
			}
		}
	})
}
