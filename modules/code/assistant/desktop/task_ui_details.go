package desktop

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// taskDetailUI holds the details pane's drafts for the open task. Opening
// another task drops them; a failed write keeps them.
type taskDetailUI struct {
	item uint64

	editing  bool
	edit     taskForm
	start    taskForm
	summary  string
	note     string
	deliver  bool // the delivery form is open for an agent-owned task
	reject   bool // the return form is open
	problem  string
	busy     bool
	attempt  int
	expanded bool // the task conversation is open below the details
}

func (d *taskDetailUI) bind(item service.Item) {
	if d.item == item.ID {
		return
	}
	*d = taskDetailUI{item: item.ID, attempt: d.attempt + 1}
	d.start = taskFormOf(item)
}

// run starts one write; done may arrive after another task was opened, so
// attempt keeps a late result out of the new drafts.
func (d *taskDetailUI) run(c *ui.Context, state *taskBoardUI, success string, call func(func(error)), ok func()) {
	if d.busy {
		return
	}
	d.busy, d.problem = true, ""
	attempt := d.attempt
	call(func(err error) {
		if d.attempt != attempt {
			return
		}
		d.busy = false
		if state.finish(c, err, success) && ok != nil {
			ok()
		}
	})
}

// renderTaskPane is the board's details pane: the task first, then its
// conversation, which opens below the details and keeps its composer.
func (p *workbench) renderTaskPane(c *ui.Context, task boardTask) {
	m := metricsOf(c)
	s, a := p.projection, p.taskActions()
	state := taskUIOf(c)
	flushTaskToasts(c, state)
	d := &state.detail
	d.bind(task.item)
	conversation := task.session != (protocol.SessionID{}) && p.services.MountConversation != nil
	ui.Column(c.Key("task-pane")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		info := ui.Scroll(c.Key("info")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().Grow(1).Basis(0).MinHeight(0)
		if d.expanded && conversation {
			// The details stay readable above an open conversation.
			info.Grow(2).MinHeight(c.Theme().Space(24))
		}
		info.Children(func() {
			ui.Column(c.Key("body")).FillWidth().Padding(m.inset).Gap(m.section).Children(func() {
				renderTaskInfo(c, state, task.item, s, a, conversation)
			})
		})
		renderTaskConversationToggle(c, d, task, conversation)
		if d.expanded && conversation {
			ui.Column(c.Key("conversation")).FillWidth().Grow(3).Basis(0).MinHeight(0).Children(func() {
				p.renderTaskConversation(c, task)
			})
		}
	})
}

func renderTaskInfo(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions, conversation bool) {
	d := &state.detail
	if item.NeedsInput != "" {
		renderTaskNeedsInput(c, d, item.NeedsInput, conversation)
	}
	renderTaskFacts(c, item, s)
	if d.editing {
		renderTaskEdit(c, state, item, s, a)
	} else {
		renderTaskBrief(c, d, item, s)
	}
	renderTaskStage(c, state, item, s, a)
	renderTaskHistory(c, item, s)
}

// renderTaskNeedsInput leads the pane with the Node's question; replying
// happens in the task conversation.
func renderTaskNeedsInput(c *ui.Context, d *taskDetailUI, question string, conversation bool) {
	p, m := theme.Of(c), metricsOf(c)
	label := i18n.T(c, "assistant_activity_input")
	ui.Column(c.Key("needs-input")).Role(ui.RoleAlert).Label(label).Description(question).FillWidth().Gap(m.tight).Padding(m.cardInset).
		Radius(p.Radius).Background(p.Warning.Alpha(0.12)).Border(1, p.Warning.Alpha(0.4)).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("dot")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			ui.Text(c, label).FontSize(m.caption).FontWeight(600).TextColor(p.Foreground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			if conversation && !d.expanded {
				kit.Secondary(c.Key("reply"), i18n.T(c, "assistant_task_reply")).Shrink(0).OnClick(func() { d.expanded = true })
			}
		})
		ui.Text(c.Key("question"), question).FillWidth().FontSize(m.title).TextColor(p.Foreground).Selectable()
	})
}

