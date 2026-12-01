package desktop

import (
	"slices"
	"strconv"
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

// taskView is the conversation that takes the task modal's left column in
// place of the details.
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
	node protocol.NodeID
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
	view          taskView // the conversation open in place of the details
	history       bool     // every history record is shown
	// back is the control that opened view, one of the taskTrigger keys, or
	// empty when it was opened from outside the modal. backFocus asks that
	// control, or the details when it is gone, for the focus once Back
	// brought the details again.
	back      string
	backFocus bool
	// focused is set once the modal placed the first focus for this task.
	focused bool
	// editFocus moves the focus on the next frame: to the title field when
	// an edit opens, back to Edit when it closes.
	editFocus bool
	// criterionFocus is the criterion field to focus on the next frame, -1
	// for none: the one Add or Enter just made.
	criterionFocus int
	// stopAsk confirms a stop for the snapshot in stopTask, the one that
	// offered it; a later projection never retargets the confirmation.
	stopAsk    bool
	stopTask   boardTask
	cancelAsk  bool
	cancelTask boardTask
}

func (d *taskDetailUI) bind(item service.Item) {
	if d.node == item.Node && d.item == item.ID {
		d.follow(item)
		return
	}
	*d = taskDetailUI{node: item.Node, item: item.ID, attempt: d.attempt + 1}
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
	if item.Status != service.InReview && !(item.Status == service.Done && item.PendingDelivery != "") {
		d.reject = false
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

// The controls that open a conversation in the left column, by element key.
const (
	taskTriggerReply     = "reply"
	taskTriggerSource    = "source"
	taskTriggerExecution = "execution"
	taskTriggerLinked    = "linked"
)

// openView opens a conversation in the left column from the control from.
func (d *taskDetailUI) openView(view taskView, from string) {
	d.view, d.back, d.backFocus = view, from, false
}

// closeView brings the details back and returns the focus to the control
// that opened the conversation.
func (d *taskDetailUI) closeView() {
	if d.view == taskViewNone {
		return
	}
	d.view, d.backFocus = taskViewNone, true
}

// takeBackFocus reports whether the control key gets the focus back now.
func (d *taskDetailUI) takeBackFocus(key string) bool {
	if !d.backFocus || d.view != taskViewNone || d.back != key {
		return false
	}
	d.backFocus, d.back = false, ""
	return true
}

// taskConversationName is the open conversation's own title, as the side
// column's buttons name it; label stands in for an untitled one. A legacy
// card's linked execution is its source discussion.
func taskConversationName(task boardTask, view taskView, label string) string {
	facts := task.facts
	name := facts.ExecutionName
	switch {
	case view == taskViewSource:
		name = facts.SourceName
	case !taskHasExecution(task.item) && task.session == facts.SourceSession:
		name = facts.SourceName
	}
	if name == "" {
		return label
	}
	return name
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
// connection, the openable conversations and the stop/cancel actions, if offered.
type paneState struct {
	connected bool
	links     taskLinks
	stop      func()
	cancel    func()
}

// taskStamp formats a recorded time. Within the day of ref it reads as the
// time alone, so neighbouring times do not repeat their date.
func taskStamp(c *ui.Context, ms, ref int64) string {
	at := time.UnixMilli(ms).Local()
	if ref > 0 {
		y, mo, d := at.Date()
		ry, rmo, rd := time.UnixMilli(ref).Local().Date()
		if y == ry && mo == rmo && d == rd {
			return at.Format("15:04")
		}
	}
	return at.Format(i18n.T(c, "assistant_card_date"))
}

func taskFullStamp(ms int64) string {
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05 MST -07:00")
}

// taskStageTone is the stage's status color, as on the board's marks.
func taskStageTone(p *theme.Palette, status service.Status) ui.Color {
	switch status {
	case service.InProgress:
		return p.Warning
	case service.InReview:
		return p.Info
	case service.Done:
		return p.Success
	}
	return p.MutedForeground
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
		ui.Text(c.Key("text"), text).FontSize(m.title).TextColor(p.MutedForeground).Grow(1).Shrink(1).MinWidth(0)
	})
}

// renderTaskSituation is the one card of what the task needs now, present in
// every stage: the Node's question, the stage's progress, delivery or start,
// this turn's run state and times, and the actions that answer them. Urgent
// waiting/pending states take a soft semantic tint; routine stages sit on a
// calm neutral card with a crisp colored status dot in the header.
func renderTaskSituation(c *ui.Context, state *taskBoardUI, task boardTask, s screen, a taskActions, pane paneState) {
	p, m := theme.Of(c), metricsOf(c)
	item := task.item
	tone := taskStageTone(p, item.Status)
	approval := s.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval
	lateDelivery := item.Status == service.Done && item.PendingDelivery != ""
	urgent := item.NeedsInput != "" || item.PendingStart != "" || approval || lateDelivery
	if urgent {
		tone = p.Warning
	}
	label := taskSituationLabel(c, task, s)
	fill, border, titleInk := subtleSurfaceFill(p), p.Border, p.Foreground
	if urgent {
		fill, border, titleInk = p.Muted, p.Border, tone
	}
	dot := m.dot * 0.875
	ui.Column(c.Key("situation")).Role(ui.RoleGroup).Label(label).FillWidth().Shrink(0).
		Padding(m.cardInset, m.inset).Gap(m.item+m.hair).Radius(p.RadiusLg-2).
		Background(fill).Border(1, border).Children(func() {
		ui.Row(c.Key("head")).FillWidth().Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("dot")).Size(dot, dot).Radius(dot / 2).Background(tone).Shrink(0)
			ui.Text(c.Key("title"), label).FontSize(m.title).TextColor(titleInk).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if item.NeedsInput != "" && task.facts.Executor != "" {
				kit.Badge(c.Key("from"), taskOwnerName(c, s, task.facts.Executor), kit.Neutral).Shrink(0)
			}
			ui.Box(c.Key("space")).Grow(1)
			if run := taskVisibleWorkState(s.CardMeta[item.ID].WorkState); run != cardWorkNone {
				renderCardWorkState(c.Key("run"), run)
			}
			renderTaskTurnTime(c, task.facts)
		})
		if item.NeedsInput != "" {
			renderTaskQuestion(c, item.NeedsInput, s)
		} else if approval {
			taskProse(c, "approval-hint", i18n.T(c, "assistant_task_approval_hint"), "", s)
		}
		renderTaskStage(c, state, task, s, a, pane)
	})
}

