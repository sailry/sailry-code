package mobile

import (
	"cmp"
	"fmt"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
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

type statusView struct {
	queued                     []inbox.Message
	pending                    []inbox.Outgoing
	agents                     []inbox.Agent
	tasks                      *inbox.Message
	taskID, panel, title       string
	details                    float32
	visible, compact, disabled bool
}

func (a *app) statusFor(ch inbox.Chat, count int, room float32) statusView {
	th := a.thread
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
	}
	disabled := room < 154
	panel := th.statusPanel
	if disabled || details == 0 {
		panel = ""
		details = 0
	}
	return statusView{
		queued: queued, pending: pending, agents: th.agents, tasks: tasks, taskID: taskID,
		panel: panel, title: title, details: details, disabled: disabled,
		visible: room >= 100 && (agents+n > 0 || tasks != nil),
		compact: n > 0 && (agents > 0 || tasks != nil),
	}
}

func (v statusView) fraction(height, bottom float32) float32 {
	return (bottom + min(.68*(height-bottom), v.details+80)) / max(height, 1)
}

func (a *app) statusCapsules(c *ui.Context, v statusView, wide bool, danger s.Color, capsule func(*ui.Context, string, string, bool, bool, func(s.Color))) {
	queued, pending := v.queued, v.pending
	n, agents := len(queued)+len(pending), len(v.agents)
	tasks, taskID, disabled, compact := v.tasks, v.taskID, v.disabled, v.compact
	if agents > 0 {
		name := i18n.T("activity_subagents")
		num := strconv.Itoa(agents)
		capsule(c, "agents", name+" "+num, disabled, false, func(ink s.Color) {
			icon(c, portsIcon, 15, ink)
			if !compact && wide {
				label(c, name, 14, ink)
			}
			label(c, num, 14, ink)
		})
	}
	if tasks != nil {
		progress := fmt.Sprintf("%d/%d", tasks.Completed, len(tasks.Steps))
		name := i18n.T("activity_tasks")
		capsule(c, taskID, name+" "+progress, disabled, false, func(ink s.Color) {
			icon(c, listIcon, 15, ink)
			if !compact && wide {
				label(c, name, 14, ink)
			}
			label(c, progress, 14, ink)
		})
	}
	if n == 0 {
		return
	}
	open := v.panel == "queue"
	problem := queueProblem(pending)
	action := i18n.T("common_expand")
	if open {
		action = i18n.T("common_collapse")
	}
	capsule(c, "queue", action, disabled, true, func(ink s.Color) {
		if problem != nil && problem.State != inbox.Editing {
			icon(c, infoIcon, 14, danger)
		} else {
			icon(c, clockIcon, 14, ink)
		}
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
		queueSummary(c, strconv.Itoa(n), text, ink)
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
}

func agentLabels(i int, agent inbox.Agent) (string, string) {
	status := i18n.T("task_running")
	switch agent.Status {
	case "queued":
		status = i18n.T("task_queued")
	case "stopping":
		status = i18n.T("activity_stopping")
	}
	name := cmp.Or(agent.Name, i18n.T("activity_subagent")+" "+strconv.Itoa(i+1))
	return name, status
}