// renderTaskFacts are the stage, owner, project and run state as one
// aligned label column.
func renderTaskFacts(c *ui.Context, item service.Item, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	fact := func(key, label string, value func()) {
		ui.Row(c.Key(key)).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("label"), label).Width(c.Theme().Space(22)).Shrink(0).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
			ui.Row(c.Key("value")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(value)
		})
	}
	text := func(value string, ink ui.Color) {
		ui.Text(c, value).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	}
	ui.Column(c.Key("facts")).FillWidth().Gap(m.hair).Children(func() {
		fact("stage", i18n.T(c, "assistant_task_stage"), func() {
			statusMark(c, item.Status)
			text(statusLabel(c, item.Status), p.Foreground)
		})
		fact("owner", i18n.T(c, "assistant_task_owner"), func() {
			if row, ok := taskOwnerRow(s, item.Owner); ok {
				renderAvatarAt(c, row, m.cardAvatar)
			}
			ink := p.Foreground
			if item.Owner == "" {
				ink = p.MutedForeground
			}
			text(taskOwnerName(c, s, item.Owner), ink)
		})
		fact("project", i18n.T(c, "assistant_project"), func() { text(itemProjectName(c, s, item.Project), p.Foreground) })
		if state := taskVisibleWorkState(s.CardMeta[item.ID].WorkState); state != cardWorkNone {
			fact("run", i18n.T(c, "assistant_task_conversation"), func() { renderCardWorkState(c.Key("state"), state) })
		}
	})
}

// taskVisibleWorkState hides the finished-turn state: a turn ending is no
// standing condition of the task, and the stage already says what follows.
func taskVisibleWorkState(state cardWorkState) cardWorkState {
	if state == cardWorkTurnFinished {
		return cardWorkNone
	}
	return state
}

func taskSection(c *ui.Context, key, title string, action func(), body func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(title).FillWidth().Gap(m.tight).Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			if action != nil {
				action()
			}
		})
		body()
	})
}

func taskProse(c *ui.Context, key, text, empty string) {
	p, m := theme.Of(c), metricsOf(c)
	if strings.TrimSpace(text) == "" {
		ui.Text(c.Key(key), empty).FontSize(m.caption).TextColor(p.Description())
		return
	}
	ui.Text(c.Key(key), text).FillWidth().FontSize(m.title).TextColor(p.Foreground).Selectable()
}

func renderTaskBrief(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
	edit := func() {
		b := kit.Secondary(c.Key("edit"), i18n.T(c, "assistant_task_edit")).Disabled(!s.CanWrite || d.busy).Shrink(0)
		b.OnClick(func() { d.editing, d.edit, d.problem = true, taskFormOf(item), "" })
	}
	taskSection(c, "description", i18n.T(c, "assistant_task_description"), edit, func() {
		taskProse(c, "text", item.Description, i18n.T(c, "assistant_task_none"))
	})
	taskSection(c, "acceptance", i18n.T(c, "assistant_task_acceptance"), nil, func() {
		taskProse(c, "text", item.AcceptanceCriteria, i18n.T(c, "assistant_task_none"))
	})
}

