package desktop

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ELY-Open-Source/CrychicUI/data"
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// taskView is the conversation open below the task's details.
type taskView uint8

const (
	taskViewNone taskView = iota
	taskViewExecution
	taskViewSource
)

// taskHistoryPreview is how many records show before the full history is
// asked for.
const taskHistoryPreview = 5

// taskDetailUI holds the details pane's drafts for the open task. Opening
// another task drops them; a failed write keeps them.
type taskDetailUI struct {
	item uint64

	editing bool
	edit    taskForm
	start   taskForm
	// startBase is the item's owner and project that start was seeded from,
	// at startRevision. An untouched start follows newer revisions; a
	// changed one is the person's draft and stays.
	startBase     taskForm
	startRevision uint64
	summary       string
	note          string
	deliver       bool // the delivery form is open
	reject        bool // the return form is open
	problem       string
	busy          bool
	attempt       int
	view          taskView // the conversation open below the details
	history       bool     // every history record is shown
	// briefFlip inverts the brief's default disclosure: open while the task
	// is being prepared or worked, folded once a delivery leads the pane.
	briefFlip bool
	// startChange opens the owner and project choices of a start whose
	// destination is already complete.
	startChange bool
	// stopAsk confirms a stop for the snapshot in stopTask, the one that
	// offered it; a later projection never retargets the confirmation.
	stopAsk  bool
	stopTask boardTask
}

func (d *taskDetailUI) bind(item service.Item) {
	if d.item == item.ID {
		d.follow(item)
		return
	}
	*d = taskDetailUI{item: item.ID, attempt: d.attempt + 1}
	d.seedStart(item)
}

func (d *taskDetailUI) seedStart(item service.Item) {
	d.start = taskFormOf(item)
	d.startBase, d.startRevision = d.start, item.Revision
}

// follow moves an untouched start draft to a newer revision, as after the
// owner or project was saved through Edit. A changed draft, or one whose
// write is in flight, keeps its choices; the Node reports a stale start as a
// conflict.
func (d *taskDetailUI) follow(item service.Item) {
	if item.Revision == d.startRevision || d.busy {
		return
	}
	if d.start.Owner != d.startBase.Owner || d.start.Project != d.startBase.Project {
		return
	}
	d.seedStart(item)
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

// renderTaskPane is the board's details pane: the task first, then the
// conversation opened from its people. The execution or the source
// discussion opens below the details, one at a time; only the execution
// keeps its composer.
func (p *workbench) renderTaskPane(c *ui.Context, task boardTask) {
	m := metricsOf(c)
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
	open := d.view != taskViewNone
	ui.Column(c.Key("task-pane")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		info := ui.Scroll(c.Key("info")).Focusable().Label(i18n.T(c, "assistant_task_details")).FillWidth().Grow(1).Basis(0).MinHeight(0)
		if open {
			// The details stay readable above an open conversation.
			info.Grow(2).MinHeight(c.Theme().Space(24))
		}
		info.Children(func() {
			ui.Column(c.Key("body")).FillWidth().Padding(m.inset).Gap(m.section).Children(func() {
				renderTaskInfo(c, state, task, s, a, pane)
			})
		})
		if open {
			renderTaskConversationBar(c, d, task, links)
			ui.Column(c.Key("conversation")).FillWidth().Grow(3).Basis(0).MinHeight(0).Children(func() {
				if d.view == taskViewSource {
					p.renderTaskSource(c, task)
				} else {
					p.renderTaskConversation(c, task)
				}
			})
		}
	})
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

// taskLinks are the task's conversations that can be opened here.
type taskLinks struct {
	execution, source bool
}

func taskLinksOf(task boardTask, mountable bool) taskLinks {
	source := task.facts.SourceSession
	return taskLinks{
		execution: mountable && task.session != (protocol.SessionID{}),
		source:    mountable && source != (protocol.SessionID{}) && source != task.session,
	}
}

// paneState is what the details read beyond the projection: the Node's
// connection, the openable conversations and the stop action, if offered.
type paneState struct {
	connected bool
	links     taskLinks
	stop      func()
}

// renderTaskInfo orders the details by what needs the person: the title and
// its context, why nothing can change, the Node's question and the stage's
// next step, then who works on it with their conversations, the times, the
// brief and the history.
func renderTaskInfo(c *ui.Context, state *taskBoardUI, task boardTask, s screen, a taskActions, pane paneState) {
	d := &state.detail
	item := task.item
	renderTaskLead(c, item, s)
	renderTaskBoundary(c, s, pane.connected)
	if item.NeedsInput != "" {
		renderTaskNeedsInput(c, d, item.NeedsInput, pane.links.execution)
	}
	renderTaskStage(c, state, item, s, a)
	renderTaskPeople(c, d, task, s, pane)
	renderTaskTimes(c, task)
	if d.editing {
		renderTaskEdit(c, state, item, s, a)
	} else {
		renderTaskBrief(c, d, item, s)
	}
	renderTaskHistory(c, d, item, s)
}

// renderTaskLead is the full title, wrapped and selectable, over one line of
// context: the stage, the project and the execution's run state.
func renderTaskLead(c *ui.Context, item service.Item, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("lead")).FillWidth().Gap(m.tight).Children(func() {
		ui.Text(c.Key("title"), item.Title).FillWidth().FontSize(m.title).FontWeight(600).TextColor(p.Foreground).Selectable()
		ui.Row(c.Key("context")).FillWidth().Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("stage")).Gap(m.tight).AlignItems(ui.Center).Shrink(0).Children(func() {
				statusMark(c, item.Status)
				ui.Text(c, statusLabel(c, item.Status)).FontSize(m.caption).TextColor(p.Foreground).SingleLine()
			})
			ui.Text(c.Key("project"), itemProjectName(c, s, item.Project)).FontSize(m.caption).TextColor(p.MutedForeground).
				SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if state := taskVisibleWorkState(s.CardMeta[item.ID].WorkState); state != cardWorkNone {
				renderCardWorkState(c.Key("run"), state)
			}
		})
	})
}

