package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderDetails draws the right column: conversations waiting for you, then
// the ones being followed. Each row opens its conversation.
func renderDetails(c *ui.Context, s screen, a screenActions) {
	var waiting, following []activityRow
	for _, act := range s.Activities {
		if act.Waiting {
			waiting = append(waiting, act)
		} else {
			following = append(following, act)
		}
	}
	ui.Scroll(c.Key("details")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(padPanel).Gap(20).Children(func() {
			activitySection(c, "waiting", i18n.T(c, "assistant_waiting"), i18n.T(c, "assistant_waiting_empty"), icons.Inbox, waiting, true, a)
			activitySection(c, "following", i18n.T(c, "assistant_following"), i18n.T(c, "assistant_following_empty"), icons.Clock, following, false, a)
		})
	})
}

func activitySection(c *ui.Context, key, title, empty string, icon *ui.SVG, rows []activityRow, waiting bool, a screenActions) {
	p := theme.Of(c)
	ui.Column(c.Key(key)).FillWidth().Gap(6).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(6).Padding(0, 4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
			if len(rows) != 0 {
				tint, ink := p.Muted, p.MutedForeground
				if waiting {
					tint, ink = p.Warning.Alpha(0.14), p.Warning
				}
				ui.Text(c, fmt.Sprint(len(rows))).FontSize(11).FontWeight(500).SingleLine().Padding(0, 6).Radius(999).
					Background(tint).TextColor(ink).Shrink(0)
			}
		})
		if len(rows) == 0 {
			ui.Row(c.Key("empty")).FillWidth().Gap(8).Padding(12, 12).Radius(p.Radius).Border(1, p.Separator()).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon).FontSize(14).TextColor(p.Description()).Shrink(0)
				ui.Text(c, empty).FontSize(12).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
			})
			return
		}
		for _, act := range rows {
			activityItem(c, act, waiting, a)
		}
	})
}

// activityItem is one conversation on a surface card: a status dot, its title
// and latest activity, and the action that opens it.
func activityItem(c *ui.Context, act activityRow, waiting bool, a screenActions) {
	p := theme.Of(c)
	ui.Row(c.Key(act.Key)).FillWidth().Gap(10).Padding(8, 8, 8, 12).Radius(p.Radius).
		Background(p.Surface).Border(1, p.Border).AlignItems(ui.Center).Children(func() {
		dot := ui.Box(c.Key("dot")).Size(dotSize, dotSize).Radius(dotSize / 2).Shrink(0)
		if waiting {
			dot.Background(p.Warning)
		} else {
			dot.Background(p.Info)
		}
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, act.Title).FontSize(13).FontWeight(500).TextColor(p.SurfaceForeground).SingleLine().Ellipsis("…")
			if act.Detail != "" {
				ui.Text(c, act.Detail).FontSize(12).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
			}
		})
		kit.Action(c.Key("go"), icons.Maximize, i18n.T(c, "assistant_open"), false).OnClick(func() {
			if a.OpenActivity != nil {
				a.OpenActivity(act.Key)
			}
		})
	})
}