// renderTaskEdit edits the brief and the owner. The project changes only
// before any execution exists; a new owner never restarts admitted work.
func renderTaskEdit(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	p, m := theme.Of(c), metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite
	projectOpen := taskProjectEditable(item)
	cancel := func() {
		if !d.busy {
			d.editing, d.problem = false, ""
		}
	}
	save := func() {
		form := d.edit
		form.Title = strings.TrimSpace(form.Title)
		if form.Title == "" {
			d.problem = "assistant_task_title_required"
			return
		}
		if !projectOpen {
			form.Project = taskProjectKey(item)
		}
		if a.EditTask == nil || locked {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_saved"), func(done func(error)) { a.EditTask(item, form, done) }, func() { d.editing = false })
	}
	form := ui.Column(c.Key("edit")).Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_edit")).FillWidth().Gap(m.item)
	form.OnShortcut(0, ui.KeyEscape, cancel)
	form.Children(func() {
		taskField(c, "title", i18n.T(c, "assistant_task_title"), func() {
			ui.TextInput(c.Key("input"), &d.edit.Title).Label(i18n.T(c, "assistant_task_title")).FillWidth().Disabled(d.busy).OnSubmit(save)
		})
		if d.problem != "" {
			taskMessage(c, "problem", i18n.T(c, d.problem))
		}
		taskField(c, "description", i18n.T(c, "assistant_task_description"), func() {
			taskTextArea(c, "input", &d.edit.Description, i18n.T(c, "assistant_task_description"), i18n.T(c, "assistant_task_optional"), d.busy)
		})
		taskField(c, "acceptance", i18n.T(c, "assistant_task_acceptance"), func() {
			taskTextArea(c, "input", &d.edit.Acceptance, i18n.T(c, "assistant_task_acceptance"), i18n.T(c, "assistant_task_optional"), d.busy)
		})
		ui.Row(c.Key("choices")).FillWidth().Wrap().Gap(m.item).Children(func() {
			if projectOpen {
				taskField(c, "project", i18n.T(c, "assistant_project"), func() {
					kit.SelectField(c.Key("select"), "assistant-task-edit-project", &d.edit.Project, kit.SelectProps{
						Label: i18n.T(c, "assistant_project"), Options: taskProjectOptions(c, s), Disabled: locked,
					})
				})
			}
			taskField(c, "owner", i18n.T(c, "assistant_task_owner"), func() {
				kit.SelectField(c.Key("select"), "assistant-task-edit-owner", &d.edit.Owner, kit.SelectProps{
					Label: i18n.T(c, "assistant_task_owner"), Options: taskEditOwnerOptions(c, s.Recipients, item.Owner), Disabled: locked,
				})
			})
		})
		if taskHasExecution(item) && d.edit.Owner != item.Owner {
			ui.Text(c.Key("owner-note"), i18n.T(c, "assistant_task_owner_keeps_run")).FillWidth().FontSize(m.caption).TextColor(p.MutedForeground)
		}
		ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).OnClick(cancel)
			kit.PrimaryBusy(c.Key("save"), i18n.T(c, "assistant_task_save"), locked, d.busy).OnClick(save)
		})
	})
}

// renderTaskStage offers the next step for the task's stage.
func renderTaskStage(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	switch {
	case item.PendingStart != "":
		renderTaskPendingStart(c, state, item, s, a)
	case taskStartable(item):
		renderTaskStart(c, state, item, s, a)
	case item.Status == service.Todo:
		taskSection(c, "queued", i18n.T(c, "assistant_task_start_heading"), nil, func() {
			taskProse(c, "text", i18n.T(c, "assistant_task_dispatched"), "")
		})
	}
	switch item.Status {
	case service.InProgress:
		if item.ReviewNote != "" {
			taskSection(c, "returned", i18n.T(c, "assistant_task_review_note"), nil, func() { taskProse(c, "text", item.ReviewNote, "") })
		}
		if item.Progress != "" {
			taskSection(c, "progress", i18n.T(c, "assistant_task_progress"), nil, func() { taskProse(c, "text", item.Progress, "") })
		}
		renderTaskDeliver(c, state, item, s, a)
	case service.InReview:
		taskSection(c, "delivery", i18n.T(c, "assistant_task_delivery"), nil, func() {
			taskProse(c, "text", item.Delivery, i18n.T(c, "assistant_task_none"))
		})
		renderTaskReview(c, state, item, s, a)
	case service.Done:
		taskSection(c, "result", i18n.T(c, "assistant_task_result"), nil, func() {
			taskProse(c, "text", item.Delivery, i18n.T(c, "assistant_task_none"))
		})
	}
}