// renderTaskBoundary says once why the task cannot change: the Node is
// disconnected, or the board is otherwise read only.
func renderTaskBoundary(c *ui.Context, s screen, connected bool) {
	if !s.ReadOnly && connected {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	text := i18n.T(c, "assistant_read_only")
	if !connected {
		text = i18n.T(c, "assistant_task_offline")
	}
	ui.Row(c.Key("boundary")).Role(ui.RoleStatus).Label(text).FillWidth().Gap(m.item).AlignItems(ui.Center).
		Padding(m.tight, m.cardInset).Radius(p.Radius).Background(p.Muted).Children(func() {
		ui.Box(c.Key("dot")).Size(m.dot*0.75, m.dot*0.75).Radius(m.dot).Background(p.MutedForeground).Shrink(0)
		ui.Text(c.Key("text"), text).FontSize(m.caption).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(0)
	})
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
			if conversation && d.view != taskViewExecution {
				kit.Secondary(c.Key("reply"), i18n.T(c, "assistant_task_reply")).Shrink(0).OnClick(func() { d.view = taskViewExecution })
			}
		})
		ui.Text(c.Key("question"), question).FillWidth().FontSize(m.title).TextColor(p.Foreground).Selectable()
	})
}

// taskFact is one row of an aligned label column.
func taskFact(c *ui.Context, key, label string, value func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("label"), label).Width(c.Theme().Space(22)).Shrink(0).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
		ui.Row(c.Key("value")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(value)
	})
}

func taskFactText(c *ui.Context, key, value string, ink ui.Color) {
	ui.Text(c.Key(key), value).FontSize(metricsOf(c).title).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
}

