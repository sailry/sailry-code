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
	m := metricsOf(c)
	ui.Scroll(c.Key("details")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(m.inset).Gap(m.section).Children(func() {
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
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().Padding(m.item).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(m.mark).TextColor(p.Description()).Shrink(0)
		ui.Text(c, text).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
	})
}

func activitySection(c *ui.Context, title, empty string, icon *ui.SVG, waiting bool, count int, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c).FillWidth().Children(func() {
		ui.Row(c.Key("head")).FillWidth().Padding(m.tight, m.item).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
			if count > 0 {
				ui.Text(c, fmt.Sprint(count)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
			ui.Box(c.Key("rule")).Height(1).Grow(1).MinWidth(0).Background(p.Separator())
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
	p, m := theme.Of(c), metricsOf(c)
	status := activityStatus(c, act.Kind)
	var number string
	if act.ItemID != 0 {
		number = itemNumber(act.ItemID)
	}
	disabled := !online || act.Key == "" || open == nil
	row := ui.ButtonBase(c.Key(act.Key)).Label(i18n.T(c, "assistant_open")).Description(act.Title).Description(status).
		Description(act.Source).Description(act.Detail).Description(number).AccessSelected(act.Selected).Disabled(disabled).
		FillWidth().MinWidth(0).Padding(m.item).Gap(m.item).Radius(p.Radius).FocusRingColor(p.Ring)
	if !disabled {
		row.Cursor(ui.CursorPointer).OnClick(func() { open(act.Key) })
	}
	switch {
	case act.Selected:
		row.Background(p.Selected())
	case !disabled && row.Pressed():
		row.Background(p.Active)
	case !disabled && row.Hovered():
		row.Background(p.Hover)
	}
	row.Children(func() {
		ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).Children(func() {
			if act.Title != "" {
				ui.Text(c, act.Title).FontSize(m.title).FontWeight(500).TextColor(p.Foreground).MaxLines(2).Ellipsis("…")
			}
			if act.Source != "" || status != "" || number != "" {
				activityMetadata(c.Key("meta"), act, status, number)
			}
			if act.Detail != "" && act.Detail != act.Source && act.Detail != act.Title {
				ui.Text(c, act.Detail).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
			}
		})
		if !disabled {
			ink := p.Description()
			if row.Hovered() || row.FocusVisible() {
				ink = p.Foreground
			}
			ui.Icon(c, icons.ChevronRight).FontSize(m.caption).TextColor(ink).Shrink(0)
		}
	})
}

func activityMetadata(c *ui.Context, act activityRow, status, number string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
		if act.Source != "" {
			ui.Text(c, act.Source).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
		if status != "" {
			ink := p.Info
			if act.Waiting {
				ink = p.Warning
			} else if act.Kind == "following" {
				ink = p.MutedForeground
			}
			ui.Row(c.Key("state")).Gap(m.tight).AlignItems(ui.Center).Shrink(0).Children(func() {
				dot := c.Theme().Space(1.5)
				ui.Box(c.Key("dot")).Size(dot, dot).Radius(dot / 2).Background(ink).Shrink(0)
				ui.Text(c, status).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine()
			})
		}
		if number != "" {
			ui.Text(c, number).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
		}
	})
}
