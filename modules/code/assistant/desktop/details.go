package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderDetails lists conversations needing a response before conversations
// being followed. The panel takes the board lanes' tint and each section is a
// surface on it, so groups read as units the way the board's cards do.
func renderDetails(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Scroll(c.Key("details")).Fill().Background(p.Muted).Children(func() {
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
		if icon != nil {
			ui.Icon(c, icon).FontSize(m.mark).TextColor(p.Description()).Shrink(0)
		}
		ui.Text(c, text).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
	})
}

func activitySection(c *ui.Context, title, empty string, icon *ui.SVG, waiting bool, count int, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	urgent := waiting && count > 0
	ui.Column(c).FillWidth().Gap(m.item).Children(func() {
		sectionHeading(c.Key("head"), title, count, urgent)
		if count == 0 {
			if s.ActivityOnline {
				sectionEmpty(c.Key("empty"), icon, empty)
			}
			return
		}
		// A group waiting on the user takes the warning tone on its edge only;
		// the accent never fills the surface.
		edge := p.Border
		if urgent {
			edge = p.Warning.Alpha(0.5)
		}
		ui.Column(c.Key("group")).FillWidth().Padding(m.tight).Radius(p.RadiusLg).Background(cardFill(p)).Border(1, edge).Children(func() {
			first := true
			for _, act := range s.Activities {
				if act.Waiting != waiting {
					continue
				}
				if !first {
					ui.Box(c.Key("rule-"+act.Key)).AlignSelf(ui.Stretch).Height(1).Margin(m.hair, m.item).Background(p.Separator())
				}
				first = false
				activityItem(c, act, s.ActivityOnline, a.OpenActivity)
			}
		})
	})
}

func sectionHeading(c *ui.Context, title string, count int, urgent bool) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().PaddingX(m.tight).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
		if count == 0 {
			return
		}
		pill := ui.Text(c.Key("count"), fmt.Sprint(count)).FontSize(m.caption).FontWeight(500).SingleLine().Shrink(0).
			Padding(0, m.tight*1.5).Radius(m.control).Background(cardFill(p)).TextColor(p.MutedForeground)
		if urgent {
			pill.Background(p.Warning.Alpha(0.18)).TextColor(p.Foreground)
		}
	})
}

// sectionEmpty keeps an empty section's place as an outline on the tint, so it
// stays lighter than any filled group.
func sectionEmpty(c *ui.Context, icon *ui.SVG, text string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().Padding(m.edge, m.edge).Gap(m.item).Radius(p.RadiusLg).Border(1, p.Separator()).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(m.mark).TextColor(p.Description()).Shrink(0)
		ui.Text(c, text).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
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

// activityInk is the semantic tone of a conversation's state: warning while
// it waits for the user, info while it works, muted when only linked.
func activityInk(p *theme.Palette, act activityRow) ui.Color {
	switch {
	case act.Waiting:
		return p.Warning
	case act.Kind == "following":
		return p.MutedForeground
	}
	return p.Info
}

// The entire row is one native button. Its stable action name is separate from
// the conversation-specific description read when keyboard focus moves to it.
// It reads as who (avatar), the title with its work item, the latest summary,
// then source and state. Hover, press, selection and focus change only the
// fill and focus ring, never weight or size.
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
		FillWidth().MinWidth(0).Padding(m.item).Gap(m.item).AlignItems(ui.Start).Radius(p.Radius).FocusRingColor(p.Ring)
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
	detail := act.Detail
	if detail == act.Source || detail == act.Title {
		detail = ""
	}
	row.Children(func() {
		activityLead(c.Key("lead"), act)
		ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
			ui.Row(c.Key("headline")).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
				if act.Waiting {
					// A small dot marks a conversation waiting on the user,
					// centered on the first title line (about 1.4 em high).
					dot := m.dot
					ui.Box(c.Key("wait")).Size(dot, dot).Margin((m.title*1.4-dot)/2, 0, 0, 0).Radius(dot / 2).Background(p.Warning).Shrink(0)
				}
				if act.Title != "" {
					ui.Text(c, act.Title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).MaxLines(2).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				}
				if number != "" {
					// Baseline-aligned with the first title line.
					ui.Text(c, number).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0).
						Padding((m.title-m.caption)*0.7, 0, 0, 0)
				}
			})
			if detail != "" {
				ui.Text(c, detail).FontSize(m.caption).TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
			}
			if act.Source != "" || status != "" {
				activityMetadata(c.Key("meta"), act, status)
			}
		})
	})
}

// activityLead draws the source's avatar through the same renderAvatarAt and
// recipient ID as the navigation, Sailry with its own mark. Without a
// resolved recipient the row has no avatar; nothing stands in for one.
func activityLead(c *ui.Context, act activityRow) {
	if act.Person.Key == "" {
		return
	}
	m := metricsOf(c)
	ui.Box(c).Size(m.avatar, m.avatar).Shrink(0).Center().Children(func() { renderAvatarAt(c, act.Person, m.avatar) })
}

func activityMetadata(c *ui.Context, act activityRow, status string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().Margin(m.hair, 0, 0, 0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		if act.Source != "" {
			ui.Text(c, act.Source).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
		if status != "" {
			ink := activityInk(p, act)
			// The state is a pill in its tone; the label stays in readable ink
			// because warning text on a light surface is too faint.
			ui.Row(c.Key("state")).Gap(m.tight).Padding(0, m.tight*1.5).Radius(m.control).Background(ink.Alpha(0.12)).
				AlignItems(ui.Center).Shrink(0).Children(func() {
				dot := c.Theme().Space(1.5)
				ui.Box(c.Key("dot")).Size(dot, dot).Radius(dot / 2).Background(ink).Shrink(0)
				ui.Text(c, status).FontSize(m.caption).TextColor(p.Foreground).SingleLine()
			})
		}
	})
}