// renderTaskPeople is who answers for the task and who runs it, each beside
// the conversation that belongs to them. The executor appears only when the
// workbench established it; an unknown executor is never taken for the
// owner. A legacy card's discussion is its linked conversation, not an
// execution, and is offered once.
func renderTaskPeople(c *ui.Context, d *taskDetailUI, task boardTask, s screen, pane paneState) {
	p, m := theme.Of(c), metricsOf(c)
	item, facts, links := task.item, task.facts, pane.links
	person := func(key string) {
		if row, ok := taskOwnerRow(s, key); ok {
			renderAvatarAt(c, row, m.cardAvatar)
		}
		ink := p.Foreground
		if key == "" {
			ink = p.MutedForeground
		}
		taskFactText(c, "name", taskOwnerName(c, s, key), ink)
	}
	open := func(view taskView, label string) {
		selected := d.view == view
		text := i18n.T(c, "assistant_task_open")
		b := kit.Ghost(c.Key("open"), label, selected).Height(m.control).PaddingX(m.item).Shrink(0)
		b.Expanded(selected).Children(func() { ui.Text(c, text).FontSize(m.caption).SingleLine() }).OnClick(func() {
			if d.view == view {
				d.view = taskViewNone
			} else {
				d.view = view
			}
		})
	}
	conversation := func(key, label, name string, view taskView) {
		if name == "" {
			name = label
		}
		taskFact(c, key, label, func() {
			ui.Icon(c, icons.Inbox).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(0)
			taskFactText(c, "name", name, p.Foreground)
			open(view, label)
		})
	}
	execution := taskHasExecution(item)
	// Stop sits beside the execution it stops; without an openable execution
	// it keeps a row of its own.
	stopBeside := pane.stop != nil && links.execution && execution
	ui.Column(c.Key("people")).Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_people")).FillWidth().Gap(m.hair).Children(func() {
		taskFact(c, "owner", i18n.T(c, "assistant_task_owner"), func() { person(item.Owner) })
		if facts.Executor != "" {
			taskFact(c, "executor", i18n.T(c, "assistant_task_runner"), func() {
				person(facts.Executor)
				if facts.Executor == item.Owner {
					ui.Text(c.Key("same"), i18n.T(c, "assistant_task_runner_owner")).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
				}
			})
		}
		switch {
		case links.execution && execution:
			label := i18n.T(c, "assistant_task_execution")
			name := facts.ExecutionName
			if name == "" {
				name = label
			}
			taskFact(c, "execution", label, func() {
				ui.Icon(c, icons.Terminal).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(0)
				taskFactText(c, "name", name, p.Foreground)
				if stopBeside {
					renderTaskStop(c, s, pane.stop)
				}
				open(taskViewExecution, label)
			})
		case links.execution:
			// A legacy card's discussion is linked, not an independent
			// execution, and its source row is suppressed by taskLinksOf.
			name := facts.ExecutionName
			if task.session == facts.SourceSession {
				name = facts.SourceName
			}
			conversation("linked", i18n.T(c, "assistant_task_linked"), name, taskViewExecution)
		case item.Session != (protocol.SessionID{}) || item.Assignment != (protocol.SessionID{}):
			// A recorded conversation this window cannot open now.
			taskFact(c, "unavailable", i18n.T(c, "assistant_task_conversation"), func() {
				taskFactText(c, "name", i18n.T(c, "assistant_unavailable"), p.Description())
			})
		}
		if links.source {
			conversation("source", i18n.T(c, "assistant_task_source"), facts.SourceName, taskViewSource)
		}
		if pane.stop != nil && !stopBeside {
			ui.Row(c.Key("run-actions")).FillWidth().Justify(ui.End).Children(func() { renderTaskStop(c, s, pane.stop) })
		}
	})
}

