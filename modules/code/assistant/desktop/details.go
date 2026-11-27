package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The shell owns the panel background; the module contributes only its rows.
func renderDetails(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	sections := [...]struct {
		title, empty string
		icon         *ui.SVG
	}{
		activityWaiting:  {"assistant_waiting", "assistant_waiting_empty", icons.Inbox},
		activityRunning:  {"assistant_running", "assistant_running_empty", icons.Clock},
		activityResults:  {"assistant_results", "assistant_results_empty", icons.Check},
		activityFollowUp: {title: "assistant_follow_up"},
		activityOther:    {title: "assistant_other_activity"},
	}
	var lines [len(sections)]int
	total := 0
	if !s.ActivityOnline {
		total++
	}
	for i, section := range sections {
		if count := s.ActivityCounts[i]; count != 0 || s.ActivityOnline && section.empty != "" {
			lines[i] = 1 + max(1, count) // Heading and either its rows or an empty notice.
			total += lines[i]
		}
	}
	// Historical results can grow across many conversations. Materialize only
	// visible rows and let the pane own the list's scroll state.
	body := ui.Column(c.Key(s.Selected)).Fill().MinWidth(0).MinHeight(0)
	list := ui.Local(body, "activity-list", func() ui.ListState { return ui.ListState{} })
	body.Children(func() {
		ui.List(c.Key("details"), list, total, func(index int) {
			if !s.ActivityOnline {
				if index == 0 {
					activityNotice(c.Key("offline"), icons.Network, i18n.T(c, "assistant_activity_offline"))
					return
				}
				index--
			}
			first := 0
			for i, section := range sections {
				count := s.ActivityCounts[i]
				if index >= lines[i] {
					index -= lines[i]
					first += count
					continue
				}
				sectionContext := c.Key(section.title)
				switch {
				case index == 0:
					gap := m.section
					if activityGroup(i) == activityWaiting {
						gap = 0
					}
					ui.Column(sectionContext.Key("heading")).FillWidth().Padding(gap, 0, m.hair, 0).Children(func() {
						sectionHeading(sectionContext.Key("head"), i18n.T(c, section.title), count, activityGroup(i) == activityWaiting)
					})
				case count == 0:
					activityNotice(sectionContext.Key("empty"), section.icon, i18n.T(c, section.empty))
				default:
					activityItem(sectionContext, s.Activities[first+index-1], a.OpenActivity)
				}
				return
			}
		}).Fill().Padding(m.inset)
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

func sectionHeading(c *ui.Context, title string, count int, urgent bool) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().PaddingX(m.tight).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c, title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(1).MinWidth(0)
		if count == 0 {
			return
		}
		pill := ui.Text(c.Key("count"), fmt.Sprint(count)).FontSize(m.caption).FontWeight(500).SingleLine().Shrink(0).
			Padding(0, m.tight*1.5).Radius(m.control).Background(p.Muted).TextColor(p.MutedForeground)
		if urgent {
			pill.Background(p.Warning.Alpha(0.18)).TextColor(p.Foreground)
		}
	})
}

func activityStatus(c *ui.Context, act activityEntry) string {
	switch act.Kind {
	case "approval":
		return i18n.T(c, "assistant_activity_approval")
	case "input":
		return i18n.T(c, "assistant_activity_input")
	case "running":
		return i18n.T(c, "assistant_activity_running")
	case "queued":
		return i18n.T(c, "assistant_activity_queued")
	case "stopping":
		return i18n.T(c, "chat_stopping")
	case "background":
		return i18n.T(c, "assistant_activity_background")
	case "completed":
		return i18n.T(c, "assistant_card_turn_finished")
	case "failed":
		return i18n.T(c, "assistant_activity_failed")
	case "cancelled":
		return i18n.T(c, "assistant_activity_cancelled")
	case "interrupted":
		return i18n.T(c, "assistant_card_interrupted")
	case "follow-up":
		return statusLabel(c, act.Stage)
	}
	return ""
}

