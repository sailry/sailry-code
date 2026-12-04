package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
)

func (b *boardView) decorateSidebarItem(_ *ui.Context, contact bot.ContactView) bot.SidebarBadge {
	waiting, abnormal, running, _ := b.contactTasks(contact.Key)
	waitingCount := b.contactWaitingCount(contact.Node, contact.Key)
	if waitingCount == 0 {
		waitingCount = len(waiting)
	}
	return bot.SidebarBadge{
		WaitingCount: waitingCount,
		Running:      len(running) > 0,
		Failed:       len(abnormal) > 0,
	}
}

func (b *boardView) renderAboveChatChips(c *ui.Context, sctx bot.SlotContext) {
	linked := b.itemsForSession(sctx.Contact.SessionID)
	if len(linked) == 0 {
		return
	}
	pal := theme.Of(c)
	ui.Row(c.Key("tasks-linked-chips")).FillWidth().Wrap().Gap(6).Padding(4, 12, 4, 12).Children(func() {
		for _, item := range linked {
			it := item
			label := fmt.Sprintf("#T-%d %s", it.ID, strings.TrimSpace(it.Title))
			chip := ui.ButtonBase(c.Key(it.ID)).Label(label).Padding(4, 8).Radius(8).Gap(6).AlignItems(ui.Center).
				Background(pal.Foreground.Alpha(0.05)).Cursor(ui.CursorPointer)
			if chip.Hovered() {
				chip.Background(pal.Hover)
			}
			chip.Children(func() {
				renderStatusDot(c, it.Status)
				ui.Text(c.Key("id"), fmt.Sprintf("#T-%d", it.ID)).FontSize(14).FontWeight(600).TextColor(pal.Foreground).SingleLine()
				if title := strings.TrimSpace(it.Title); title != "" {
					ui.Text(c.Key("t"), title).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
				}
			})
		}
	})
}

func (b *boardView) buildInspectorSections(c *ui.Context, sctx bot.SlotContext) []bot.InspectorSection {
	waiting, abnormal, running, recentDone := b.contactTasks(sctx.Contact.Key)
	charters := b.contactCharters(sctx.Contact.Key)
	taskCount := len(waiting) + len(abnormal) + len(running)

	tasksSection := bot.InspectorSection{
		ID:    "tasks",
		Title: i18n.T(c, "tasks_tab_tasks"),
		Tab:   true,
		Badge: taskCount,
		Render: func(c *ui.Context, _ func()) {
			renderInspectorTasks(c, waiting, abnormal, running, recentDone)
		},
	}

	projectsSection := bot.InspectorSection{
		ID:    "projects",
		Title: i18n.T(c, "tasks_tab_projects"),
		Tab:   true,
		Badge: len(charters),
		Render: func(c *ui.Context, _ func()) {
			renderInspectorProjects(c, b, charters)
		},
	}

	return []bot.InspectorSection{tasksSection, projectsSection}
}

