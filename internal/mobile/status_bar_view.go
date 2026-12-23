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
func (a *app) statusTarget(id string, title func() string, disabled bool, body func(s.Color)) {
	th := a.thread
	target := ui.Box().Key(id).Style(s.Height(44), s.MinWidth(44), centerContent, s.Shrink(0)).Disabled(disabled)
	button(target, title, a.action(func() {
		if th.statusPanel == id {
			th.statusPanel = ""
		} else {
			th.statusPanel = id
		}
	})).Children(func() { th.capsule(id, body) })
}

func (th *thread) capsule(id string, body func(s.Color)) {
	t := &s.Palette
	bg, stroke, ink := t.Surface, t.Border, t.TextMuted
	if th.statusPanel == id {
		bg, stroke, ink = t.Accent.Alpha(.09), t.Accent.Alpha(.32), t.Accent
	}
	pill := ui.Row().Style(s.Height(34), s.Radius(17), s.BorderWidth(1), s.BorderColor(stroke), s.Background(bg), s.Align(s.Center), s.Gap(5), s.PaddingX(10))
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
	// Only switching panels or turns resets the list's scroll position.
	ui.DynamicOn(func() string { return view.Get().panel }, func(panel string) {
		if panel == "" {
			return
		}
		close := a.action(func() {
			if th.statusPanel == panel {
				th.statusPanel = ""
			}
		})
		viewport.LiveActionSheet(c, func() string { return view.Get().title }, func() float32 {
			return view.Get().fraction(c.Size().Get().Height, c.SafeArea().Get().Bottom)
		}, close, func() {
			list := viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
			if panel == "queue" {
				list.Key("messages").Style(s.PaddingX(12))
			}
			list.Children(func() {
				switch panel {
				case "queue":
					a.queueDetails(c, view.Get)
				case "agents":
					agentDetails(c, view.Get)
				default:
					taskRows(c, func() []inbox.Step {
						v := view.Get()
						if v.panel != panel || v.tasks == nil {
							return nil
						}
						return v.tasks.Steps
					}, func() bool { return true })
				}
			})
		})
	})
	// Details can change without changing the controls, e.g. when a local
	// send becomes a host queue item. Keep only capsule inputs in the key.
	type capsules struct {
		queue, agents                    bool
		taskID, panel                    string
		visible, compact, disabled, wide bool
	}
	ui.DynamicOn(func() capsules {
		v := view.Get()
		if !v.visible {
			return capsules{}
		}
		row := capsules{
			queue: len(v.queued)+len(v.pending) > 0, agents: len(v.agents) > 0,
			taskID: v.taskID, panel: v.panel,
			visible: true, compact: v.compact, disabled: v.disabled,
		}
		row.wide = !v.compact && (row.agents || v.tasks != nil) && c.Size().Get().Width >= 340
		return row
	}, func(row capsules) {
		if !row.visible {
			return
		}
		ui.Row().Key("status").Style(s.Height(44), s.Shrink(0), s.MarginX(13), s.Align(s.Center), s.Gap(6)).Children(func() {
			a.statusCapsules(c, view, row.wide)
		})
	})
	return ui.NewMemo(func() float32 {
		if view.Get().visible {
			return 44
		}
		return 0
	}).Get
}

func agentDetails(c *ui.Context, view func() *statusView) {
	type agentLine struct{ id, name, status string }
	t := &s.Palette
	ui.ForStore(func() []agentLine {
		agents := view().agents
		rows := make([]agentLine, len(agents))
		for i, agent := range agents {
			name, status := agentLabels(i, agent)
			rows[i] = agentLine{agent.ID, name, status}
		}
		return rows
	}, func(v agentLine) string { return v.id }, func(item *ui.Store[agentLine]) {
		ui.Row().Style(s.Width(s.Fill), s.Height(44), s.PaddingX(14), s.Align(s.Center), s.Gap(9)).Children(func() {
			icon(c, person, 15, t.TextMuted)
			label(c, func() string { return item.Get().name }, 15, t.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
			label(c, func() string { return item.Get().status }, 14, t.TextMuted).Style(s.Shrink(0))
		})
	})
}
