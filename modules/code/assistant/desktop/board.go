package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func renderBoard(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	board := ui.Column(c.Key("board")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0).Padding(m.inset).Gap(m.laneGap)
	width := board.Bounds().W
	if width == 0 {
		c.AnimationFrame()
	}
	wide := width == 0 || width >= 2*m.inset+3*m.laneMinWidth+2*m.laneGap
	// Only conversations explicitly associated with one card can contribute a
	// live strip. A linked conversation alone is not a running or waiting bot.
	var activityByItem map[uint64]activityRow
	if s.ActivityOnline {
		for _, activity := range s.Activities {
			if activity.ItemID != 0 && activity.Kind != "following" {
				if activityByItem == nil {
					activityByItem = make(map[uint64]activityRow)
				}
				activityByItem[activity.ItemID] = activity
			}
		}
	}
	lanes := func() {
		for _, status := range [...]service.Status{service.Todo, service.InProgress, service.Done} {
			boardColumn(c.Key(string(status)), s, a, status, wide, activityByItem)
		}
	}
	board.Children(func() {
		if s.Project != boardAllProjects && len(s.Items) == 0 && s.CanWrite {
			filterEmpty(c, a)
		}
		if wide {
			// Stretch lanes in the space allocated by the shell. Only their card
			// lists scroll, so headers stay visible and an empty lane fills its track.
			ui.Row(c.Key("lanes")).FillWidth().Grow(1).Basis(0).MinHeight(0).Gap(m.laneGap).AlignItems(ui.Stretch).Children(lanes)
			return
		}
		ui.Scroll(c.Key("stack")).Focusable().Label(i18n.T(c, "assistant_board")).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c.Key("lanes")).FillWidth().Gap(m.laneGap).Children(lanes)
		})
	})
}

func filterEmpty(c *ui.Context, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("filter-empty")).FillWidth().Shrink(0).Wrap().Gap(m.item).Padding(m.cardInset, m.laneGap).Radius(p.Radius).
		Border(1, p.Separator()).AlignItems(ui.Center).Children(func() {
		ui.Text(c, i18n.T(c, "assistant_filter_empty")).FontSize(m.title).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(0)
		kit.Secondary(c.Key("all"), i18n.T(c, "assistant_show_all")).OnClick(func() {
			if a.SelectProject != nil {
				a.SelectProject(boardAllProjects)
			}
		})
	})
}

func boardColumn(c *ui.Context, s screen, a screenActions, status service.Status, wide bool, activityByItem map[uint64]activityRow) {
	p, m := theme.Of(c), metricsOf(c)
	var count int
	for _, item := range s.Items {
		if item.Status == status {
			count++
		}
	}
	label := statusLabel(c, status)
	lane := ui.Column(c).Role(ui.RoleGroup).Label(label).MinWidth(0).Radius(p.RadiusLg).Background(p.Muted).Padding(m.laneInset).Gap(m.item)
	if wide {
		lane.Grow(1).Basis(0).MinHeight(0)
	} else {
		lane.FillWidth().Shrink(0)
	}
	cards := func() {
		ui.Column(c.Key("cards")).FillWidth().Gap(m.item).Children(func() {
			if count == 0 {
				laneEmpty(c, s, status)
				return
			}
			for _, item := range s.Items {
				if item.Status == status {
					boardCard(c, item, s, a, activityByItem[item.ID])
				}
			}
		})
	}
	lane.Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(m.control).Shrink(0).PaddingX(m.tight).Gap(m.item).AlignItems(ui.Center).Children(func() {
			statusMark(c, status)
			ui.Text(c, label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
			ui.Text(c, fmt.Sprint(count)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
		})
		if wide {
			ui.Scroll(c.Key("list")).Focusable().Label(label).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(cards)
		} else {
			cards()
		}
	})
}
