//go:build mygo1

package mobile

import (
	"reflect"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Keep a full touch target around the smaller visual capsule. Only a tap
// opens a panel: refreshing the host snapshot never chooses a new one.
func (a *app) statusTarget(c *ui.Context, id, title string, disabled, grow bool, body func(s.Color)) {
	th := a.thread
	target := ui.Box().Key(id).Style(s.Height(44), s.MinWidth(44), centerContent, s.Shrink(0)).Disabled(disabled)
	if grow {
		target.Style(s.Grow(1), s.Basis(0), s.Shrink(1))
	}
	button(target, title, a.action(func() {
		if th.statusPanel == id {
			th.statusPanel = ""
		} else {
			th.statusPanel = id
		}
	})).Children(func() { th.capsule(c, id, title, disabled, grow, body) })
}

func (th *thread) capsule(c *ui.Context, id, title string, disabled, grow bool, body func(s.Color)) {
	t := &s.Palette
	bg, stroke, ink := t.Surface, t.Border, t.TextMuted
	if th.statusPanel == id {
		bg, stroke, ink = t.Accent.Alpha(.09), t.Accent.Alpha(.32), t.Accent
	}
	pill := ui.Row().Style(s.Height(34), s.Radius(17), s.BorderWidth(1), s.BorderColor(stroke), s.Background(bg), s.Align(s.Center), s.Gap(5), s.PaddingX(10))
	if grow {
		pill.Style(s.Width(s.Fill))
	}
	pill.Children(func() { body(ink) })
}

func (a *app) statusBar(c *ui.Context, ch inbox.Chat, count int, room func() float32) func() float32 {
	th := a.thread
	// Project only queue, agent and task state, not the streaming reply text.
	// Copy mutable rows so updates in place compare against the prior frame.
	view := ui.NewMemoFunc(func() *statusView {
		a.observe()
		if a.thread != th {
			return &statusView{}
		}
		ch = a.currentChat()
		count = th.transcriptCount(ch)
		v := a.statusFor(ch, count, room())
		v.queued = slices.Clone(v.queued)
		v.agents = slices.Clone(v.agents)
		if m := v.tasks; m != nil {
			v.tasks = &inbox.Message{Turn: m.Turn, Completed: m.Completed, Steps: slices.Clone(m.Steps), Running: true}
		}
		return &v
	}, func(x, y *statusView) bool { return reflect.DeepEqual(x, y) })
	ui.Watch(func() bool {
		a.observe()
		return a.thread == th && th.statusPanel != view.Get().panel
	}, func(invalid, _ bool) {
		// Resizing back after the keyboard closes must not reopen a panel.
		if invalid {
			th.statusPanel = ""
			a.changed()
		}
	})
	type sheet struct {
		id, title string
		fraction  float32
	}
	ui.DynamicOn(func() sheet {
		v := view.Get()
		if v.panel == "" {
			return sheet{}
		}
		return sheet{v.panel, v.title, v.fraction(c.Size().Get().Height, c.SafeArea().Get().Bottom)}
	}, func(panel sheet) {
		if panel.id == "" {
			return
		}
		close := a.action(func() {
			if th.statusPanel == panel.id {
				th.statusPanel = ""
			}
		})
		viewport.ActionSheet(c, panel.title, panel.fraction, close, func() {
			ui.DynamicOn(view.Get, func(v *statusView) {
				if panel.id != v.panel {
					return
				}
				switch panel.id {
				case "queue":
					a.queueDetails(c, v.queued, v.pending)
				case "agents":
					agentDetails(c, v.agents)
				default:
					viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() { taskRows(c, *v.tasks) })
				}
			})
		})
	})
	type capsules struct {
		view *statusView
		wide bool
	}
	ui.DynamicOn(func() capsules {
		v := view.Get()
		if !v.visible {
			return capsules{}
		}
		return capsules{v, c.Size().Get().Width >= 340}
	}, func(row capsules) {
		if row.view == nil {
			return
		}
		ui.Row().Key("status").Style(s.Height(44), s.Shrink(0), s.MarginX(13), s.Align(s.Center), s.Gap(6)).Children(func() {
			a.statusCapsules(c, *row.view, row.wide, s.Palette.Danger, a.statusTarget)
		})
	})
	return ui.NewMemo(func() float32 {
		if view.Get().visible {
			return 44
		}
		return 0
	}).Get
}

func agentDetails(c *ui.Context, agents []inbox.Agent) {
	t := &s.Palette
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		for i, agent := range agents {
			ui.Row().Key(agent.ID).Style(s.Width(s.Fill), s.Height(44), s.PaddingX(14), s.Align(s.Center), s.Gap(9)).Children(func() {
				name, status := agentLabels(i, agent)
				icon(c, person, 15, t.TextMuted)
				label(c, name, 15, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
				label(c, status, 14, t.TextMuted).Style(s.Shrink(0))
			})
		}
	})
}

func queueSummary(c *ui.Context, count, text string, ink s.Color) {
	label(c, count, 14, ink).Style(s.Shrink(0))
	label(c, text, 14, s.Palette.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
}
