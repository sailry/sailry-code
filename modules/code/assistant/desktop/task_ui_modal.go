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
// window. The execution or the source discussion takes the whole left column,
// one at a time, through the shared conversation component, under a head
// whose Back brings the details again; only the execution keeps its
// composer. The side column stays and switches between them. A narrow
// window gives the open conversation the whole sheet.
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
		d.closeView()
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
	// Kit's Bleed panel stays 24 DIP clear of the window on every side; its
	// close button is 28 DIP square, 12 from the top and the right. These
	// are Kit's DIPs, not multiples of the theme's spacing.
	const edge, closeAt, closeSize = 48, 12, 28
	width := min(w-edge, t.Space(260))
	inset := m.pane
	if narrow {
		width, inset = w-edge, m.inset
	}
	// The panel is as tall as its content, the taller column in two, up to
	// tall; only beyond it do the columns scroll. MyGo measures a Scroll
	// by its content and lets it shrink to nothing, so the frame needs no
	// estimate. An open conversation has no natural height and takes all
	// of tall.
	tall := min(h-edge, t.Space(200))
	// Both columns start at the panel's top. Kit's close button floats over
	// the top right corner, so only the line beside it keeps clear: the
	// properties heading in two columns, the task's place in one.
	clearance := float32(closeAt + closeSize + m.item)
	mainClear, sideClear := float32(0), clearance-(inset-m.item)
	if narrow {
		mainClear, sideClear = clearance-inset, 0
	}
	open := true
	var first ui.Element // the first focus when no reply leads
	panel := kit.Dialog(c.Key("task-modal"), &open, func() {
		edit := taskEditorOf(c, state, task.item, s, a)
		info := func(scroll ui.Element) {
			scroll.Children(func() {
				ui.Column(c.Key("body")).FillWidth().Padding(inset).Gap(m.pane).Children(func() {
					renderTaskMain(c, state, task, s, a, pane, edit, mainClear)
				})
			})
		}
		// The open conversation in the details' place: its head, then the
		// native conversation in all the space below.
		talk := func(right float32) {
			renderTaskConversationHead(c, d, task, inset, right)
			ui.Column(c.Key("conversation")).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
				if d.view == taskViewSource {
					p.renderTaskSource(c, task)
				} else {
					p.renderTaskConversation(c, task)
				}
			})
		}
		side := func(box ui.Element) {
			box.Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_properties")).Background(pal.Muted).Children(func() {
				// Rows carry their own m.item inset so that a conversation
				// button's hover fill reaches past the text it lines up with.
				ui.Column(c.Key("groups")).FillWidth().Padding(inset, inset-m.item).Gap(m.inset).Children(func() {
					renderTaskSide(c, d, task, s, links, edit, sideClear)
				})
			})
		}
		frame := ui.Column(c.Key("frame")).Width(width).MinHeight(0)
		if conversation {
			frame.Height(tall)
		} else {
			frame.MaxHeight(tall)
		}
		if edit != nil {
			// An edit spans both columns: its fields on the left, its pickers
			// on the right. One group names it, and Escape cancels it before
			// it reaches the dialog.
			frame.Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_edit")).OnShortcut(0, ui.KeyEscape, edit.cancel)
		}
		frame.Children(func() {
			if narrow {
				if conversation {
					// The head keeps clear of the close button.
					talk(clearance)
					return
				}
				first = ui.Scroll(c.Key("scroll")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().Grow(1).
					MinHeight(0)
				first.Children(func() {
					info(ui.Column(c.Key("main")).FillWidth())
					side(ui.Column(c.Key("side")).FillWidth().BorderColor(pal.Border).BorderWidth(1, 0, 0, 0))
				})
				return
			}
			// The row is as tall as its taller column; both stretch to it.
			ui.Row(c.Key("split")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("main")).Grow(1).Shrink(1).Basis(0).MinWidth(0).MinHeight(0).Children(func() {
					if conversation {
						talk(inset)
						return
					}
					first = ui.Scroll(c.Key("info")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().
						Grow(1).MinHeight(0)
					info(first)
				})
				side(ui.Scroll(c.Key("side")).Focusable().Width(t.Space(75)).Shrink(0).MinHeight(0).
					BorderColor(pal.Border).BorderWidth(0, 0, 0, 1))
			})
		})
		// The first frame puts the focus on the reply when the task waits for
		// one (renderTaskStage), and on the details otherwise. Back returns it
		// to the control that opened the conversation, or to the details when
		// that control is gone or the conversation came open with the modal.
		if first != (ui.Element{}) && (!d.focused || d.backFocus) {
			d.focused, d.backFocus, d.back = true, false, ""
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
		d.focused, d.view, d.back, d.backFocus = false, taskViewNone, "", false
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

// renderTaskWhere is the task's project and number, the first line of the
// details. Its line is as tall as the side column's headings, so both
// columns' first lines share a top and a center.
func renderTaskWhere(c *ui.Context, s screen, item service.Item) {
	pal, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("where")).Grow(1).Shrink(1).MinWidth(0).MinHeight(m.control).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("text"), itemProjectName(c, s, item.Project)+" · "+itemNumber(item.ID)).FontSize(m.caption).
			TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
	})
}

