package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// renderTaskModal shows the open task over the board: the task, its
// situation, brief and history on the wide left, its properties, people and
// conversations on a muted right column, stacked into one column in a narrow
// window. The execution or the source discussion opens in the left column,
// one at a time, through the shared conversation component; only the
// execution keeps its composer.
//
// The modal is Kit's edge-to-edge Dialog: its frost, backdrop, dialog role,
// close button, Escape and backdrop dismissal. The content sizes the panel
// and keeps clear of the close button at the panel's top right. Closing
// only clears the board's open task; admitted work, the shell's columns and
// mounted sessions stay.
func (p *workbench) renderTaskModal(c *ui.Context, task boardTask) {
	pal, m := theme.Of(c), metricsOf(c)
	s, a := p.projection, p.taskActions()
	state := taskUIOf(c)
	flushTaskToasts(c, state)
	d := &state.detail
	d.bind(task.item)
	links := taskLinksOf(task, p.services.MountConversation != nil)
	// A conversation that stopped being available closes; its mount is
	// released with its element and its session keeps running.
	if d.view == taskViewExecution && !links.execution || d.view == taskViewSource && !links.source {
		d.view = taskViewNone
	}
	pane := paneState{connected: p.data.connected, links: links}
	if task.facts.CanStop {
		// The confirmation keeps the task as it was when Stop was offered.
		pane.stop = func() { d.stopAsk, d.stopTask = true, task }
	}
	t := c.Theme()
	w, h := c.Size()
	narrow := w < t.Space(190)
	conversation := d.view != taskViewNone
	gutter := t.Space(8)
	if narrow {
		gutter = m.inset
	}
	// Kit's Bleed panel stays 24 DIP clear of the window on every side; its
	// close button is 28 DIP square, 12 from the top and the right.
	edge, closeClear := t.Space(12), t.Space(12)
	width := min(w-edge, t.Space(260))
	if narrow {
		width = w - edge
	}
	open := true
	var first ui.Element // the first focus when no reply leads
	panel := kit.Dialog(c.Key("task-modal"), &open, func() {
		top := func() {
			right := gutter
			if narrow {
				// The single column runs under the close button.
				right = closeClear
			}
			ui.Row(c.Key("top")).FillWidth().Shrink(0).Gap(m.item).AlignItems(ui.Center).
				MinHeight(t.Space(10)).Padding(t.Space(3), right, m.item, gutter).Children(func() {
				ui.Text(c.Key("where"), itemProjectName(c, s, task.item.Project)+" · "+itemNumber(task.item.ID)).
					FontSize(m.caption).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			})
		}
		info := func(scroll ui.Element) {
			scroll.Children(func() {
				ui.Column(c.Key("body")).FillWidth().Padding(0, gutter, t.Space(8), gutter).Gap(t.Space(6)).Children(func() {
					renderTaskMain(c, state, task, s, a, pane)
				})
			})
		}
		talk := func() {
			renderTaskConversationBar(c, d, task, links)
			ui.Column(c.Key("conversation")).FillWidth().Grow(3).Basis(0).MinHeight(0).Children(func() {
				if d.view == taskViewSource {
					p.renderTaskSource(c, task)
				} else {
					p.renderTaskConversation(c, task)
				}
			})
		}
		side := func(box ui.Element, head float32) {
			box.Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_properties")).Background(pal.Muted).Children(func() {
				ui.Column(c.Key("groups")).FillWidth().Padding(head, t.Space(5), m.inset, t.Space(5)).Gap(m.inset).Children(func() {
					renderTaskSide(c, d, task, s, links)
				})
			})
		}
		if narrow {
			ui.Column(c.Key("stack")).Size(width, h-edge).MinHeight(0).Children(func() {
				top()
				if conversation {
					// A narrow window gives the open conversation the
					// whole sheet; folding it brings the details back.
					talk()
					return
				}
				first = ui.Scroll(c.Key("scroll")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().Grow(1).Basis(0).
					MinHeight(0)
				first.Children(func() {
					info(ui.Column(c.Key("main")).FillWidth())
					side(ui.Column(c.Key("side")).FillWidth().BorderColor(pal.Border).BorderWidth(1, 0, 0, 0), t.Space(5))
				})
			})
		} else {
			ui.Row(c.Key("split")).Size(width, h-edge).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("main")).Grow(1).Shrink(1).Basis(0).MinWidth(0).MinHeight(0).Children(func() {
					top()
					first = ui.Scroll(c.Key("info")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().
						Grow(1).Basis(0).MinHeight(0)
					if conversation {
						// The details stay readable above an open conversation.
						first.Grow(2).MinHeight(t.Space(24))
					}
					info(first)
					if conversation {
						talk()
					}
				})
				// The properties start below Kit's close button.
				side(ui.Scroll(c.Key("side")).Focusable().Width(t.Space(75)).Shrink(0).MinHeight(0).
					BorderColor(pal.Border).BorderWidth(0, 0, 0, 1), closeClear)
			})
		}
		// The first frame puts the focus on the reply when the task waits for
		// one (renderTaskStage), and on the details otherwise.
		if !d.focused && first != (ui.Element{}) {
			d.focused = true
			first.Focus()
		}
	}, kit.DialogOptions{Bleed: true})
	// Assistive technology and the window name the dialog by the task.
	panel.Label(itemNumber(task.item.ID) + " " + task.item.Title)
	if !open {
		// The board gives the focus back to the card the modal came from.
		// Drafts stay for a reopen; the conversation folds and the first
		// focus is placed again.
		state.refocus = task.item.ID
		d.focused, d.view = false, taskViewNone
		p.closeItem()
	}
	if d.stopAsk {
		target := d.stopTask
		title := itemNumber(target.item.ID) + " " + target.item.Title
		if kit.AlertDialog(c.Key("task-stop"), &d.stopAsk, i18n.T(c, "assistant_task_stop_title"),
			i18n.T(c, "assistant_task_stop_message", "task", title),
			i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_task_stop")) == 1 {
			d.stopTask = boardTask{}
			p.stopTaskTurn(target)
		}
	}
}