// taskSituationLabel names the situation card by the stage's next step.
func taskSituationLabel(c *ui.Context, task boardTask, s screen) string {
	item := task.item
	switch {
	case item.NeedsInput != "":
		return i18n.T(c, "assistant_task_waiting_reply")
	case s.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval:
		return i18n.T(c, "assistant_activity_approval")
	case item.Status == service.Done && item.PendingDelivery != "":
		return i18n.T(c, "assistant_task_late_delivery")
	case item.PendingStart != "":
		return i18n.T(c, "assistant_task_start_pending")
	case item.Status == service.Todo || taskStartable(item):
		return i18n.T(c, "assistant_task_start_heading")
	}
	switch item.Status {
	case service.InProgress:
		return i18n.T(c, "assistant_task_progress")
	case service.InReview:
		return i18n.T(c, "assistant_task_delivery")
	case service.Done:
		return i18n.T(c, "assistant_task_result")
	}
	return statusLabel(c, item.Status)
}

// renderTaskTurnTime is when the execution's current turn ran. The end of a
// turn on its start day reads as the time alone.
func renderTaskTurnTime(c *ui.Context, facts taskPaneFacts) {
	p, m := theme.Of(c), metricsOf(c)
	var text, tip string
	switch {
	case facts.StartedAt > 0 && facts.FinishedAt > 0:
		text = i18n.T(c, "assistant_task_turn_span", "start", taskStamp(c, facts.StartedAt, 0),
			"end", taskStamp(c, facts.FinishedAt, facts.StartedAt))
		tip = taskFullStamp(facts.StartedAt) + " – " + taskFullStamp(facts.FinishedAt)
	case facts.StartedAt > 0:
		text, tip = i18n.T(c, "assistant_task_turn_since", "start", taskStamp(c, facts.StartedAt, 0)), taskFullStamp(facts.StartedAt)
	case facts.FinishedAt > 0:
		text, tip = i18n.T(c, "assistant_task_turn_ended", "end", taskStamp(c, facts.FinishedAt, 0)), taskFullStamp(facts.FinishedAt)
	default:
		return
	}
	value := ui.Text(c.Key("turn"), text).FontSize(m.title).TextColor(p.Description()).SingleLine().Shrink(0)
	kit.Tooltip(c, value, tip)
}

// renderTaskQuestion is the Node's question; replying happens in the task
// conversation, offered as the situation's primary action. The situation's
// title already says who waits for the reply, so the question has no head.
func renderTaskQuestion(c *ui.Context, question string, s screen) {
	p := theme.Of(c)
	label := i18n.T(c, "assistant_activity_input")
	ui.Column(c.Key("needs-input")).Role(ui.RoleAlert).Label(label).Description(question).FillWidth().Shrink(0).Children(func() {
		collapsibleTaskText(c, "question", question, p.Foreground, 1.55, s)
	})
}

// taskFact is a row of the task modal's side column: its key in compact
// inspector type and muted ink, then the value. Its m.item inset matches the
// column's headings and conversation buttons.
func taskFact(c *ui.Context, key, label string, value func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().MinHeight(c.Theme().Space(7)).PaddingX(m.item).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c.Key("label"), label).Width(c.Theme().Space(16)).Shrink(0).FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
		ui.Row(c.Key("value")).Grow(1).Shrink(1).MinWidth(0).Gap(m.tight + m.hair).AlignItems(ui.Center).Children(value)
	})
}

func taskFactText(c *ui.Context, key, value string, ink ui.Color) {
	ui.Text(c.Key(key), value).FontSize(metricsOf(c).title).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
}

// taskVisibleWorkState hides the finished-turn state: a turn ending is no
// standing condition of the task, and the stage already says what follows.
func taskVisibleWorkState(state cardWorkState) cardWorkState {
	if state == cardWorkTurnFinished {
		return cardWorkNone
	}
	return state
}

const taskTextFoldLines = 3

// textExceedsLines estimates whether text wraps past maxLines in the task
// detail body column (~56 half-width units per line; CJK/non-ASCII counts as 2).
func textExceedsLines(text string, maxLines int) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || maxLines <= 0 {
		return false
	}
	const unitsPerLine = 56
	lines := 0
	for _, para := range strings.Split(trimmed, "\n") {
		units := 0
		for _, r := range para {
			if r > 0x7f {
				units += 2
			} else {
				units++
			}
		}
		if units == 0 {
			lines++
		} else {
			lines += (units + unitsPerLine - 1) / unitsPerLine
		}
		if lines > maxLines {
			return true
		}
	}
	return false
}

func hasInlineMarkdownLink(text string) bool {
	if !strings.Contains(text, "](") {
		return false
	}
	lower := strings.ToLower(text)
	for _, prefix := range []string{"](sailry-", "](http://", "](https://"} {
		if strings.Contains(lower, prefix) {
			return true
		}
	}
	return false
}