// renderTaskTimes are the recorded times. A time that was not recorded is
// left out rather than estimated.
func renderTaskTimes(c *ui.Context, task boardTask) {
	p, m := theme.Of(c), metricsOf(c)
	item, facts := task.item, task.facts
	at := func(key, label string, ms int64) {
		if ms <= 0 {
			return
		}
		taskFact(c, key, label, func() {
			stamp := time.UnixMilli(ms).Local()
			value := ui.Text(c.Key("at"), stamp.Format(i18n.T(c, "assistant_card_date"))).FontSize(m.title).TextColor(p.Foreground).SingleLine()
			kit.Tooltip(c, value, stamp.Format("2006-01-02 15:04:05 MST -07:00"))
		})
	}
	if item.CreatedAt <= 0 && facts.StartedAt <= 0 && facts.FinishedAt <= 0 && item.UpdatedAt <= 0 {
		return
	}
	ui.Column(c.Key("times")).Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_times")).FillWidth().Gap(m.hair).Children(func() {
		at("created", i18n.T(c, "assistant_task_created_at"), item.CreatedAt)
		at("started", i18n.T(c, "assistant_task_started_at"), facts.StartedAt)
		at("finished", i18n.T(c, "assistant_task_finished_at"), facts.FinishedAt)
		if item.UpdatedAt != item.CreatedAt {
			at("updated", i18n.T(c, "assistant_task_updated_at"), item.UpdatedAt)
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

// renderTaskBrief folds the description and acceptance criteria under one
// disclosure. It is open while the task is prepared or worked and folded once
// a delivery leads the pane; without either text, one line says so beside
// Edit.
func renderTaskBrief(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	edit := func() {
		b := kit.Secondary(c.Key("edit"), i18n.T(c, "assistant_task_edit")).Disabled(!s.CanWrite || d.busy).Shrink(0)
		b.OnClick(func() { d.editing, d.edit, d.problem = true, taskFormOf(item), "" })
	}
	description := strings.TrimSpace(item.Description) != ""
	acceptance := strings.TrimSpace(item.AcceptanceCriteria) != ""
	if !description && !acceptance {
		ui.Row(c.Key("brief-empty")).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("text"), i18n.T(c, "assistant_task_brief_empty")).FontSize(m.caption).TextColor(p.Description()).
				Grow(1).Shrink(1).MinWidth(0)
			edit()
		})
		return
	}
	open := (item.Status == service.Todo || item.Status == service.InProgress) != d.briefFlip
	label := i18n.T(c, "assistant_task_brief")
	ui.Column(c.Key("brief")).Role(ui.RoleGroup).Label(label).FillWidth().Gap(m.tight).Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(m.control).Gap(m.item).AlignItems(ui.Center).Children(func() {
			toggle := ui.ButtonBase(c.Key("toggle")).Label(label).Expanded(open).Grow(1).Shrink(1).MinWidth(0).MinHeight(m.control).
				PaddingX(m.tight).Gap(m.tight).AlignItems(ui.Center).Radius(p.Radius).FocusRingColor(p.Ring).Cursor(ui.CursorPointer).
				OnClick(func() { d.briefFlip = !d.briefFlip })
			switch {
			case toggle.Pressed():
				toggle.Background(p.Active)
			case toggle.Hovered():
				toggle.Background(p.Hover)
			}
			toggle.Children(func() {
				glyph := icons.ChevronRight
				if open {
					glyph = icons.ChevronDown
				}
				ui.Icon(c, glyph).FontSize(m.caption).TextColor(p.MutedForeground).Shrink(0)
				ui.Text(c, label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			})
			edit()
		})
		if !open {
			return
		}
		ui.Column(c.Key("body")).FillWidth().Gap(m.item).PaddingX(m.tight).Children(func() {
			if description {
				taskProse(c, "description", item.Description, "")
			}
			if acceptance {
				ui.Column(c.Key("acceptance")).Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_acceptance")).FillWidth().Gap(m.hair).Children(func() {
					ui.Text(c.Key("label"), i18n.T(c, "assistant_task_acceptance")).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine()
					taskProse(c, "text", item.AcceptanceCriteria, "")
				})
			}
		})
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