func activityInk(p *theme.Palette, kind string) ui.Color {
	switch kind {
	case "approval", "input", "stopping", "interrupted", "cancelled":
		return p.Warning
	case "completed":
		return p.Success
	case "failed":
		return p.Danger
	case "follow-up":
		return p.MutedForeground
	}
	return p.Info
}

func activityTitle(c *ui.Context, title string) string {
	if title == "" {
		return i18n.T(c, "assistant_activity_untitled")
	}
	return title
}

func activityItem(c *ui.Context, act activityEntry, open func(string)) {
	p, m := theme.Of(c), metricsOf(c)
	title, status := activityTitle(c, act.Title), activityStatus(c, act)
	project, source, context := act.Project, act.Source, ""
	if act.ContextKey != "" {
		context = i18n.T(c, act.ContextKey)
	}
	if project == "" {
		project = i18n.T(c, "assistant_no_project")
	}
	if act.Person.Key != "" {
		source = act.Person.displayName(c)
	}
	var number string
	if act.ItemID != 0 {
		number = itemNumber(act.ItemID)
	}
	// One accessible target per row; only hover, press and selection add fill.
	disabled := !act.CanOpen || open == nil
	row := ui.ButtonBase(c.Key(act.Key)).Label(i18n.T(c, "assistant_open")).Description(title).Description(project).
		Description(source).Description(context).Description(status).Description(act.Detail).Description(number).AccessSelected(act.Selected).Disabled(disabled).
		FillWidth().MinWidth(0).Padding(m.item, m.tight).Gap(m.item).AlignItems(ui.Start).Radius(p.Radius).FocusRingColor(p.Ring)
	if !disabled {
		row.Cursor(ui.CursorPointer).OnClick(func() { open(act.Key) })
	} else {
		row.Description(i18n.T(c, "assistant_unavailable"))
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
		if act.Person.Key != "" {
			ui.Box(c.Key("avatar")).Size(m.avatar, m.avatar).Shrink(0).Center().Children(func() { renderAvatarAt(c, act.Person, m.avatar) })
		}
		ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
			ui.Row(c.Key("headline")).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
				if act.Kind == "approval" || act.Kind == "input" {
					dot := m.dot
					ui.Box(c.Key("wait")).Size(dot, dot).Margin((m.title*1.4-dot)/2, 0, 0, 0).Radius(dot / 2).Background(p.Warning).Shrink(0)
				}
				ui.Text(c, title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).MaxLines(2).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if number != "" {
					ui.Text(c, number).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0).
						Padding((m.title-m.caption)*0.7, 0, 0, 0)
				}
			})
			if context != "" {
				ui.Text(c.Key("context"), context).FontSize(m.caption).TextColor(p.Description()).SingleLine().Ellipsis("…")
			}
			if act.Detail != "" && act.Detail != source && act.Detail != title {
				ui.Text(c, act.Detail).FontSize(m.caption).TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
			}
			ui.Row(c.Key("meta")).FillWidth().Margin(m.hair, 0, 0, 0).Gap(m.item).AlignItems(ui.Center).Children(func() {
				ui.Text(c.Key("project"), project).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if source != "" {
					ui.Text(c.Key("person"), source).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				}
				if status != "" {
					ink := activityInk(p, act.Kind)
					ui.Row(c.Key("state")).Gap(m.tight).Padding(0, m.tight*1.5).Radius(m.control).Background(ink.Alpha(0.12)).
						AlignItems(ui.Center).Shrink(0).Children(func() {
						dot := c.Theme().Space(1.5)
						ui.Box(c.Key("dot")).Size(dot, dot).Radius(dot / 2).Background(ink).Shrink(0)
						ui.Text(c, status).FontSize(m.caption).TextColor(p.Foreground).SingleLine()
					})
				}
			})
		})
	})
}