func collapsibleTaskText(c *ui.Context, key, text string, color ui.Color, lineHeight float32, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	canFold := textExceedsLines(text, taskTextFoldLines)
	renderLinks := hasInlineMarkdownLink(text)
	if !canFold && !renderLinks {
		ui.Text(c.Key(key), text).FillWidth().FontSize(m.title).LineHeight(lineHeight).TextColor(color).Selectable()
		return
	}
	col := ui.Column(c.Key(key)).FillWidth().Gap(m.tight).AlignItems(ui.Start)
	expanded := ui.Local(col, "expanded", func() bool { return false })
	col.Children(func() {
		if renderLinks {
			onLink := func(dest string) {
				lower := strings.ToLower(strings.TrimSpace(dest))
				if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
					if ui.SafeToOpen(dest) {
						c.OpenURL(dest)
					}
					return
				}
				if s.OpenLink != nil {
					s.OpenLink(dest)
				}
			}
			var decorate func(dest string) (*ui.SVG, ui.Color, string, bool)
			if s.DecorateLink != nil {
				decorate = func(dest string) (*ui.SVG, ui.Color, string, bool) {
					return s.DecorateLink(c, dest)
				}
			}
			props := kit.MarkdownProps{Variant: kit.MarkdownDocument, OnLink: onLink, DecorateLink: decorate}
			if canFold && !*expanded {
				maxH := m.title*lineHeight*float32(taskTextFoldLines) + 4
				ui.Box(c.Key("clip")).FillWidth().MaxHeight(maxH).Clip().Children(func() {
					kit.Markdown(c.Key("md"), text, props).FillWidth().MinWidth(0)
				})
			} else {
				kit.Markdown(c.Key("md"), text, props).FillWidth().MinWidth(0)
			}
		} else {
			t := ui.Text(c.Key("body"), text).FillWidth().FontSize(m.title).LineHeight(lineHeight).TextColor(color).Selectable()
			if !*expanded {
				t.MaxLines(taskTextFoldLines).Ellipsis("…")
			}
		}
		if canFold {
			// A quiet text toggle in the muted ink, brighter on hover, with
			// its chevron pointing where the text goes: no fill, no accent.
			label, chevron := i18n.T(c, "assistant_text_expand"), icons.ChevronDown
			if *expanded {
				label, chevron = i18n.T(c, "assistant_text_collapse"), icons.ChevronUp
			}
			b := ui.ButtonBase(c.Key("toggle")).Label(label).Height(m.control - m.tight).Gap(4).Shrink(0).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).TextColor(p.MutedForeground)
			if b.Hovered() {
				b.TextColor(p.Foreground)
			}
			b.OnClick(func() { *expanded = !*expanded }).Children(func() {
				ui.Text(c, label).FontSize(m.title).SingleLine()
				ui.Icon(c, chevron).FontSize(14)
			})
		}
	})
}

func taskProse(c *ui.Context, key, text, empty string, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	if strings.TrimSpace(text) == "" {
		ui.Text(c.Key(key), empty).FontSize(m.title).TextColor(p.Description())
		return
	}
	collapsibleTaskText(c, key, text, p.Foreground, 1.58, s)
}

// taskEditor is an open edit of the task, made in place: the title,
// description and acceptance criteria become fields where they are read, the
// owner and an open project become pickers in their rows of the side column,
// and the description heading's Edit icon becomes the edit's one Cancel and
// Save. The project changes only before any execution exists; a new owner
// never restarts admitted work. A failed save keeps the draft in
// taskDetailUI.edit.
type taskEditor struct {
	save, cancel func()
	locked       bool // a write is in flight or the board cannot write
	project      bool // the project can still change
}

// taskEditorOf is the open edit, or nil while the task is only read.
func taskEditorOf(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) *taskEditor {
	d := &state.detail
	if !d.editing {
		return nil
	}
	e := &taskEditor{locked: d.busy || !s.CanWrite, project: taskProjectEditable(item)}
	e.cancel = func() {
		if !d.busy {
			d.editing, d.problem, d.editFocus = false, "", true
		}
	}
	e.save = func() {
		form := d.edit
		form.Title = strings.TrimSpace(form.Title)
		if form.Title == "" {
			d.problem = "assistant_task_title_required"
			return
		}
		// Description edit only modifies title, description, and acceptance
		// criteria; project and owner stay governed by the right sidebar.
		form.Project = taskProjectKey(item)
		form.Owner = item.Owner
		if a.EditTask == nil || e.locked {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_saved"), func(done func(error)) { a.EditTask(item, form, done) },
			func() { d.editing, d.editFocus = false, true })
	}
	return e
}

// renderTaskEditTitle is the title field in the title's place, in the
// title's type, with the required-title message under it. Enter saves.
func renderTaskEditTitle(c *ui.Context, d *taskDetailUI, e *taskEditor) {
	m := metricsOf(c)
	label := i18n.T(c, "assistant_task_title")
	field := ui.TextInput(c.Key("title-input"), &d.edit.Title).Label(label).FillWidth().Shrink(0).FontSize(m.title).
		Disabled(d.busy).OnSubmit(e.save).OnChange(func() {
		if d.problem == "assistant_task_title_required" {
			d.problem = ""
		}
	})
	if d.editFocus {
		d.editFocus = false
		field.Focus()
	}
	if d.problem != "" {
		taskMessage(c, "problem", i18n.T(c, d.problem))
	}
}

// taskEditMaxLines is how far a brief field grows with its text before it
// scrolls its own lines, so the caret stays in view while typing.
const taskEditMaxLines = 20

// taskEditIcon is the pencil of the description heading's Edit action; the
// SDK's icon set has no edit glyph.
var taskEditIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20l1-4.2L15.8 5a2 2 0 0 1 2.8 0l.4.4a2 2 0 0 1 0 2.8L8.2 19 4 20Z"/><path d="M14 6.8l3.2 3.2"/></svg>`))

// renderTaskEditText is a brief passage's field in the passage's place, in
// the passage's type. It is as tall as its wrapped text, two lines at least,
// rather than the text area's default box.
func renderTaskEditText(c *ui.Context, d *taskDetailUI, value *string, label string) {
	ui.TextArea(c.Key("input"), value).Label(label).Placeholder(i18n.T(c, "assistant_task_optional")).FillWidth().Shrink(0).
		FontSize(metricsOf(c).title).MinHeight(0).Lines(2, taskEditMaxLines).Disabled(d.busy)
}