// taskHasExecution reports Node work linked to the task.
func taskHasExecution(item service.Item) bool { return item.Assignment != (protocol.SessionID{}) }

func taskAgentOwner(owner string) bool {
	return strings.HasPrefix(owner, "team:") || strings.HasPrefix(owner, "role:")
}

// taskStartable: a To do task without work starts; so does one dragged into
// In progress for a team or role that no execution runs yet.
func taskStartable(item service.Item) bool {
	if item.PendingStart != "" || taskHasExecution(item) {
		return false
	}
	return item.Status == service.Todo || item.Status == service.InProgress && taskAgentOwner(item.Owner)
}

func taskProjectEditable(item service.Item) bool {
	return item.Status == service.Todo && item.PendingStart == "" && !taskHasExecution(item)
}

// renderTaskPendingStart replaces Start while an earlier start's outcome is
// unknown: the action inspects that request and never sends another.
func renderTaskPendingStart(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	p, m := theme.Of(c), metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite || a.StartTask == nil
	check := func() {
		if !locked {
			d.run(c, state, i18n.T(c, "assistant_task_start_checked"), func(done func(error)) { a.StartTask(item, taskFormOf(item), done) }, nil)
		}
	}
	taskSection(c, "pending", i18n.T(c, "assistant_task_start_pending"), nil, func() {
		ui.Column(c.Key("body")).FillWidth().Gap(m.item).Padding(m.cardInset).Radius(p.Radius).Border(1, p.Warning.Alpha(0.4)).Children(func() {
			ui.Text(c.Key("hint"), i18n.T(c, "assistant_task_start_pending_hint", "owner", taskOwnerName(c, s, item.Owner),
				"project", itemProjectName(c, s, item.Project))).FillWidth().FontSize(m.caption).TextColor(p.MutedForeground)
			ui.Row(c.Key("footer")).FillWidth().Justify(ui.End).Children(func() {
				kit.PrimaryBusy(c.Key("check"), i18n.T(c, "assistant_task_start_check"), locked, d.busy).OnClick(check)
			})
		})
	})
}

// openTaskConversation opens the task with its conversation expanded.
func openTaskConversation(c *ui.Context, item service.Item, open func(service.Item)) {
	if open == nil {
		return
	}
	d := &taskUIOf(c).detail
	d.bind(item)
	d.expanded = true
	open(item)
}

// renderTaskStart is the one confirmation of a start: the chosen owner and
// project stay visible beside the action that dispatches or claims it.
func renderTaskStart(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	p, m := theme.Of(c), metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite || a.StartTask == nil
	// A team or role runs in a project; without one nothing can be dispatched.
	noProject := taskAgentOwner(d.start.Owner) && d.start.Project == ""
	blocked := locked || d.start.Owner == "" || noProject
	start := func() {
		if blocked {
			return
		}
		form := taskFormOf(item)
		form.Owner, form.Project = d.start.Owner, d.start.Project
		d.run(c, state, i18n.T(c, "assistant_task_started"), func(done func(error)) { a.StartTask(item, form, done) }, nil)
	}
	taskSection(c, "start", i18n.T(c, "assistant_task_start_heading"), nil, func() {
		ui.Column(c.Key("form")).FillWidth().Gap(m.item).Padding(m.cardInset).Radius(p.Radius).Border(1, p.Border).Children(func() {
			ui.Row(c.Key("choices")).FillWidth().Wrap().Gap(m.item).Children(func() {
				taskField(c, "owner", i18n.T(c, "assistant_task_owner"), func() {
					kit.SelectField(c.Key("select"), "assistant-task-start-owner", &d.start.Owner, kit.SelectProps{
						Label: i18n.T(c, "assistant_task_owner"), Placeholder: i18n.T(c, "assistant_task_owner_choose"),
						Options: taskOwnerOptions(c, s.Recipients, false), Disabled: locked,
					})
				})
				taskField(c, "project", i18n.T(c, "assistant_project"), func() {
					kit.SelectField(c.Key("select"), "assistant-task-start-project", &d.start.Project, kit.SelectProps{
						Label: i18n.T(c, "assistant_project"), Options: taskProjectOptions(c, s), Disabled: locked,
					})
				})
			})
			hint, ink := i18n.T(c, "assistant_task_start_hint"), p.MutedForeground
			switch {
			case noProject:
				hint, ink = i18n.T(c, "assistant_task_start_needs_project"), p.Foreground
			case d.start.Owner == taskOwnerHuman:
				hint = i18n.T(c, "assistant_task_claim_hint")
			}
			ui.Row(c.Key("footer")).FillWidth().Gap(m.item).AlignItems(ui.Center).Wrap().Children(func() {
				note := ui.Text(c.Key("hint"), hint).FontSize(m.caption).TextColor(ink).Grow(1).Shrink(1).MinWidth(0)
				if noProject {
					note.Role(ui.RoleAlert).Label(hint)
				}
				kit.PrimaryBusy(c.Key("start"), taskStartLabel(c, d.start.Owner), blocked, d.busy).Shrink(0).OnClick(start)
			})
		})
	})
}

