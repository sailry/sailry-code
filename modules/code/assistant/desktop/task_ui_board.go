package desktop

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

const taskTitleField = "task-title"

// taskCreateForm is the board's draft of a new task. Only Create writes, so
// Cancel and Escape drop it; a failed create keeps it.
type taskCreateForm struct {
	open, busy bool
	form       taskForm
	problem    string // i18n key of the validation message
	focus      string
	attempt    int // ignores the result of a create superseded by a reset
}

func (f *taskCreateForm) reset() { *f = taskCreateForm{attempt: f.attempt + 1} }

// start opens the form in the filter's project; the owner stays optional.
func (f *taskCreateForm) start(s screen) {
	if f.open {
		f.focus = taskTitleField
		return
	}
	f.reset()
	f.open, f.focus = true, taskTitleField
	f.form.Project = taskInheritedProject(s)
}

func (f *taskCreateForm) submit(c *ui.Context, state *taskBoardUI, s screen, a screenActions) {
	if f.busy || !s.CanWrite || a.CreateTask == nil {
		return
	}
	form := f.form
	form.Title = strings.TrimSpace(form.Title)
	if form.Title == "" {
		f.problem, f.focus = "assistant_task_title_required", taskTitleField
		return
	}
	form.Description, form.Acceptance = strings.TrimSpace(form.Description), strings.TrimSpace(form.Acceptance)
	f.busy, f.problem = true, ""
	attempt := f.attempt
	a.CreateTask(form, func(err error) {
		if f.attempt != attempt {
			return
		}
		f.busy = false
		if state.finish(c, err, i18n.T(c, "assistant_task_created")) {
			f.reset()
		}
	})
}

// taskOwnerPick asks for an owner when an unassigned card is moved into
// In progress. The card stays in its lane until the move with an owner is
// admitted; Cancel leaves it there.
type taskOwnerPick struct {
	item    service.Item
	owner   string
	busy    bool
	attempt int
}

func (k *taskOwnerPick) open(item service.Item) {
	*k = taskOwnerPick{item: item, attempt: k.attempt + 1}
}

func (k *taskOwnerPick) reset() { *k = taskOwnerPick{attempt: k.attempt + 1} }

// renderTaskNew is the title's New task action on the board.
func renderTaskNew(c *ui.Context, s screen) {
	state := taskUIOf(c)
	b := kit.Secondary(c.Key("task-new"), i18n.T(c, "assistant_task_new")).Disabled(!s.CanWrite).Shrink(0)
	b.OnClick(func() { state.create.start(s) })
	kit.Tooltip(c, b, i18n.T(c, "assistant_task_new_hint"))
}

// renderTaskPanels draws the board's open task forms above the lanes. The
// SDK exposes no Kit dialog to modules, so they open in place like the
// navigation's group form.
func renderTaskPanels(c *ui.Context, s screen, a screenActions) {
	state := taskUIOf(c)
	flushTaskToasts(c, state)
	if state.create.open {
		renderTaskCreate(c, state, s, a)
	}
	if k := &state.pick; k.item.ID != 0 {
		i := slices.IndexFunc(s.Items, func(item service.Item) bool { return item.ID == k.item.ID })
		// A card that moved, gained an owner or left the filter no longer asks.
		if !k.busy && (i < 0 || s.Items[i].Status == service.InProgress || s.Items[i].Owner != "") {
			k.reset()
			return
		}
		if i >= 0 {
			k.item = s.Items[i]
		}
		renderOwnerPick(c, state, s, a)
	}
}

func taskPanel(c *ui.Context, key, label string, cancel func(), body func()) {
	p, m := theme.Of(c), metricsOf(c)
	panel := ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Shrink(0).Padding(m.cardInset).Gap(m.item).
		Radius(p.RadiusLg).Background(cardFill(p)).Border(1, p.Border)
	panel.OnShortcut(0, ui.KeyEscape, cancel)
	panel.Children(func() {
		ui.Text(c.Key("heading"), label).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine()
		body()
	})
}

// taskField labels one form control with a caption above it.
func taskField(c *ui.Context, key, label string, control func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(c.Theme().Space(40)).Gap(m.tight).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine()
		control()
	})
}

func taskTextArea(c *ui.Context, key string, value *string, label, placeholder string, disabled bool) {
	ui.TextArea(c.Key(key), value).Label(label).Placeholder(placeholder).FillWidth().MinHeight(c.Theme().Space(16)).Disabled(disabled)
}