// renderTaskEditCriteria edits the acceptance criteria as the checklist they
// are: one single-line field a criterion beside its box, each removable,
// then Add. Enter in a field adds the next criterion after it. Empty fields
// are dropped on save.
func renderTaskEditCriteria(c *ui.Context, d *taskDetailUI, criteria *[]string, label string) {
	p, m := theme.Of(c), metricsOf(c)
	add := func(at int) {
		*criteria = slices.Insert(*criteria, at, "")
		d.criterionFocus = at
	}
	ui.Column(c.Key("criteria")).Role(ui.RoleList).Label(label).FillWidth().Shrink(0).Gap(m.tight).Children(func() {
		for i := range *criteria {
			ui.Row(c.Key(i)).Role(ui.RoleListItem).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
				criterionBox(c)
				field := ui.TextInput(c.Key("input"), &(*criteria)[i]).Label(label).
					Placeholder(i18n.T(c, "assistant_task_acceptance_placeholder")).Grow(1).Shrink(1).MinWidth(0).
					FontSize(m.title).Disabled(d.busy).OnSubmit(func() { add(i + 1) })
				if d.criterionFocus == i {
					d.criterionFocus = -1
					field.Focus()
				}
				kit.IconButton(c.Key("remove"), icons.Trash, i18n.T(c, "assistant_task_acceptance_remove"), m.control, false).
					Disabled(d.busy).Shrink(0).OnClick(func() { *criteria = slices.Delete(*criteria, i, i+1) })
			})
		}
		b := ui.ButtonBase(c.Key("add")).Label(i18n.T(c, "assistant_task_acceptance_add")).Height(m.control).Gap(m.tight).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Disabled(d.busy).TextColor(p.MutedForeground)
		if b.Hovered() {
			b.TextColor(p.Foreground)
		}
		b.OnClick(func() { add(len(*criteria)) }).Children(func() {
			ui.Icon(c, icons.Plus).FontSize(m.mark)
			ui.Text(c, i18n.T(c, "assistant_task_acceptance_add")).FontSize(m.title).SingleLine()
		})
	})
}

// criterionBox is a criterion's mark: an empty square, as a checklist's box
// before anything is checked.
func criterionBox(c *ui.Context) {
	p := theme.Of(c)
	ui.Box(c.Key("box")).Size(14, 14).Shrink(0).Radius(4).Border(1.5, p.Input)
}

// renderTaskCriteria lists the criteria as a checklist, each on its line.
func renderTaskCriteria(c *ui.Context, criteria []string, label string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("criteria")).Role(ui.RoleList).Label(label).FillWidth().Shrink(0).Gap(m.item).Children(func() {
		for i, criterion := range criteria {
			ui.Row(c.Key(i)).Role(ui.RoleListItem).FillWidth().Gap(m.item + m.tight).AlignItems(ui.Start).Children(func() {
				// The box sits on the first line's middle.
				ui.Box(c.Key("mark")).Padding(4, 0, 0, 0).Shrink(0).Children(func() { criterionBox(c) })
				ui.Text(c.Key("text"), criterion).Grow(1).Shrink(1).MinWidth(0).FontSize(m.title).LineHeight(1.55).
					TextColor(p.Foreground).Selectable()
			})
		}
	})
}

// renderTaskEditOpen is Edit in the description heading's action place.
func renderTaskEditOpen(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
	m := metricsOf(c)
	b := kit.IconButton(c.Key("edit"), taskEditIcon, i18n.T(c, "assistant_task_edit"), m.control, false).
		Disabled(!s.CanWrite || d.busy).Shrink(0)
	b.OnClick(func() {
		d.editing, d.edit, d.problem, d.editFocus, d.criterionFocus = true, taskFormOf(item), "", true, -1
	})
	if d.editFocus {
		// A closed edit gives the focus back to Edit.
		d.editFocus = false
		b.Focus()
	}
}

// renderTaskEditActions are the edit's one Cancel and Save in Edit's place:
// Save takes the pencil's spot at the heading's end, Cancel stands before
// it, so the heading keeps its height and nothing below moves. A write in
// flight holds Save's place with the busy mark.
func renderTaskEditActions(c *ui.Context, d *taskDetailUI, e *taskEditor) {
	m := metricsOf(c)
	ui.Row(c.Key("edit-actions")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
		kit.IconButton(c.Key("cancel"), icons.Undo, i18n.T(c, "assistant_group_cancel"), m.control, false).
			Disabled(d.busy).Shrink(0).OnClick(e.cancel)
		save := i18n.T(c, "assistant_task_save")
		if d.busy {
			kit.BusyAction(c.Key("save"), save).Size(m.control, m.control)
			return
		}
		kit.IconButton(c.Key("save"), icons.Check, save, m.control, false).Disabled(e.locked).Shrink(0).OnClick(e.save)
	})
}