// renderTaskStage offers the next step for the task's stage. A delivery
// awaiting review leads with its actions in one framed block.
func renderTaskStage(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	p, m := theme.Of(c), metricsOf(c)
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
		label := i18n.T(c, "assistant_task_delivery")
		ui.Column(c.Key("review-block")).Role(ui.RoleGroup).Label(label).FillWidth().Gap(m.item).Padding(m.cardInset).
			Radius(p.Radius).Background(p.Info.Alpha(0.08)).Border(1, p.Info.Alpha(0.35)).Children(func() {
			ui.Text(c.Key("head"), label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine()
			if strings.TrimSpace(item.Delivery) != "" {
				taskProse(c, "delivery", item.Delivery, "")
			}
			renderTaskReview(c, state, item, s, a)
		})
	case service.Done:
		if strings.TrimSpace(item.Delivery) != "" {
			taskSection(c, "result", i18n.T(c, "assistant_task_result"), nil, func() { taskProse(c, "text", item.Delivery, "") })
		}
	}
}

// renderTaskStop asks for confirmation before stopping the execution turn;
// it is offered whatever the stage, as a run can outlast a manual move.
func renderTaskStop(c *ui.Context, s screen, stop func()) {
	kit.Secondary(c.Key("stop"), i18n.T(c, "assistant_task_stop")).Disabled(!s.CanWrite).Shrink(0).OnClick(stop)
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
	d.view = taskViewExecution
	open(item)
}

// renderTaskStart is the one confirmation of a start: the chosen owner and
// project stay visible beside the action that dispatches or claims it. A
// complete destination reads as one line; its choices open on Change.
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
		if !d.startChange && d.start.Owner != "" && !noProject {
			ui.Row(c.Key("summary")).FillWidth().Gap(m.item).AlignItems(ui.Center).Wrap().Padding(m.cardInset).Radius(p.Radius).
				Border(1, p.Border).Children(func() {
				ui.Text(c.Key("target"), i18n.T(c, "assistant_task_start_summary", "owner", taskOwnerName(c, s, d.start.Owner),
					"project", taskProjectLabel(c, s, d.start.Project))).FontSize(m.caption).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(0)
				kit.Secondary(c.Key("change"), i18n.T(c, "assistant_task_start_change")).Disabled(locked).Shrink(0).
					OnClick(func() { d.startChange = true })
				kit.PrimaryBusy(c.Key("start"), taskStartLabel(c, d.start.Owner), blocked, d.busy).Shrink(0).OnClick(start)
			})
			return
		}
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

// taskProjectLabel names a project picker key.
func taskProjectLabel(c *ui.Context, s screen, key string) string {
	for _, row := range s.Projects {
		if key != "" && row.Key == key && row.Name != "" {
			return row.Name
		}
	}
	return i18n.T(c, "assistant_no_project")
}

// renderTaskDeliver submits the delivery summary. The form opens on request,
// so the first screen stays the task; for an agent's task the action reads
// as delivering on its behalf.
func renderTaskDeliver(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	m := metricsOf(c)
	d := &state.detail
	own := item.Owner == taskOwnerHuman || item.Owner == ""
	if !d.deliver {
		ui.Row(c.Key("deliver-open")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
			label := i18n.T(c, "assistant_task_deliver_for")
			if own {
				label = i18n.T(c, "assistant_task_deliver")
			}
			kit.Secondary(c.Key("open"), label).Disabled(!s.CanWrite).OnClick(func() { d.deliver, d.problem = true, "" })
		})
		return
	}
	locked := d.busy || !s.CanWrite || a.DeliverTask == nil
	cancel := func() {
		if !d.busy {
			d.deliver, d.problem = false, ""
		}
	}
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
		form.OnShortcut(0, ui.KeyEscape, cancel)
		form.Children(func() {
			taskTextArea(c, "summary", &d.summary, i18n.T(c, "assistant_task_delivery"), i18n.T(c, "assistant_task_summary_placeholder"), d.busy)
			if d.problem != "" {
				taskMessage(c, "problem", i18n.T(c, d.problem))
			}
			ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).OnClick(cancel)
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

// renderTaskHistory lays the task's records on CrychicUI's timeline, newest
// first, with earlier deliveries and review notes in full. A record without
// a time keeps its place and reads as not recorded. Only the latest records
// are built until the full history is asked for.
func renderTaskHistory(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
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
			if a.Revision > b.Revision {
				return -1
			}
			return 1
		case a.At != b.At:
			if a.At > b.At {
				return -1
			}
			return 1
		}
		return 0
	})
	shown := records
	if !d.history && len(shown) > taskHistoryPreview {
		shown = shown[:taskHistoryPreview]
	}
	label := i18n.T(c, "assistant_task_history")
	moments := taskMoments(c, shown, s)
	var more func()
	if len(records) > taskHistoryPreview {
		more = func() {
			text := i18n.T(c, "assistant_task_history_all", "count", strconv.Itoa(len(records)))
			if d.history {
				text = i18n.T(c, "assistant_task_history_less")
			}
			kit.Secondary(c.Key("more"), text).Shrink(0).OnClick(func() { d.history = !d.history })
		}
	}
	taskSection(c, "history", label, more, func() {
		ui.Column(c.Key("timeline")).FillWidth().Children(func() { data.TimelineList(c, label, moments) })
	})
}

