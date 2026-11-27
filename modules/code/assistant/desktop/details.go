package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderDetails lists conversations needing a response before conversations being followed.
func renderDetails(c *ui.Context, s screen, a screenActions) {
	ui.Scroll(c.Key("details")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(padPanel).Gap(20).Children(func() {
			if !s.ActivityOnline {
				activityNotice(c.Key("offline"), icons.Network, i18n.T(c, "assistant_activity_offline"))
				if len(s.Activities) == 0 {
					return
				}
			}
			waiting := 0
			for _, act := range s.Activities {
				if act.Waiting {
					waiting++
				}
			}
			activitySection(c.Key("waiting"), i18n.T(c, "assistant_waiting"), i18n.T(c, "assistant_waiting_empty"), icons.Inbox, true, waiting, s, a)
			activitySection(c.Key("following"), i18n.T(c, "assistant_following"), i18n.T(c, "assistant_following_empty"), icons.Clock, false, len(s.Activities)-waiting, s, a)
		})
	})
}

func activityNotice(c *ui.Context, icon *ui.SVG, text string) {
	p := theme.Of(c)
	ui.Row(c).FillWidth().Gap(8).Padding(12).Radius(p.Radius).Border(1, p.Separator()).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(14).TextColor(p.Description()).Shrink(0)
		ui.Text(c, text).FontSize(12).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
	})
}

func activitySection(c *ui.Context, title, empty string, icon *ui.SVG, waiting bool, count int, s screen, a screenActions) {
	p := theme.Of(c)
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
			if count > 0 {
				tint, ink := p.Muted, p.MutedForeground
				if waiting {
					tint, ink = p.Warning.Alpha(0.14), p.Warning
				}
				ui.Text(c, fmt.Sprint(count)).FontSize(11).FontWeight(500).SingleLine().Padding(0, 6).Radius(999).
					Background(tint).TextColor(ink).Shrink(0)
			}
		})
		if count == 0 {
			if s.ActivityOnline {
				activityNotice(c.Key("empty"), icon, empty)
			}
			return
		}
		for _, act := range s.Activities {
			if act.Waiting == waiting {
				activityItem(c, act, s.ActivityOnline, a.OpenActivity)
			}
		}
	})
}

func activityStatus(c *ui.Context, kind string) string {
	switch kind {
	case "approval":
		return i18n.T(c, "assistant_activity_approval")
	case "input":
		return i18n.T(c, "assistant_activity_input")
	case "running":
		return i18n.T(c, "assistant_in_progress")
	case "queued":
		return i18n.T(c, "assistant_activity_queued")
	case "background":
		return i18n.T(c, "assistant_activity_background")
	case "following":
		return i18n.T(c, "assistant_linked")
	}
	return ""
}

// The entire row is one native button. Its stable action name is separate from
// the conversation-specific description read when keyboard focus moves to it.
func activityItem(c *ui.Context, act activityRow, online bool, open func(string)) {
	p := theme.Of(c)
	status := activityStatus(c, act.Kind)
	var number string
	if act.ItemID != 0 {
		number = itemNumber(act.ItemID)
	}
	disabled := !online || act.Key == "" || open == nil
	row := ui.ButtonBase(c.Key(act.Key)).Label(i18n.T(c, "assistant_open")).Description(act.Title).Description(status).
		Description(act.Source).Description(act.Detail).Description(number).AccessSelected(act.Selected).Disabled(disabled).
		FillWidth().MinWidth(0).Gap(8).Padding(8, 10).Radius(p.Radius).Background(p.Surface).Border(1, p.Border)
	if !disabled {
		row.Cursor(ui.CursorPointer).OnClick(func() { open(act.Key) })
	}
	switch {
	case disabled:
		row.Opacity(0.6)
	case row.Pressed() || act.Selected:
		row.Background(p.Active)
	case row.Hovered():
		row.Background(p.Hover)
	}
	if row.FocusVisible() {
		row.Border(1, p.Ring)
	}
	row.Children(func() {
		ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
			if status != "" || number != "" {
				ui.Row(c.Key("state")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if status != "" {
						ink := p.Info
						if act.Waiting {
							ink = p.Warning
						} else if act.Kind == "following" {
							ink = p.MutedForeground
						}
						ui.Box(c.Key("dot")).Size(6, 6).Radius(3).Background(ink).Shrink(0)
						ui.Text(c, status).FontSize(11).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
					}
					if number != "" {
						ui.Text(c, number).FontSize(11).TextColor(p.MutedForeground).SingleLine().Shrink(0)
					}
				})
			}
			if act.Title != "" {
				ui.Text(c, act.Title).FontSize(13).FontWeight(600).TextColor(p.SurfaceForeground).MaxLines(2).Ellipsis("…")
			}
			detail := act.Detail != "" && act.Detail != act.Source && act.Detail != act.Title
			if act.Source != "" || detail {
				ui.Row(c.Key("meta")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					if act.Source != "" {
						ui.Text(c, act.Source).FontSize(12).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					}
					if detail {
						if act.Source != "" {
							ui.Box(c.Key("separator")).Size(1, 10).Background(p.Separator()).Shrink(0)
						}
						ui.Text(c, act.Detail).FontSize(12).TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					}
				})
			}
		})
		if !disabled {
			ui.Icon(c, icons.ChevronRight).FontSize(14).TextColor(p.MutedForeground).Shrink(0)
		}
	})
}