// renderTaskStage fills the situation card for the stage: the start or its
// pending check, the returned note and progress, the delivery under review
// or the accepted result, then one row of actions with any open form below
// it. While the Node waits for an answer, Reply is the only primary action.
func renderTaskStage(c *ui.Context, state *taskBoardUI, task boardTask, s screen, a taskActions, pane paneState) {
	m := metricsOf(c)
	d, item := &state.detail, task.item
	reply := item.NeedsInput != "" && pane.links.execution && d.view != taskViewExecution
	approval := !reply && s.CardMeta[item.ID].WorkState == cardWorkAwaitingApproval && pane.links.execution && d.view != taskViewExecution
	starting := item.PendingStart != "" || taskStartable(item)
	switch {
	case item.PendingStart != "":
		renderTaskPendingStart(c, state, item, s, a)
	case taskStartable(item):
		renderTaskStart(c, state, item, s, a, pane)
	case item.Status == service.Todo:
		taskProse(c, "queued", i18n.T(c, "assistant_task_dispatched"), "", s)
	}
	var more, form func() // the stage's actions, and its open form
	var overflowIncludeDeliver bool
	var overflowCancel func()
	switch item.Status {
	case service.Todo:
		if !taskStartable(item) && item.PendingStart == "" {
			overflowCancel = pane.cancel
		}
	case service.InProgress:
		canDeliver := taskCanDeliverManually(item)
		if !canDeliver {
			d.deliver = false
		}
		if item.ReviewNote != "" {
			taskNote(c, "returned", i18n.T(c, "assistant_task_review_note"), item.ReviewNote, s)
		}
		switch {
		case item.Progress != "":
			taskProse(c, "progress", item.Progress, "", s)
		case item.ReviewNote == "" && item.NeedsInput == "" && !approval && !starting:
			taskProse(c, "progress", "", i18n.T(c, "assistant_task_progress_empty"), s)
		}
		if d.deliver {
			form = func() { renderTaskDeliver(c, state, item, s, a) }
		} else if canDeliver {
			if reply || approval {
				// The reply or approval action leads; manual submission steps
				// back into More.
				overflowIncludeDeliver = true
			} else {
				more = func() { renderTaskDeliverOpen(c, d, item, s) }
			}
			overflowCancel = pane.cancel
		} else if !taskStartable(item) {
			overflowCancel = pane.cancel
		}
	case service.InReview:
		taskProse(c, "delivery", item.Delivery, i18n.T(c, "assistant_task_result_empty"), s)
		if d.reject {
			form = func() { renderTaskReturn(c, state, item, s, a) }
		} else {
			more = func() { renderTaskReview(c, state, item, s, a, reply || approval) }
			overflowCancel = pane.cancel
		}
	case service.Done:
		if item.PendingDelivery != "" {
			if reply || approval {
				taskNote(c, "pending-delivery", i18n.T(c, "assistant_task_late_delivery"), item.PendingDelivery, s)
			} else {
				taskProse(c, "pending-delivery", item.PendingDelivery, "", s)
			}
			if d.reject {
				form = func() { renderTaskReturn(c, state, item, s, a) }
			} else {
				more = func() { renderTaskReview(c, state, item, s, a, reply || approval) }
			}
		} else {
			taskProse(c, "result", item.Delivery, i18n.T(c, "assistant_task_result_empty"), s)
		}
	}
	// The primary action leads the row, as in the accepted modal; Stop and the
	// overflow menu end it, whatever the stage. Keep Shrink(0) so the situation
	// card hugs its content without leaving trailing vertical dead space.
	hasOverflow := overflowIncludeDeliver || overflowCancel != nil
	if reply || approval || more != nil || pane.stop != nil || hasOverflow {
		ui.Row(c.Key("actions")).FillWidth().Shrink(0).Padding(m.tight, 0, 0, 0).Gap(m.item).Justify(ui.Start).AlignItems(ui.Center).Children(func() {
			if reply {
				// kit.Primary is only the button's look and name; PrimaryBusy
				// draws its label.
				b := kit.PrimaryBusy(c.Key(taskTriggerReply), taskReplyLabel(c, task, s), false, false).Shrink(0).
					OnClick(func() { d.openView(taskViewExecution, taskTriggerReply) })
				if d.takeBackFocus(taskTriggerReply) || !d.focused {
					d.focused = true
					b.Focus()
				}
			} else if approval {
				b := kit.PrimaryBusy(c.Key(taskTriggerReply), i18n.T(c, "assistant_task_review_approval"), false, false).Shrink(0).
					OnClick(func() { d.openView(taskViewExecution, taskTriggerReply) })
				if d.takeBackFocus(taskTriggerReply) || !d.focused {
					d.focused = true
					b.Focus()
				}
			}
			if more != nil {
				more()
			}
			if pane.stop != nil {
				renderTaskStop(c, s, pane.stop)
			}
			if hasOverflow {
				renderTaskMore(c, d, item, s, overflowIncludeDeliver, overflowCancel)
			}
		})
	}
	if form != nil {
		form()
	}
}

// taskReplyLabel names who the reply goes to: the established executor.
// The owner does not stand in for an unknown executor; it reads as Reply.
func taskReplyLabel(c *ui.Context, task boardTask, s screen) string {
	who := task.facts.Executor
	if who == "" {
		return i18n.T(c, "assistant_task_reply")
	}
	return i18n.T(c, "assistant_task_reply_to", "name", taskOwnerName(c, s, who))
}

// renderTaskMore holds secondary task actions (submit for review when reply
// leads, cancel task).
func renderTaskMore(c *ui.Context, d *taskDetailUI, item service.Item, s screen, includeDeliver bool, cancel func()) {
	m := metricsOf(c)
	label := i18n.T(c, "assistant_task_deliver")
	kit.MenuButton(c.Key("more"), "assistant-task-more-"+itemNumber(item.ID), func(b ui.Element) {
		kit.IconLook(c, b, icons.Ellipsis, i18n.T(c, "assistant_task_more"), "", m.control, false)
	}, func(menu *kit.Menu) {
		if includeDeliver {
			if menu.Item(label + "…").Disabled(!s.CanWrite).Chosen() {
				d.deliver, d.problem = true, ""
			}
		}
		if cancel != nil {
			if menu.Item(i18n.T(c, "assistant_task_cancel")).Disabled(!s.CanWrite).Chosen() {
				cancel()
			}
		}
	})
}

// taskNote is a labelled passage inside the situation card.
func taskNote(c *ui.Context, key, label, text string, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Gap(kit.TitleGap).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
		taskProse(c, "text", text, "", s)
	})
}

// taskInsetForm is an open form of the situation card: a group under a rule,
// on the card's own tint. A paper of its own inside the card stacked a
// second frame around controls that already draw theirs.
func taskInsetForm(c *ui.Context, key, label string) ui.Element {
	p, m := theme.Of(c), metricsOf(c)
	return ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Gap(m.item).Padding(m.item, 0, 0, 0).
		BorderColor(p.Separator()).BorderWidth(1, 0, 0, 0)
}