// renderTaskDeliver submits the delivery summary. The person delivers their
// own work; for an agent's task the form opens on request.
func renderTaskDeliver(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	m := metricsOf(c)
	d := &state.detail
	own := item.Owner == taskOwnerHuman || item.Owner == ""
	if !own && !d.deliver {
		ui.Row(c.Key("deliver-open")).FillWidth().Justify(ui.End).Children(func() {
			kit.Secondary(c.Key("open"), i18n.T(c, "assistant_task_deliver_for")).Disabled(!s.CanWrite).OnClick(func() { d.deliver = true })
		})
		return
	}
	locked := d.busy || !s.CanWrite || a.DeliverTask == nil
	submit := func() {
		summary := strings.TrimSpace(d.summary)
		if summary == "" {
			d.problem = "assistant_task_summary_required"
			return
		}
		if locked {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_delivered"), func(done func(error)) { a.DeliverTask(item, summary, done) },
			func() { d.summary, d.deliver = "", false })
	}
	taskSection(c, "deliver", i18n.T(c, "assistant_task_delivery"), nil, func() {
		form := ui.Column(c.Key("form")).FillWidth().Gap(m.item)
		form.OnShortcut(0, ui.KeyEscape, func() {
			if !d.busy && !own {
				d.deliver, d.problem = false, ""
			}
		})
		form.Children(func() {
			taskTextArea(c, "summary", &d.summary, i18n.T(c, "assistant_task_delivery"), i18n.T(c, "assistant_task_summary_placeholder"), d.busy)
			if d.problem != "" {
				taskMessage(c, "problem", i18n.T(c, d.problem))
			}
			ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
				if !own {
					kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).OnClick(func() { d.deliver, d.problem = false, "" })
				}
				kit.PrimaryBusy(c.Key("submit"), i18n.T(c, "assistant_task_deliver"), locked, d.busy).OnClick(submit)
			})
		})
	})
}