// renderTaskMain is the left column: the full title, why nothing can change,
// the situation with its single primary action, the brief and the history.
func renderTaskMain(c *ui.Context, state *taskBoardUI, task boardTask, s screen, a taskActions, pane paneState) {
	pal := theme.Of(c)
	d, item := &state.detail, task.item
	ui.Text(c.Key("title"), item.Title).FillWidth().FontSize(c.Theme().Rem(10.0 / 7)).FontWeight(600).
		TextColor(pal.Foreground).Selectable()
	renderTaskBoundary(c, s, pane.connected)
	renderTaskSituation(c, state, task, s, a, pane)
	if d.editing {
		renderTaskEdit(c, state, item, s, a)
	} else {
		renderTaskBrief(c, d, item, s)
	}
	renderTaskHistory(c, d, item, s)
}

// taskSection is a titled passage of the left column.
func taskSection(c *ui.Context, key, title string, action func(), body func()) {
	pal, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(title).FillWidth().Gap(m.item).Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("title"), title).FontSize(m.title).FontWeight(600).TextColor(pal.Foreground).SingleLine().Ellipsis("…").
				Grow(1).Shrink(1).MinWidth(0)
			if action != nil {
				action()
			}
		})
		body()
	})
}

// renderTaskBrief is the description and the acceptance criteria as two
// sections, Edit beside the first; without either, one line says so.
func renderTaskBrief(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
	acceptance := strings.TrimSpace(item.AcceptanceCriteria) != ""
	edit := func() {
		b := kit.Secondary(c.Key("edit"), i18n.T(c, "assistant_task_edit")).Disabled(!s.CanWrite || d.busy).Shrink(0)
		b.OnClick(func() { d.editing, d.edit, d.problem = true, taskFormOf(item), "" })
	}
	taskSection(c, "description", i18n.T(c, "assistant_task_description"), edit, func() {
		empty := i18n.T(c, "assistant_task_brief_empty")
		if acceptance {
			empty = i18n.T(c, "assistant_task_description_empty")
		}
		taskProse(c, "text", item.Description, empty)
	})
	if acceptance {
		// The criteria stay the author's text in a light frame; no list is
		// parsed out of it and nothing is marked met.
		taskSection(c, "acceptance", i18n.T(c, "assistant_task_acceptance"), nil, func() {
			pal, m := theme.Of(c), metricsOf(c)
			ui.Column(c.Key("frame")).FillWidth().Padding(m.item, m.cardInset).Radius(pal.Radius).Border(1, pal.Border).
				Children(func() { taskProse(c, "text", item.AcceptanceCriteria, "") })
		})
	}
}