func renderInspectorTasks(c *ui.Context, waiting, abnormal, running, recentDone []service.Item) {
	pal := theme.Of(c)
	if len(waiting) == 0 && len(abnormal) == 0 && len(running) == 0 && len(recentDone) == 0 {
		ui.Text(c.Key("empty"), i18n.T(c, "tasks_empty")).FontSize(14).TextColor(pal.MutedForeground).Padding(8, 0)
		return
	}
	renderGroup := func(key, heading string, items []service.Item) {
		if len(items) == 0 {
			return
		}
		ui.Column(c.Key(key)).FillWidth().Gap(4).Padding(4, 0).Children(func() {
			ui.Text(c.Key("h"), heading).FontSize(14).FontWeight(600).TextColor(pal.HeadingInk())
			for _, it := range items {
				ui.Row(c.Key(it.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Padding(4, 6).Radius(6).Children(func() {
					renderStatusDot(c, it.Status)
					ui.Text(c.Key("id"), fmt.Sprintf("#T-%d", it.ID)).FontSize(14).FontWeight(600).TextColor(pal.Foreground).SingleLine()
					ui.Text(c.Key("t"), strings.TrimSpace(it.Title)).FontSize(14).TextColor(pal.Foreground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					ui.Text(c.Key("s"), statusLabel(c, it.Status)).FontSize(14).TextColor(pal.MutedForeground).SingleLine()
				})
			}
		})
	}
	renderGroup("waiting", i18n.T(c, "tasks_waiting"), waiting)
	renderGroup("abnormal", i18n.T(c, "tasks_abnormal"), abnormal)
	renderGroup("running", i18n.T(c, "tasks_running"), running)
	renderGroup("done", i18n.T(c, "tasks_recent_done"), recentDone)
}

func renderInspectorProjects(c *ui.Context, b *boardView, charters []service.Charter) {
	pal := theme.Of(c)
	if len(charters) == 0 {
		ui.Text(c.Key("empty"), i18n.T(c, "tasks_projects_empty")).FontSize(14).TextColor(pal.MutedForeground).Padding(8, 0)
		return
	}
	ui.Column(c.Key("charters")).FillWidth().Gap(8).Padding(4, 0).Children(func() {
		for _, ch := range charters {
			sources := b.projectEngineeringSources(ch.Project)
			ui.Column(c.Key(ch.Project.String())).FillWidth().Gap(4).Padding(8, 10).Radius(8).
				Background(pal.Foreground.Alpha(0.04)).Children(func() {
				ui.Row(c.Key("head")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c.Key("id"), ch.Project.String()).FontSize(14).FontWeight(600).TextColor(pal.Foreground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
					kit.Badge(c.Key("health"), healthLabel(c, ch.Health), healthTone(ch.Health))
				})
				if goal := strings.TrimSpace(ch.Goal); goal != "" {
					ui.Text(c.Key("goal"), goal).FontSize(14).TextColor(pal.MutedForeground).MaxLines(2).Ellipsis("…")
				}
				if len(sources) > 0 {
					ui.Text(c.Key("sources"), i18n.T(c, "tasks_sources_count", "count", len(sources))).FontSize(14).TextColor(pal.MutedForeground)
				}
			})
		}
	})
}

func (b *boardView) buildProfileStats(c *ui.Context, sctx bot.SlotContext) []bot.ProfileStat {
	waiting, _, running, _ := b.contactTasks(sctx.Contact.Key)
	waitingCount := b.contactWaitingCount(sctx.Node, sctx.Contact.Key)
	if waitingCount == 0 {
		waitingCount = len(waiting)
	}
	return []bot.ProfileStat{
		{
			Key:       "tasks-waiting",
			Label:     i18n.T(c, "tasks_waiting"),
			Value:     fmt.Sprint(waitingCount),
			Attention: waitingCount > 0,
		},
		{
			Key:   "tasks-running",
			Label: i18n.T(c, "tasks_running"),
			Value: fmt.Sprint(len(running)),
		},
	}
}

func (b *boardView) buildPromptStarters(c *ui.Context, _ bot.ContactView) []view.ConversationPrompt {
	keys := []string{"tasks_prompt_today", "tasks_prompt_triage", "tasks_prompt_review", "tasks_prompt_plan"}
	out := make([]view.ConversationPrompt, len(keys))
	for i, k := range keys {
		out[i] = view.ConversationPrompt{
			Label: i18n.T(c, k),
			Text:  i18n.T(c, k+"_text"),
		}
	}
	return out
}

func statusLabel(c *ui.Context, status service.Status) string {
	switch status {
	case service.Todo:
		return i18n.T(c, "tasks_todo")
	case service.InProgress:
		return i18n.T(c, "tasks_in_progress")
	case service.InReview:
		return i18n.T(c, "tasks_in_review")
	case service.Failed:
		return i18n.T(c, "tasks_failed")
	case service.Done:
		return i18n.T(c, "tasks_done")
	case service.Cancelled:
		return i18n.T(c, "tasks_cancelled")
	default:
		return string(status)
	}
}

func renderStatusDot(c *ui.Context, status service.Status) {
	pal := theme.Of(c)
	dot := ui.Box(c.Key("dot")).Size(8, 8).Radius(4).Shrink(0)
	switch status {
	case service.InProgress:
		dot.Background(pal.Warning)
	case service.InReview:
		dot.Background(pal.Info)
	case service.Done:
		dot.Background(pal.Success)
	case service.Failed:
		dot.Background(pal.Danger)
	default:
		dot.Border(1, pal.MutedForeground)
	}
}

func healthLabel(c *ui.Context, h service.Health) string {
	switch h {
	case service.HealthOnTrack:
		return i18n.T(c, "tasks_health_on_track")
	case service.HealthAtRisk:
		return i18n.T(c, "tasks_health_at_risk")
	case service.HealthOffTrack:
		return i18n.T(c, "tasks_health_off_track")
	default:
		return i18n.T(c, "tasks_health_unknown")
	}
}

func healthTone(h service.Health) kit.Tone {
	switch h {
	case service.HealthOnTrack:
		return kit.Positive
	case service.HealthAtRisk:
		return kit.Caution
	case service.HealthOffTrack:
		return kit.Negative
	default:
		return kit.Neutral
	}
}
