//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Keep a full touch target around a smaller visual capsule. All controls
// share a single panel, opened only by a tap, never by a stream update.
func (th *thread) capsule(c *ui.Context, id, title string, disabled, grow bool, body func(ui.Color)) {
	t := c.Theme()
	bg, stroke, ink := t.Surface, t.Border, t.TextMuted
	open := th.statusPanel == id
	if open {
		bg, stroke, ink = t.Accent.Alpha(.09), t.Accent.Alpha(.32), t.Accent
	}
	target := ui.Box(c.Key(id)).Height(44).MinWidth(44).Center().Shrink(0).Disabled(disabled)
	if grow {
		target.Grow(1).Basis(0).Shrink(1)
	}
	button(target, title, func() {
		th.statusPanel = id
		if open {
			th.statusPanel = ""
		}
	}).Children(func() {
		pill := ui.Row(c).Height(34).Radius(17).Border(1, stroke).Background(bg).AlignItems(ui.Center).Gap(5).PaddingX(10)
		if grow {
			pill.FillWidth()
		}
		pill.Children(func() { body(ink) })
	})
}

func (a *app) statusBar(c *ui.Context, ch inbox.Chat, count int, room float32) float32 {
	th := a.thread
	v := a.statusFor(ch, count, room)
	th.statusPanel = v.panel
	if !v.visible {
		return 0
	}
	width, height := c.Size()
	if v.panel != "" {
		id := v.panel
		panel := c.Key("status-sheet").Key(id)
		_, _, bottom, _ := c.SafeArea()
		close := func() {
			if th.statusPanel == id {
				th.statusPanel = ""
			}
		}
		viewport.ActionSheet(panel, v.title, v.fraction(height, bottom), close, func() {
			switch id {
			case "queue":
				a.queueDetails(panel, v.queued, v.pending)
			case "agents":
				agentDetails(panel, th.agents)
			default:
				// Only the last reply carries Running, not the earlier task row.
				plan := *v.tasks
				plan.Running = true
				viewport.Scroll(panel).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() { taskRows(panel, plan) })
			}
		})
	}
	ui.Column(c.Key("status")).Height(44).Shrink(0).MarginX(13).Children(func() {
		ui.Row(c).Height(44).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			a.statusCapsules(c, v, width >= 340, c.Theme().Danger, th.capsule)
		})
	})
	return 44
}

func agentDetails(c *ui.Context, agents []inbox.Agent) {
	t := c.Theme()
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		for i, agent := range agents {
			ui.Row(c.Key(agent.ID)).FillWidth().Height(44).PaddingX(14).AlignItems(ui.Center).Gap(9).Children(func() {
				name, status := agentLabels(i, agent)
				icon(c, person, 15, t.TextMuted)
				label(c, name, 15, t.Text).Grow(1).Basis(0).Ellipsis("…")
				label(c, status, 14, t.TextMuted).Shrink(0)
			})
		}
	})
}

func queueSummary(c *ui.Context, count, text string, ink ui.Color) {
	label(c, count, 14, ink).Shrink(0)
	label(c, text, 14, c.Theme().Text).Grow(1).Basis(0).Ellipsis("…")
}