// taskFormNote is a form's one line of guidance beside its action: muted
// for what the action will do, warning-toned and announced for what keeps
// it from running. Its status dot is the boundary notice's; the SDK's icon
// set has no info or warning glyph.
func taskFormNote(c *ui.Context, text string, blocking bool) {
	p, m := theme.Of(c), metricsOf(c)
	ink := p.MutedForeground
	if blocking {
		ink = p.Warning
	}
	row := ui.Row(c.Key("note")).Grow(1).Shrink(1).Basis(0).MinWidth(c.Theme().Space(40)).Gap(m.item).AlignItems(ui.Center)
	if blocking {
		row.Role(ui.RoleAlert).Label(text)
	}
	row.Children(func() {
		ui.Box(c.Key("dot")).Size(m.dot*0.75, m.dot*0.75).Radius(m.dot).Background(ink).Shrink(0)
		line := ui.Text(c.Key("text"), text).FontSize(m.title).TextColor(p.MutedForeground).MaxLines(3).Shrink(1).MinWidth(0)
		if blocking {
			line.TextColor(p.Foreground)
		}
	})
}

// renderTaskStop asks for confirmation before stopping the execution turn;
// it is offered whatever the stage, as a run can outlast a manual move.
func renderTaskStop(c *ui.Context, s screen, stop func()) {
	kit.Secondary(c.Key("stop"), i18n.T(c, "assistant_task_stop")).Disabled(!s.CanWrite).Shrink(0).OnClick(stop)
}

// taskHasExecution reports Node work linked to the task.
func taskHasExecution(item service.Item) bool { return item.Assignment != (protocol.SessionID{}) }

func taskAgentOwner(owner string) bool {
	return owner == service.OwnerModel || strings.HasPrefix(owner, "team:") || strings.HasPrefix(owner, "role:")
}

