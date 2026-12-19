package mobile

import (
	"cmp"
	"fmt"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Only the current turn owns the live task capsule. Historical lists stay
// inline. The offline page deliberately carries no authority to run actions.
func (th *thread) liveTasks(ch inbox.Chat, count int) *inbox.Message {
	if count == 0 || ch.ReadOnly {
		return nil
	}
	last := &th.items[count-1]
	if last.Turn == "" || last.Turn == th.stopped {
		return nil
	}
	// Cached rows have no running flag. The directory can stand in for
	// the live page only when it identifies this exact turn.
	if !last.Running && (th.ready || !ch.Running || ch.ReceiptTurn() != last.Turn) {
		return nil
	}
	for i := count - 1; i >= 0 && th.items[i].Turn == last.Turn; i-- {
		m := &th.items[i]
		if !m.User && len(m.Steps) > 0 {
			if m.Completed < len(m.Steps) {
				return m
			}
			break
		}
	}
	return nil
}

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
	th, t := a.thread, c.Theme()
	queued, pending := th.items[count:], a.pendingMessages(ch)
	// A missing receipt still needs the local Check action. Show it once,
	// in place of the matching host preview, until the lookup succeeds.
	queued = queueWithoutDuplicates(queued, pending)
	n, agents := len(queued)+len(pending), len(th.agents)
	tasks := th.liveTasks(ch, count)
	taskID := ""
	if tasks != nil {
		taskID = "steps:" + tasks.Turn
	}
	var details float32
	var title string
	switch {
	case th.statusPanel == "queue" && n > 0:
		title = i18n.T("chat_queued_message")
		details = float32(n)*64 + 2
		for _, m := range queued {
			details += float32(len(m.Files)) * 88
		}
	case th.statusPanel == "agents" && agents > 0:
		title = i18n.T("activity_subagents")
		details = float32(agents)*44 + 2
	case tasks != nil && th.statusPanel == taskID:
		title = fmt.Sprintf("%s %d/%d", i18n.T("activity_tasks"), tasks.Completed, len(tasks.Steps))
		details = 18 + float32(len(tasks.Steps))*36
	default:
		th.statusPanel = ""
	}
	disabled := room < 154
	if disabled {
		// Resizing back after the keyboard closes must not reopen a panel.
		th.statusPanel = ""
		details = 0
	}
	if room < 100 || agents+n == 0 && tasks == nil {
		return 0
	}
	width, height := c.Size()
	compact := n > 0 && (agents > 0 || tasks != nil)
	if details > 0 {
		id := th.statusPanel
		panel := c.Key("status-sheet").Key(id)
		_, _, bottom, _ := c.SafeArea()
		fraction := (bottom + min(.68*(height-bottom), details+80)) / max(height, 1)
		close := func() {
			if th.statusPanel == id {
				th.statusPanel = ""
			}
		}
		viewport.ActionSheet(panel, title, fraction, close, func() {
			switch id {
			case "queue":
				a.queueDetails(panel, queued, pending)
			case "agents":
				agentDetails(panel, th.agents)
			default:
				// Only the last reply carries Running, not the earlier task row.
				plan := *tasks
				plan.Running = true
				viewport.Scroll(panel).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() { taskRows(panel, plan) })
			}
		})
	}
	ui.Column(c.Key("status")).Height(44).Shrink(0).MarginX(13).Children(func() {
		ui.Row(c).Height(44).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if agents > 0 {
				name := i18n.T("activity_subagents")
				num := strconv.Itoa(agents)
				th.capsule(c, "agents", name+" "+num, disabled, false, func(ink ui.Color) {
					icon(c, portsIcon, 15, ink)
					if !compact && width >= 340 {
						label(c, name, 14, ink)
					}
					label(c, num, 14, ink)
				})
			}
			if tasks != nil {
				progress := fmt.Sprintf("%d/%d", tasks.Completed, len(tasks.Steps))
				name := i18n.T("activity_tasks")
				th.capsule(c, taskID, name+" "+progress, disabled, false, func(ink ui.Color) {
					icon(c, listIcon, 15, ink)
					if !compact && width >= 340 {
						label(c, name, 14, ink)
					}
					label(c, progress, 14, ink)
				})
			}
			if n == 0 {
				return
			}
			open := th.statusPanel == "queue"
			problem := queueProblem(pending)
			action := i18n.T("common_expand")
			if open {
				action = i18n.T("common_collapse")
			}
			th.capsule(c, "queue", action, disabled, true, func(ink ui.Color) {
				if problem != nil && problem.State != inbox.Editing {
					icon(c, infoIcon, 14, t.Danger)
				} else {
					icon(c, clockIcon, 14, ink)
				}
				label(c, strconv.Itoa(n), 14, ink).Shrink(0)
				text := i18n.T("chat_queued_message")
				if !open {
					if problem != nil {
						text = previewLine(problem.Text)
					} else if len(pending) > 0 {
						text = previewLine(pending[len(pending)-1].Text)
					} else {
						text = queuePreview(queued[len(queued)-1])
					}
				}
				label(c, text, 14, t.Text).Grow(1).Basis(0).Ellipsis("…")
				if !compact {
					chevron(c, open)
				}
			})
			if !open {
				if len(pending) == 0 {
					a.queueAction(c, queued[len(queued)-1], compact)
				} else if problem != nil {
					if !compact || disabled {
						a.deliveryControl(c, *problem, true)
					}
				} else if !compact {
					a.deliveryControl(c, pending[len(pending)-1], true)
				}
			}
		})
	})
	return 44
}

// An earlier failed send can block newer messages. Keep its recovery
// action beside the same preview, never beside another message.
func queueProblem(pending []inbox.Outgoing) *inbox.Outgoing {
	for i := range pending {
		switch pending[i].State {
		case inbox.Editing, inbox.NotSent, inbox.VerifyOnHost, inbox.Unconfirmed:
			return &pending[i]
		}
	}
	return nil
}

func agentDetails(c *ui.Context, agents []inbox.Agent) {
	t := c.Theme()
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		for i, agent := range agents {
			ui.Row(c.Key(agent.ID)).FillWidth().Height(44).PaddingX(14).AlignItems(ui.Center).Gap(9).Children(func() {
				status := i18n.T("task_running")
				switch agent.Status {
				case "queued":
					status = i18n.T("task_queued")
				case "stopping":
					status = i18n.T("activity_stopping")
				}
				icon(c, person, 15, t.TextMuted)
				name := cmp.Or(agent.Name, i18n.T("activity_subagent")+" "+strconv.Itoa(i+1))
				label(c, name, 15, t.Text).Grow(1).Basis(0).Ellipsis("…")
				label(c, status, 14, t.TextMuted).Shrink(0)
			})
		}
	})
}