// renderTaskSide is the right column: the task's properties, who answers for
// it and runs it, and the conversations it links. Each group is a labelled
// group under a caption, separated by a rule. This turn's run state and
// times stay with the situation (renderTaskSituation).
func renderTaskSide(c *ui.Context, d *taskDetailUI, task boardTask, s screen, links taskLinks) {
	pal, m := theme.Of(c), metricsOf(c)
	item, facts := task.item, task.facts
	first := true
	group := func(key, label string, rows func()) {
		g := ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Gap(m.tight)
		if !first {
			g.Padding(m.inset, 0, 0, 0).BorderColor(pal.Border).BorderWidth(1, 0, 0, 0)
		}
		first = false
		g.Children(func() {
			ui.Text(c.Key("label"), label).FontSize(m.caption).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
			rows()
		})
	}
	stamp := func(key, label string, ms, ref int64) {
		if ms <= 0 {
			return
		}
		taskFact(c, key, label, func() {
			value := ui.Text(c.Key("at"), taskStamp(c, ms, ref)).FontSize(m.title).TextColor(pal.Foreground).SingleLine()
			kit.Tooltip(c, value, taskFullStamp(ms))
		})
	}
	group("properties", i18n.T(c, "assistant_task_properties"), func() {
		taskFact(c, "project", i18n.T(c, "assistant_project"), func() {
			taskFactText(c, "name", itemProjectName(c, s, item.Project), pal.Foreground)
		})
		taskFact(c, "stage", i18n.T(c, "assistant_task_stage"), func() {
			ui.Row(c.Key("chip")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Padding(m.hair, m.item).Radius(m.control).
				Background(taskStageTone(pal, item.Status).Alpha(0.14)).Children(func() {
				statusMark(c, item.Status)
				ui.Text(c, statusLabel(c, item.Status)).FontSize(m.caption).TextColor(pal.Foreground).SingleLine()
			})
		})
		stamp("created", i18n.T(c, "assistant_task_created_at"), item.CreatedAt, 0)
		if item.UpdatedAt != item.CreatedAt {
			stamp("updated", i18n.T(c, "assistant_task_updated_at"), item.UpdatedAt, item.CreatedAt)
		}
	})
	group("people", i18n.T(c, "assistant_task_people"), func() {
		person := func(key string) {
			if row, ok := taskOwnerRow(s, key); ok {
				renderAvatarAt(c, row, m.cardAvatar)
			}
			ink := pal.Foreground
			if key == "" {
				ink = pal.MutedForeground
			}
			taskFactText(c, "name", taskOwnerName(c, s, key), ink)
		}
		taskFact(c, "owner", i18n.T(c, "assistant_task_owner"), func() { person(item.Owner) })
		// The executor is the one the workbench established; work recorded
		// without one reads as unknown rather than taken for the owner.
		taskFact(c, "executor", i18n.T(c, "assistant_task_runner"), func() {
			switch {
			case facts.Executor != "":
				person(facts.Executor)
				if facts.Executor == item.Owner {
					ui.Text(c.Key("same"), i18n.T(c, "assistant_task_runner_owner")).FontSize(m.caption).TextColor(pal.MutedForeground).
						SingleLine().Shrink(0)
				}
			case taskHasExecution(item):
				taskFactText(c, "name", i18n.T(c, "assistant_task_runner_unknown"), pal.MutedForeground)
			default:
				taskFactText(c, "name", i18n.T(c, "assistant_task_runner_none"), pal.MutedForeground)
			}
		})
	})
	recorded := item.Session != (protocol.SessionID{}) || item.Assignment != (protocol.SessionID{})
	if !links.source && !links.execution && !recorded {
		return
	}
	group("conversations", i18n.T(c, "assistant_task_conversations"), func() {
		// One row per conversation: its name over what it is, and the action
		// that opens it in the left column. The action's accessible name is
		// the conversation's kind.
		row := func(key, label, name, kind string, run bool, view taskView, action string) {
			if name == "" {
				name = label
			}
			ui.Row(c.Key(key)).FillWidth().Gap(m.item).Padding(m.tight, 0).AlignItems(ui.Center).Children(func() {
				glyph := icons.Inbox
				if run {
					glyph = icons.Terminal
				}
				ui.Icon(c, glyph).FontSize(m.caption).TextColor(pal.MutedForeground).Shrink(0)
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
					taskFactText(c, "name", name, pal.Foreground)
					ui.Text(c.Key("kind"), kind).FontSize(m.caption).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…")
				})
				selected := d.view == view
				b := kit.Ghost(c.Key("open"), label, selected).Height(m.control).PaddingX(m.item).Shrink(0)
				b.Expanded(selected).Children(func() { ui.Text(c, action).FontSize(m.caption).SingleLine() }).OnClick(func() {
					if d.view == view {
						d.view = taskViewNone
					} else {
						d.view = view
					}
				})
			})
		}
		kind := func(label, mode string) string { return label + " · " + i18n.T(c, mode) }
		if links.source {
			label := i18n.T(c, "assistant_task_source")
			row("source", label, facts.SourceName, kind(label, "assistant_task_source_read_only"), false, taskViewSource,
				i18n.T(c, "assistant_task_view"))
		}
		switch {
		case links.execution && taskHasExecution(item):
			label := i18n.T(c, "assistant_task_execution")
			row("execution", label, facts.ExecutionName, kind(label, "assistant_task_replyable"), true, taskViewExecution,
				i18n.T(c, "assistant_task_open"))
		case links.execution:
			// A legacy card's discussion is linked, not an independent
			// execution, and its source row is suppressed by taskLinksOf.
			name := facts.ExecutionName
			if task.session == facts.SourceSession {
				name = facts.SourceName
			}
			label := i18n.T(c, "assistant_task_linked")
			row("linked", label, name, kind(label, "assistant_task_replyable"), false, taskViewExecution, i18n.T(c, "assistant_task_open"))
		case recorded:
			// A recorded conversation this window cannot open now.
			taskFact(c, "unavailable", i18n.T(c, "assistant_task_conversation"), func() {
				taskFactText(c, "name", i18n.T(c, "assistant_unavailable"), pal.Description())
			})
		}
	})
}