func renderTaskCreate(c *ui.Context, state *taskBoardUI, s screen, a screenActions) {
	m := metricsOf(c)
	f := &state.create
	cancel := func() {
		if !f.busy {
			f.reset()
		}
	}
	submit := func() { f.submit(c, state, s, a) }
	locked := f.busy || !s.CanWrite
	taskPanel(c, "task-create", i18n.T(c, "assistant_task_new"), cancel, func() {
		taskField(c, "title", i18n.T(c, "assistant_task_title"), func() {
			ui.TextInput(c.Key("input"), &f.form.Title).Label(i18n.T(c, "assistant_task_title")).
				Placeholder(i18n.T(c, "assistant_task_title_placeholder")).FillWidth().Disabled(f.busy).
				FocusBind(&f.focus, taskTitleField).OnSubmit(submit).OnChange(func() { f.problem = "" })
		})
		if f.problem != "" {
			taskMessage(c, "problem", i18n.T(c, f.problem))
		}
		taskField(c, "description", i18n.T(c, "assistant_task_description"), func() {
			taskTextArea(c, "input", &f.form.Description, i18n.T(c, "assistant_task_description"), i18n.T(c, "assistant_task_optional"), f.busy)
		})
		taskField(c, "acceptance", i18n.T(c, "assistant_task_acceptance"), func() {
			taskTextArea(c, "input", &f.form.Acceptance, i18n.T(c, "assistant_task_acceptance"), i18n.T(c, "assistant_task_optional"), f.busy)
		})
		ui.Row(c.Key("choices")).FillWidth().Wrap().Gap(m.item).Children(func() {
			taskField(c, "project", i18n.T(c, "assistant_project"), func() {
				kit.SelectField(c.Key("select"), "assistant-task-create-project", &f.form.Project, kit.SelectProps{
					Label: i18n.T(c, "assistant_project"), Options: taskProjectOptions(c, s), Disabled: locked,
				})
			})
			taskField(c, "owner", i18n.T(c, "assistant_task_owner"), func() {
				kit.SelectField(c.Key("select"), "assistant-task-create-owner", &f.form.Owner, kit.SelectProps{
					Label: i18n.T(c, "assistant_task_owner"), Options: taskOwnerOptions(c, s.Recipients, true), Disabled: locked,
				})
			})
		})
		ui.Row(c.Key("footer")).FillWidth().Gap(m.item).Justify(ui.End).Wrap().Children(func() {
			kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).OnClick(cancel)
			kit.PrimaryBusy(c.Key("create"), i18n.T(c, "assistant_group_create"), locked, f.busy).OnClick(submit)
		})
	})
}

// renderOwnerPick confirms the destination once: the chosen owner and the
// card's project are shown beside the single Start action.
func renderOwnerPick(c *ui.Context, state *taskBoardUI, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	k := &state.pick
	item := k.item
	cancel := func() {
		if !k.busy {
			k.reset()
		}
	}
	start := func() {
		if k.busy || k.owner == "" || !s.CanWrite || a.MoveOwned == nil {
			return
		}
		k.busy = true
		attempt := k.attempt
		a.MoveOwned(item, service.InProgress, k.owner, func(err error) {
			if k.attempt != attempt {
				return
			}
			k.busy = false
			if state.finish(c, err, i18n.T(c, "assistant_task_moved")) {
				owner := k.owner
				k.reset()
				// A team or role starts from the details, where the
				// destination is confirmed once.
				if taskAgentOwner(owner) && a.Open != nil {
					a.Open(item)
				}
			}
		})
	}
	label := i18n.T(c, "assistant_task_pick_owner")
	taskPanel(c, "task-pick", label, cancel, func() {
		ui.Row(c.Key("target")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icons.Clock).FontSize(m.mark).TextColor(p.Warning).Shrink(0)
			ui.Text(c, i18n.T(c, "assistant_task_pick_owner_hint", "task", itemNumber(item.ID)+" "+item.Title,
				"project", itemProjectName(c, s, item.Project))).FontSize(m.caption).TextColor(p.MutedForeground).MaxLines(3).Shrink(1).MinWidth(0)
		})
		ui.Row(c.Key("choice")).FillWidth().Wrap().Gap(m.item).AlignItems(ui.End).Children(func() {
			taskField(c, "owner", i18n.T(c, "assistant_task_owner"), func() {
				kit.SelectField(c.Key("select"), "assistant-task-pick-owner", &k.owner, kit.SelectProps{
					Label: i18n.T(c, "assistant_task_owner"), Placeholder: i18n.T(c, "assistant_task_owner_choose"),
					Options: taskOwnerOptions(c, s.Recipients, false), Disabled: k.busy || !s.CanWrite,
				})
			})
			ui.Row(c.Key("footer")).Gap(m.item).Shrink(0).Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(k.busy).OnClick(cancel)
				label := i18n.T(c, "assistant_task_move_in_progress")
				if k.owner == taskOwnerHuman {
					label = i18n.T(c, "assistant_task_claim")
				}
				kit.PrimaryBusy(c.Key("start"), label, k.owner == "" || !s.CanWrite, k.busy).OnClick(start)
			})
		})
	})
}

// taskStartLabel names the action by who does the work: the person claims
// it, an agent is dispatched.
func taskStartLabel(c *ui.Context, owner string) string {
	if owner == taskOwnerHuman {
		return i18n.T(c, "assistant_task_claim")
	}
	return i18n.T(c, "assistant_task_start")
}