// renderTaskReview accepts the delivery or returns it with a note.
func renderTaskReview(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	m := metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite
	accept := func() {
		if locked || a.AcceptTask == nil {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_accepted"), func(done func(error)) { a.AcceptTask(item, done) }, nil)
	}
	send := func() {
		note := strings.TrimSpace(d.note)
		if note == "" {
			d.problem = "assistant_task_note_required"
			return
		}
		if locked || a.ReturnTask == nil {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_returned"), func(done func(error)) { a.ReturnTask(item, note, done) },
			func() { d.note, d.reject = "", false })
	}
	if !d.reject {
		ui.Row(c.Key("review")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
			kit.Secondary(c.Key("return"), i18n.T(c, "assistant_task_return")).Disabled(locked).OnClick(func() { d.reject, d.problem = true, "" })
			kit.PrimaryBusy(c.Key("accept"), i18n.T(c, "assistant_task_accept"), locked, d.busy).OnClick(accept)
		})
		return
	}
	cancel := func() {
		if !d.busy {
			d.reject, d.problem = false, ""
		}
	}
	taskSection(c, "return", i18n.T(c, "assistant_task_return"), nil, func() {
		form := ui.Column(c.Key("form")).FillWidth().Gap(m.item)
		form.OnShortcut(0, ui.KeyEscape, cancel)
		form.Children(func() {
			taskTextArea(c, "note", &d.note, i18n.T(c, "assistant_task_review_note"), i18n.T(c, "assistant_task_note_placeholder"), d.busy)
			if d.problem != "" {
				taskMessage(c, "problem", i18n.T(c, d.problem))
			}
			ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).OnClick(cancel)
				kit.PrimaryBusy(c.Key("send"), i18n.T(c, "assistant_task_return_send"), locked, d.busy).OnClick(send)
			})
		})
	})
}

// renderTaskHistory lists the task's records, newest first, with earlier
// deliveries and review notes in full.
func renderTaskHistory(c *ui.Context, item service.Item, s screen) {
	var records []service.TaskRecord
	for _, r := range s.TaskHistory {
		if r.ItemID == item.ID {
			records = append(records, r)
		}
	}
	if len(records) == 0 {
		return
	}
	slices.SortStableFunc(records, func(a, b service.TaskRecord) int {
		switch {
		case a.Revision != b.Revision:
			return int(b.Revision) - int(a.Revision)
		case a.At != b.At:
			if a.At > b.At {
				return -1
			}
			return 1
		}
		return 0
	})
	p, m := theme.Of(c), metricsOf(c)
	taskSection(c, "history", i18n.T(c, "assistant_task_history"), nil, func() {
		ui.Column(c.Key("records")).FillWidth().Gap(m.item).Children(func() {
			for i, r := range records {
				title := taskRecordTitle(c, r, s)
				ui.Row(c.Key(i)).Role(ui.RoleGroup).Label(title).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
					ui.Box(c.Key("dot")).Size(m.dot*0.75, m.dot*0.75).Margin((m.caption*1.4-m.dot*0.75)/2, 0, 0, 0).
						Radius(m.dot).Background(taskRecordInk(p, r.Kind)).Shrink(0)
					ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
						ui.Row(c.Key("head")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).FontSize(m.caption).FontWeight(500).TextColor(p.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
							if r.At != 0 {
								at := time.UnixMilli(r.At).Local()
								stamp := ui.Text(c.Key("at"), at.Format(i18n.T(c, "assistant_card_date"))).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
								kit.Tooltip(c, stamp, at.Format("2006-01-02 15:04:05 MST -07:00"))
							}
						})
						if r.Text != "" {
							ui.Text(c.Key("text"), r.Text).FillWidth().FontSize(m.caption).TextColor(p.MutedForeground).Selectable()
						}
					})
				})
			}
		})
	})
}