// taskMoments are the records as timeline rows. TimelineList requires a date
// and a title on every row, so an untimed record says it was not recorded
// and an unnamed one reads as an update; none is dropped.
func taskMoments(c *ui.Context, records []service.TaskRecord, s screen) []data.Moment {
	moments := make([]data.Moment, 0, len(records))
	unrecorded := i18n.T(c, "assistant_task_time_unrecorded")
	for _, r := range records {
		date := unrecorded
		if r.At > 0 {
			date = time.UnixMilli(r.At).Local().Format(i18n.T(c, "assistant_card_date"))
		}
		title := taskRecordTitle(c, r, s)
		if strings.TrimSpace(title) == "" {
			title = i18n.T(c, "assistant_task_record_updated")
		}
		moments = append(moments, data.Moment{Date: date, Title: title, Text: r.Text})
	}
	return moments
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

// renderTaskConversationBar heads an open conversation: it switches between
// the execution and the source when both exist, and folds the conversation.
// Switching or folding unmounts the previous conversation's element, which
// releases its mount; the session keeps running and keeps its draft.
func renderTaskConversationBar(c *ui.Context, d *taskDetailUI, task boardTask, links taskLinks) {
	p, m := theme.Of(c), metricsOf(c)
	execution := i18n.T(c, "assistant_task_execution")
	if !taskHasExecution(task.item) {
		execution = i18n.T(c, "assistant_task_linked")
	}
	source := i18n.T(c, "assistant_task_source")
	bar := ui.Row(c.Key("conversation-bar")).FillWidth().Shrink(0).MinHeight(m.control).Padding(m.tight, m.inset).Gap(m.tight).
		AlignItems(ui.Center).BorderColor(p.Separator()).BorderWidth(1, 0, 0, 0)
	bar.OnShortcut(0, ui.KeyEscape, func() { d.view = taskViewNone })
	bar.Children(func() {
		tab := func(key string, view taskView, label string) {
			b := kit.Ghost(c.Key(key), label, d.view == view).Height(m.control).PaddingX(m.item).Shrink(1).MinWidth(0)
			b.Children(func() { ui.Text(c, label).FontSize(m.caption).SingleLine().Ellipsis("…").MinWidth(0) })
			b.OnClick(func() { d.view = view })
		}
		if links.execution && links.source {
			tab("execution", taskViewExecution, execution)
			tab("source", taskViewSource, source)
		} else {
			label := execution
			if d.view == taskViewSource {
				label = source
			}
			ui.Text(c.Key("title"), label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
		if d.view == taskViewSource {
			ui.Text(c.Key("read-only"), i18n.T(c, "assistant_task_source_read_only")).FontSize(m.caption).TextColor(p.MutedForeground).
				SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
		if task.item.NeedsInput != "" && d.view != taskViewExecution {
			ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
		}
		ui.Box(c.Key("space")).Grow(1)
		fold := kit.IconButton(c.Key("fold"), icons.ChevronDown, i18n.T(c, "assistant_task_fold"), m.control, false).Shrink(0)
		fold.OnClick(func() { d.view = taskViewNone })
	})
}