// renderTaskMain is the left column: the full title, why nothing can change,
// the situation with its single primary action, the brief and the history.
// An open edit turns the title and the brief into fields where they stand.
// The task's place leads, right above the title; clearance keeps its line out
// from under the close button.
func renderTaskMain(c *ui.Context, state *taskBoardUI, task boardTask, s screen, a taskActions, pane paneState, edit *taskEditor, clearance float32) {
	pal, m := theme.Of(c), metricsOf(c)
	d, item := &state.detail, task.item
	ui.Column(c.Key("head")).FillWidth().Gap(m.tight).Children(func() {
		ui.Row(c.Key("where-line")).FillWidth().Padding(0, clearance, 0, 0).Children(func() { renderTaskWhere(c, s, item) })
		if edit != nil {
			renderTaskEditTitle(c, d, edit)
		} else {
			ui.Text(c.Key("title"), item.Title).FillWidth().FontSize(m.heading).FontWeight(600).
				TextColor(pal.Foreground).Selectable()
		}
	})
	renderTaskBoundary(c, s, pane.connected)
	renderTaskSituation(c, state, task, s, a, pane)
	renderTaskBrief(c, d, item, s, edit)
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
// sections, the Edit icon in the first one's heading; without either, one
// line says so. While editing, both sections hold their fields, empty ones
// included, and the edit's Cancel and Save take Edit's place.
func renderTaskBrief(c *ui.Context, d *taskDetailUI, item service.Item, s screen, editor *taskEditor) {
	if editor != nil {
		description, acceptance := i18n.T(c, "assistant_task_description"), i18n.T(c, "assistant_task_acceptance")
		taskSection(c, "description", description, func() { renderTaskEditActions(c, d, editor) },
			func() { renderTaskEditText(c, d, &d.edit.Description, description) })
		taskSection(c, "acceptance", acceptance, nil, func() { renderTaskEditText(c, d, &d.edit.Acceptance, acceptance) })
		return
	}
	acceptance := strings.TrimSpace(item.AcceptanceCriteria) != ""
	edit := func() { renderTaskEditOpen(c, d, item, s) }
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
// times stay with the situation (renderTaskSituation). While editing, the
// owner and an open project become pickers in their rows; everything else
// stays read only.
//
// Headings, keys and values share the body size; the heading differs by
// weight and ink, a key by its muted ink. A heading is an item step above
// its rows, the rows a tight step apart, and a rule between groups an inset
// step from each. clearance keeps the first heading out from under the close
// button.
func renderTaskSide(c *ui.Context, d *taskDetailUI, task boardTask, s screen, links taskLinks, edit *taskEditor, clearance float32) {
	pal, m := theme.Of(c), metricsOf(c)
	item, facts := task.item, task.facts
	first := true
	group := func(key, label string, rows func()) {
		g := ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Gap(m.item)
		right := m.item
		if first {
			right = max(right, clearance)
		} else {
			g.Padding(m.inset, 0, 0, 0).BorderColor(pal.Border).BorderWidth(1, 0, 0, 0)
		}
		first = false
		g.Children(func() {
			ui.Row(c.Key("heading")).FillWidth().MinHeight(m.control).AlignItems(ui.Center).Padding(0, right, 0, m.item).Children(func() {
				ui.Text(c.Key("label"), label).FontSize(m.title).FontWeight(600).TextColor(pal.Foreground).SingleLine().
					Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
			})
			ui.Column(c.Key("rows")).FillWidth().Gap(m.tight).Children(rows)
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
			if edit != nil && edit.project {
				renderTaskEditPicker(c, "assistant-task-edit-project", &d.edit.Project, i18n.T(c, "assistant_project"),
					taskProjectOptions(c, s), edit.locked)
				return
			}
			taskFactText(c, "name", itemProjectName(c, s, item.Project), pal.Foreground)
		})
		taskFact(c, "stage", i18n.T(c, "assistant_task_stage"), func() {
			ui.Row(c.Key("chip")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Padding(m.hair, m.item).Radius(m.control).
				Background(taskStageTone(pal, item.Status).Alpha(0.14)).Children(func() {
				statusMark(c, item.Status)
				ui.Text(c, statusLabel(c, item.Status)).FontSize(m.title).TextColor(pal.Foreground).SingleLine()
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
		taskFact(c, "owner", i18n.T(c, "assistant_task_owner"), func() {
			if edit != nil {
				renderTaskEditPicker(c, "assistant-task-edit-owner", &d.edit.Owner, i18n.T(c, "assistant_task_owner"),
					taskEditOwnerOptions(c, s.Recipients, item.Owner), edit.locked)
				return
			}
			person(item.Owner)
		})
		if edit != nil && taskHasExecution(item) && d.edit.Owner != item.Owner {
			ui.Text(c.Key("owner-note"), i18n.T(c, "assistant_task_owner_keeps_run")).FillWidth().PaddingX(m.item).
				FontSize(m.caption).TextColor(pal.MutedForeground)
		}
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
		// One button per conversation, the whole row: its name over what it
		// is. It opens the conversation in the left column in the details'
		// place, switches to it from the other, and brings the details back
		// when it is the open one. The accessible name is the conversation's
		// kind, the description and tooltip its full name. Kit's ghost
		// states color hover and the open row without changing type or size.
		row := func(key, label, name, kind string, run bool, view taskView) {
			if name == "" {
				name = label
			}
			selected := d.view == view
			b := kit.Ghost(c.Key(key), label, selected).FillWidth().Justify(ui.Start).AlignItems(ui.Center).Gap(m.item).
				Padding(m.item).Description(name).Expanded(selected)
			b.Children(func() {
				glyph := icons.Inbox
				if run {
					glyph = icons.Terminal
				}
				ui.Icon(c, glyph).FontSize(m.mark).TextColor(pal.MutedForeground).Shrink(0)
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
					taskFactText(c, "name", name, pal.Foreground)
					ui.Text(c.Key("kind"), kind).FontSize(m.caption).TextColor(pal.MutedForeground).SingleLine().Ellipsis("…").
						MinWidth(0)
				})
			})
			b.OnClick(func() {
				if d.view == view {
					d.closeView()
				} else {
					d.openView(view, key)
				}
			})
			if d.takeBackFocus(key) {
				b.Focus()
			}
			kit.Tooltip(c, b, name)
		}
		kind := func(label, mode string) string { return label + " · " + i18n.T(c, mode) }
		if links.source {
			label := i18n.T(c, "assistant_task_source")
			row(taskTriggerSource, label, facts.SourceName, kind(label, "assistant_task_source_read_only"), false, taskViewSource)
		}
		switch {
		case links.execution && taskHasExecution(item):
			label := i18n.T(c, "assistant_task_execution")
			row(taskTriggerExecution, label, facts.ExecutionName, kind(label, "assistant_task_replyable"), true, taskViewExecution)
		case links.execution:
			// A legacy card's discussion is linked, not an independent
			// execution, and its source row is suppressed by taskLinksOf.
			name := facts.ExecutionName
			if task.session == facts.SourceSession {
				name = facts.SourceName
			}
			label := i18n.T(c, "assistant_task_linked")
			row(taskTriggerLinked, label, name, kind(label, "assistant_task_replyable"), false, taskViewExecution)
		case recorded:
			// A recorded conversation this window cannot open now.
			taskFact(c, "unavailable", i18n.T(c, "assistant_task_conversation"), func() {
				taskFactText(c, "name", i18n.T(c, "assistant_unavailable"), pal.Description())
			})
		}
	})
}