// taskRecordTitle names every record kind in the user's language; an
// unknown or incomplete record reads as a generic update, never as its enum.
func taskRecordTitle(c *ui.Context, r service.TaskRecord, s screen) string {
	stage := func(status service.Status) (string, bool) {
		if slices.Contains(boardStages[:], status) {
			return statusLabel(c, status), true
		}
		return "", false
	}
	switch r.Kind {
	case service.RecordCreated:
		return i18n.T(c, "assistant_task_record_created")
	case service.RecordEdited:
		return i18n.T(c, "assistant_task_record_edited")
	case service.RecordMoved:
		if label, ok := stage(r.Status); ok {
			return i18n.T(c, "assistant_move_to", "stage", label)
		}
	case service.RecordReassigned:
		return i18n.T(c, "assistant_task_record_reassigned", "owner", taskOwnerName(c, s, r.Owner))
	case service.RecordSessionLinked, service.RecordExecutionLinked:
		return i18n.T(c, "assistant_task_record_linked")
	case service.RecordExecutionEvent:
		switch r.State {
		case service.ExecutionStarted:
			return i18n.T(c, "assistant_task_record_started")
		case service.ExecutionTurnEnded:
			return i18n.T(c, "assistant_card_turn_finished")
		case service.ExecutionDelivered:
			return i18n.T(c, "assistant_task_record_delivered")
		}
		return i18n.T(c, "assistant_task_record_execution")
	case service.RecordNodeWork:
		if label, ok := stage(r.Status); ok && r.Status != r.PreviousStatus {
			return i18n.T(c, "assistant_task_record_node_moved", "stage", label)
		}
		return i18n.T(c, "assistant_task_record_execution")
	case service.RecordStartIntent:
		return i18n.T(c, "assistant_task_record_start_intent", "owner", taskOwnerName(c, s, r.Owner))
	case service.RecordStartFailed:
		return i18n.T(c, "assistant_task_record_start_failed")
	case service.RecordProgress:
		return i18n.T(c, "assistant_task_progress")
	case service.RecordDelivered:
		return i18n.T(c, "assistant_task_record_delivered")
	case service.RecordReturned:
		return i18n.T(c, "assistant_task_record_returned")
	case service.RecordAccepted:
		return i18n.T(c, "assistant_task_record_accepted")
	}
	return i18n.T(c, "assistant_task_record_updated")
}

func taskRecordInk(p *theme.Palette, kind service.TaskRecordKind) ui.Color {
	switch kind {
	case service.RecordDelivered:
		return p.Info
	case service.RecordReturned, service.RecordStartFailed:
		return p.Warning
	case service.RecordAccepted:
		return p.Success
	}
	return p.MutedForeground
}

// renderTaskConversationToggle opens the conversation below the details.
// Closing it unmounts the conversation; its draft stays with its session.
func renderTaskConversationToggle(c *ui.Context, d *taskDetailUI, task boardTask, available bool) {
	p, m := theme.Of(c), metricsOf(c)
	label := i18n.T(c, "assistant_task_conversation")
	bar := ui.Row(c.Key("conversation-bar")).FillWidth().Shrink(0).Padding(m.tight, m.inset).BorderColor(p.Separator()).BorderWidth(1, 0, 0, 0)
	bar.Children(func() {
		if !available {
			ui.Row(c.Key("unavailable")).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
				ui.Text(c, label).FontSize(m.title).FontWeight(600).TextColor(p.MutedForeground).SingleLine().Shrink(0)
				key := "assistant_unavailable"
				if task.item.Session == (protocol.SessionID{}) && task.item.Assignment == (protocol.SessionID{}) {
					key = "assistant_unlinked"
				}
				ui.Text(c, i18n.T(c, key)).FontSize(m.caption).TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			return
		}
		toggle := ui.ButtonBase(c.Key("toggle")).Label(label).Expanded(d.expanded).FillWidth().MinHeight(m.control).PaddingX(m.tight).
			Gap(m.item).AlignItems(ui.Center).Radius(p.Radius).FocusRingColor(p.Ring).Cursor(ui.CursorPointer).
			OnClick(func() { d.expanded = !d.expanded })
		switch {
		case toggle.Pressed():
			toggle.Background(p.Active)
		case toggle.Hovered():
			toggle.Background(p.Hover)
		}
		toggle.Children(func() {
			glyph := icons.ChevronDown
			if !d.expanded {
				glyph = icons.ChevronRight
			}
			ui.Icon(c, glyph).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(0)
			ui.Text(c, label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			if task.item.NeedsInput != "" {
				ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			}
		})
	})
}