// taskCanDeliverManually reports whether the user owns the task (or no owner
// is assigned) and can submit a manual delivery summary for review. Bot- and
// Group-owned tasks deliver through their own execution tools instead.
func taskCanDeliverManually(item service.Item) bool {
	return item.Owner == taskOwnerHuman || item.Owner == ""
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
	ui.Column(c.Key("pending")).FillWidth().Gap(m.item).Children(func() {
		ui.Text(c.Key("hint"), i18n.T(c, "assistant_task_start_pending_hint", "owner", taskOwnerName(c, s, item.Owner),
			"project", itemProject(c, s, item.Project).Name)).FillWidth().FontSize(m.title).TextColor(p.MutedForeground)
		ui.Row(c.Key("footer")).FillWidth().Justify(ui.End).Children(func() {
			kit.PrimaryBusy(c.Key("check"), i18n.T(c, "assistant_task_start_check"), locked, d.busy).OnClick(check)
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
	d.openView(taskViewExecution, "")
	open(item)
}

// renderTaskStart is the single start confirmation row: owner and project live
// in the right sidebar, so this card only shows readiness guidance alongside
// Cancel and Start.
func renderTaskStart(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions, pane paneState) {
	m := metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite || a.StartTask == nil
	owner := item.Owner
	project := taskProjectKey(item)
	noProject := taskAgentOwner(owner) && project == ""
	blocked := locked || owner == "" || noProject
	start := func() {
		if blocked {
			return
		}
		form := taskFormOf(item)
		d.run(c, state, i18n.T(c, "assistant_task_started"), func(done func(error)) { a.StartTask(item, form, done) }, nil)
	}
	var hint string
	blocking := false
	switch {
	case owner == "":
		hint = i18n.T(c, "assistant_task_start_needs_owner")
	case noProject:
		hint, blocking = i18n.T(c, "assistant_task_start_needs_project"), true
	case owner == taskOwnerHuman:
		hint = i18n.T(c, "assistant_task_claim_hint")
	default:
		hint = i18n.T(c, "assistant_task_start_hint", "owner", taskOwnerName(c, s, owner),
			"project", taskProjectLabel(c, s, project))
	}
	ui.Row(c.Key("start")).FillWidth().Gap(m.item).AlignItems(ui.Center).Wrap().Children(func() {
		taskFormNote(c, hint, blocking)
		ui.Row(c.Key("actions")).Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
			if pane.cancel != nil {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_task_cancel")).Disabled(d.busy || !s.CanWrite).Shrink(0).OnClick(pane.cancel)
			}
			kit.PrimaryBusy(c.Key("start"), taskStartLabel(c, owner), blocked, d.busy).Shrink(0).OnClick(start)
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

// renderTaskDeliverOpen opens the manual delivery form for self-owned or
// unassigned tasks.
func renderTaskDeliverOpen(c *ui.Context, d *taskDetailUI, item service.Item, s screen) {
	label := i18n.T(c, "assistant_task_deliver")
	kit.Secondary(c.Key("deliver-open"), label).Disabled(!s.CanWrite).Shrink(0).OnClick(func() { d.deliver, d.problem = true, "" })
}

// renderTaskDeliver submits the delivery summary.
func renderTaskDeliver(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	m := metricsOf(c)
	d := &state.detail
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
	label := i18n.T(c, "assistant_task_delivery")
	form := taskInsetForm(c, "deliver", label)
	form.OnShortcut(0, ui.KeyEscape, cancel).OnShortcut(ui.Cmd, ui.KeyEnter, submit)
	form.Children(func() {
		taskStackField(c, "summary", label, func() {
			taskTextArea(c, "input", &d.summary, label, i18n.T(c, "assistant_task_summary_placeholder"), d.busy)
			if d.problem != "" {
				taskMessage(c, "problem", i18n.T(c, d.problem))
			}
		})
		ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).AlignItems(ui.Center).Wrap().Children(func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).Shrink(0).OnClick(cancel)
			kit.PrimaryBusy(c.Key("submit"), i18n.T(c, "assistant_task_deliver"), locked, d.busy).Shrink(0).OnClick(submit)
		})
	})
}

// renderTaskReview offers Return and Accept for the delivery. While a reply
// is the situation's primary action, Accept steps down to secondary.
func renderTaskReview(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions, replying bool) {
	d := &state.detail
	locked := d.busy || !s.CanWrite
	accept := func() {
		if locked || a.AcceptTask == nil {
			return
		}
		d.run(c, state, i18n.T(c, "assistant_task_accepted"), func(done func(error)) { a.AcceptTask(item, done) }, nil)
	}
	if replying {
		kit.Secondary(c.Key("accept"), i18n.T(c, "assistant_task_accept")).Disabled(locked).Shrink(0).OnClick(accept)
	} else {
		kit.PrimaryBusy(c.Key("accept"), i18n.T(c, "assistant_task_accept"), locked, d.busy).Shrink(0).OnClick(accept)
	}
	kit.Secondary(c.Key("return"), i18n.T(c, "assistant_task_return")).Disabled(locked).Shrink(0).OnClick(func() { d.reject, d.problem = true, "" })
}

// renderTaskReturn returns the delivery with a note.
func renderTaskReturn(c *ui.Context, state *taskBoardUI, item service.Item, s screen, a taskActions) {
	m := metricsOf(c)
	d := &state.detail
	locked := d.busy || !s.CanWrite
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
	cancel := func() {
		if !d.busy {
			d.reject, d.problem = false, ""
		}
	}
	form := taskInsetForm(c, "return", i18n.T(c, "assistant_task_return"))
	form.OnShortcut(0, ui.KeyEscape, cancel).OnShortcut(ui.Cmd, ui.KeyEnter, send)
	form.Children(func() {
		label := i18n.T(c, "assistant_task_review_note")
		taskStackField(c, "note", label, func() {
			taskTextArea(c, "input", &d.note, label, i18n.T(c, "assistant_task_note_placeholder"), d.busy)
			if d.problem != "" {
				taskMessage(c, "problem", i18n.T(c, d.problem))
			}
		})
		ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).AlignItems(ui.Center).Wrap().Children(func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(d.busy).Shrink(0).OnClick(cancel)
			kit.PrimaryBusy(c.Key("send"), i18n.T(c, "assistant_task_return_send"), locked, d.busy).Shrink(0).OnClick(send)
		})
	})
}

// renderTaskHistory draws the task's activity records newest first. Only the
// latest records are built until the full history is asked for.
//
// Custom renderer rationale: CrychicUI's data.TimelineList fixes a 96-DIP left
// date column that wraps CJK timestamps ("11月27日 21:47") into colliding
// multi-line stacks, renders oversized 12-DIP Accent dots without semantic
// state tones, and sets titles bold at body size. This timeline places a slim
// semantic rail on the left and keeps title + right-aligned timestamp on one
// clean baseline.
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
	needsSort := false
	for i := 1; i < len(records); i++ {
		prev, cur := records[i-1], records[i]
		if prev.Revision < cur.Revision || (prev.Revision == cur.Revision && prev.At < cur.At) {
			needsSort = true
			break
		}
	}
	if needsSort {
		sortTaskHistory(records)
	}
	shown := records
	if !d.history && len(shown) > taskHistoryPreview {
		shown = shown[:taskHistoryPreview]
	}
	label := i18n.T(c, "assistant_task_history")
	var more func()
	if len(records) > taskHistoryPreview {
		more = func() {
			p, m := theme.Of(c), metricsOf(c)
			text := i18n.T(c, "assistant_task_history_all", "count", strconv.Itoa(len(records)))
			if d.history {
				text = i18n.T(c, "assistant_task_history_less")
			}
			b := kit.Ghost(c.Key("more"), text, false).Height(m.control).PaddingX(m.item).Shrink(0).
				OnClick(func() { d.history = !d.history })
			b.Children(func() {
				ui.Text(c, text).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
			})
		}
	}
	taskSection(c, "history", label, more, func() {
		renderTaskTimeline(c, label, shown, s)
	})
}

func renderTaskTimeline(c *ui.Context, label string, records []service.TaskRecord, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	unrecorded := i18n.T(c, "assistant_task_time_unrecorded")
	nodeSize := c.Theme().Space(5.5) // 22 DIP circular semantic badge

	ui.Column(c.Key("timeline")).Role(ui.RoleList).Label(label).FillWidth().Shrink(0).Children(func() {
		var above int64
		for i, r := range records {
			date, full := unrecorded, ""
			if r.At > 0 {
				date, above = taskStamp(c, r.At, above), r.At
				full = taskFullStamp(r.At)
			}
			title := taskRecordTitle(c, r, s)
			if strings.TrimSpace(title) == "" {
				title = i18n.T(c, "assistant_task_record_updated")
			}
			last := i == len(records)-1
			note := strings.TrimSpace(r.Text)
			bottomPad := m.inset
			if last {
				bottomPad = 0
			}
			ui.Row(c.Key(i)).Role(ui.RoleListItem).FillWidth().Shrink(0).Gap(m.cardInset).AlignItems(ui.Stretch).Children(func() {
				// Continuous vertical rail anchored by a 22 DIP circular icon/avatar node.
				ui.Column(c.Key("rail")).Width(nodeSize).Shrink(0).AlignItems(ui.Center).Children(func() {
					renderTaskRecordNode(c, r, s, nodeSize)
					if !last {
						ui.Box(c.Key("line")).Width(1).Grow(1).Margin(m.tight, 0, m.tight, 0).Background(p.Input)
					}
				})
				// Header row aligned with the 22 DIP node, plus optional framed detail card.
				ui.Column(c.Key("content")).Grow(1).Shrink(1).MinWidth(0).Gap(m.item).Padding(0, 0, bottomPad, 0).Children(func() {
					ui.Row(c.Key("head")).FillWidth().MinHeight(nodeSize).Gap(m.item).AlignItems(ui.Center).Children(func() {
						ui.Text(c.Key("title"), title).FontSize(m.title).TextColor(p.Foreground).
							SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
						stamp := ui.Text(c.Key("date"), date).FontSize(m.title).TextColor(p.Description()).
							SingleLine().Shrink(0)
						if full != "" {
							kit.Tooltip(c, stamp, full)
						}
					})
					if note != "" {
						ui.Column(c.Key("note")).FillWidth().Padding(m.item+m.hair, m.cardInset).Radius(p.Radius).
							Background(subtleSurfaceFill(p)).Border(1, p.Border).Children(func() {
							collapsibleTaskText(c, "text", note, p.MutedForeground, 1.55, s)
						})
					}
				})
			})
		}
	})
}

func renderTaskRecordNode(c *ui.Context, r service.TaskRecord, s screen, size float32) {
	p := theme.Of(c)
	tone := taskRecordTone(p, r)
	if r.Kind == service.RecordReassigned || r.Kind == service.RecordStartIntent {
		if r.Owner != "" {
			renderOwnerAvatarAt(c, s, r.Owner, size)
			return
		}
	}
	bg := p.Secondary
	border := p.Border
	glyph := taskEditIcon
	switch r.Kind {
	case service.RecordCreated:
		glyph = icons.Plus
	case service.RecordEdited:
		glyph = taskEditIcon
		bg, border = p.Hover, p.Border
		tone = p.MutedForeground
	case service.RecordAccepted, service.RecordDelivered:
		glyph = icons.Check
	case service.RecordReturned:
		glyph = icons.Undo
	case service.RecordStartFailed:
		glyph = icons.CircleX
	case service.RecordSessionLinked, service.RecordExecutionLinked:
		glyph = icons.Inbox
	case service.RecordExecutionEvent:
		glyph = icons.Terminal
	case service.RecordMoved, service.RecordNodeWork:
		if slices.Contains(boardStages[:], r.Status) {
			ui.Box(c.Key("node")).Size(size, size).Shrink(0).Radius(size/2).
				Background(bg).Border(1, border).Center().Children(func() {
				statusMarkAt(c, r.Status, size*0.54)
			})
			return
		}
		glyph = icons.Terminal
	}
	ui.Box(c.Key("node")).Size(size, size).Shrink(0).Radius(size/2).
		Background(bg).Border(1, border).Center().Children(func() {
		ui.Icon(c, glyph).FontSize(size * 0.54).TextColor(tone)
	})
}

// taskRecordTone colors timeline nodes by event semantics so routine edits stay
// quiet while stage transitions, deliveries, returns and failures read at a glance.
func taskRecordTone(p *theme.Palette, r service.TaskRecord) ui.Color {
	switch r.Kind {
	case service.RecordAccepted, service.RecordDelivered:
		return p.Success
	case service.RecordReturned:
		return p.Warning
	case service.RecordStartFailed:
		return p.Danger
	case service.RecordMoved, service.RecordNodeWork:
		if slices.Contains(boardStages[:], r.Status) || r.Status == service.Cancelled {
			return taskStageTone(p, r.Status)
		}
		return p.Info
	case service.RecordExecutionEvent:
		switch r.State {
		case service.ExecutionDelivered:
			return p.Success
		case service.ExecutionStarted:
			return p.Info
		}
	}
	return p.Description()
}

// taskRecordTitle names every record kind in the user's language; an
// unknown or incomplete record reads as a generic update, never as its enum.
func taskRecordTitle(c *ui.Context, r service.TaskRecord, s screen) string {
	stage := func(status service.Status) (string, bool) {
		if slices.Contains(boardStages[:], status) || status == service.Cancelled {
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
		if r.WorkState == protocol.ProjectTaskWorkSubmitted {
			return i18n.T(c, "assistant_task_record_delivered")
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

// taskArrowLeftIcon is Back in an open conversation's head; the SDK's icon
// set exports no arrow. It is the shell's arrow-left artwork.
var taskArrowLeftIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m12 19-7-7 7-7"/><path d="M19 12H5"/></svg>`))

// renderTaskConversationHead heads the conversation open in the left column:
// Back to the details, then the conversation's own title, and for the source
// discussion that it is read only. The side column switches between the
// conversations; leaving one unmounts its element, which releases its mount
// while the session keeps running and keeps its draft. top and right keep the
// line level with the side column's first heading, or clear of the close
// button when the conversation has the whole sheet; the Back icon's own
// m.item inset lines its glyph up with the details' text.
func renderTaskConversationHead(c *ui.Context, d *taskDetailUI, task boardTask, inset, right float32) {
	p, m := theme.Of(c), metricsOf(c)
	label := i18n.T(c, "assistant_task_execution")
	switch {
	case d.view == taskViewSource:
		label = i18n.T(c, "assistant_task_source")
	case !taskHasExecution(task.item):
		label = i18n.T(c, "assistant_task_linked")
	}
	name := taskConversationName(task, d.view, label)
	headTop := m.cardInset + m.hair // 14 DIP top & bottom centers the 24 DIP row at y=26, matching Kit's 28 DIP close button at y=12..40.
	head := ui.Row(c.Key("conversation-head")).FillWidth().Shrink(0).MinHeight(m.control).Padding(headTop, right, headTop, inset-m.item).
		Gap(m.item).AlignItems(ui.Center).BorderColor(p.Separator()).BorderWidth(0, 0, 1, 0)
	head.OnShortcut(0, ui.KeyEscape, d.closeView)
	head.Children(func() {
		kit.IconButton(c.Key("back"), taskArrowLeftIcon, i18n.T(c, "assistant_task_back"), m.control, false).Shrink(0).
			OnClick(d.closeView)
		title := ui.Text(c.Key("title"), name).FontSize(m.title).TextColor(p.Foreground).SingleLine().
			Ellipsis("…").Shrink(1).MinWidth(0)
		kit.Tooltip(c, title, name)
		if d.view == taskViewSource {
			kit.Badge(c.Key("read-only"), i18n.T(c, "assistant_task_source_read_only"), kit.Neutral).Shrink(0)
		}
	})
}
