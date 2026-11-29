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
// Cancel, Escape, the close button and the backdrop drop it; a failed create
// keeps it.
type taskCreateForm struct {
	open, busy bool
	// pending asks the board to open the form once it renders with its
	// project filter (New task pressed outside the board).
	pending bool
	form    taskForm
	problem string // i18n key of the validation message
	focus   string
	attempt int // ignores the result of a create superseded by a reset
	// refocus gives the focus back to the navigation's New task once the
	// dialog closed (navTaskNew).
	refocus bool
}

func (f *taskCreateForm) reset() { *f = taskCreateForm{attempt: f.attempt + 1} }

// close drops the draft and returns the focus to New task.
func (f *taskCreateForm) close() {
	f.reset()
	f.refocus = true
}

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
			f.close()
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

// renderTaskPanels draws the board's open task forms: New task in its own
// Kit dialog over the board, the owner pick in place above the lanes.
func renderTaskPanels(c *ui.Context, s screen, a screenActions) {
	state := taskUIOf(c)
	state.syncScope(s)
	flushTaskToasts(c, state)
	if state.create.pending {
		state.create.pending = false
		if s.CanWrite {
			state.create.start(s)
		}
	}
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
	// Kit's surface-card glass, as the settings cards.
	panel := kit.Frost(c, ui.Column(c.Key(key)).Role(ui.RoleGroup).Label(label).FillWidth().Shrink(0).Padding(m.cardInset).Gap(m.item).
		Radius(p.RadiusLg), p.Surface, kit.CardTint).Border(1, p.Border)
	panel.OnShortcut(0, ui.KeyEscape, cancel)
	panel.Children(func() {
		ui.Text(c.Key("heading"), label).FontSize(m.title).TextColor(p.Foreground).SingleLine()
		body()
	})
}

// taskField labels one control of a row of choices with a caption above it;
// the row's fields share its width and wrap below their minimum.
func taskField(c *ui.Context, key, label string, control func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(c.Theme().Space(40)).Gap(m.tight).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
		control()
	})
}

// taskStackField is a field stacked in a form's column: its caption above
// the control at its natural height. taskField's zero basis would collapse
// it along the column, laying the caption over the control.
func taskStackField(c *ui.Context, key, label string, control func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Shrink(0).Gap(m.tight).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
		control()
	})
}

// taskTextLines is how far a form's text area grows with its text before it
// scrolls its own lines.
const taskTextLines = 12

// taskTextArea is a form's text area, three lines at least and as tall as
// its wrapped text up to taskTextLines.
func taskTextArea(c *ui.Context, key string, value *string, label, placeholder string, disabled bool) {
	ui.TextArea(c.Key(key), value).Label(label).Placeholder(placeholder).FillWidth().Shrink(0).MinHeight(0).
		Lines(3, taskTextLines).Disabled(disabled)
}

// Kit's inset Dialog pads its content 20 DIP inside a 1 DIP edge, and its
// close button is 28 DIP square, 12 from the top and the right. These are
// Kit's DIPs, not multiples of the theme's spacing; the SDK does not export
// Kit's dialog header and footer.
const taskDialogInset, taskDialogClear = 21, 32

// renderTaskCreate is New task in Kit's dialog over the board: a header, the
// brief (title, then the optional description and acceptance criteria), the
// project and owner side by side, and Cancel and Create. The project starts
// as the board's filter; the owner stays unassigned until chosen. Every way
// out of the dialog drops the draft without writing, except while a create
// is in flight, when the dialog stays until its outcome. Cmd+Enter creates
// from any field; Enter creates from the title.
func renderTaskCreate(c *ui.Context, state *taskBoardUI, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	f := &state.create
	cancel := func() {
		if !f.busy {
			f.close()
		}
	}
	submit := func() { f.submit(c, state, s, a) }
	locked := f.busy || !s.CanWrite
	heading := i18n.T(c, "assistant_task_new")
	w, _ := c.Size()
	// Kit's inset panel stays 20 DIP clear of the window on either side.
	width := min(w-40-2*taskDialogInset, c.Theme().Space(140))
	open := true
	panel := kit.Dialog(c.Key("task-create"), &open, func() {
		frame := ui.Column(c.Key("frame")).Width(width).Shrink(1).MinHeight(0).Gap(m.section)
		frame.OnShortcut(ui.Cmd, ui.KeyEnter, submit)
		frame.Children(func() {
			ui.Row(c.Key("head")).FillWidth().Shrink(0).MinHeight(m.control).AlignItems(ui.Center).
				Padding(0, taskDialogClear-taskDialogInset+m.item, 0, 0).Children(func() {
				ui.Text(c.Key("title"), heading).FontSize(m.heading).TextColor(p.PopoverForeground).
					SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
			ui.Scroll(c.Key("body")).FillWidth().Shrink(1).MinHeight(0).Children(func() {
				ui.Column(c.Key("fields")).FillWidth().Gap(m.inset).Children(func() {
					renderTaskBoundary(c, s, true)
					taskStackField(c, "title", i18n.T(c, "assistant_task_title"), func() {
						ui.TextInput(c.Key("input"), &f.form.Title).Label(i18n.T(c, "assistant_task_title")).
							Placeholder(i18n.T(c, "assistant_task_title_placeholder")).FillWidth().Disabled(locked).
							FocusBind(&f.focus, taskTitleField).OnSubmit(submit).OnChange(func() { f.problem = "" })
						if f.problem != "" {
							taskMessage(c, "problem", i18n.T(c, f.problem))
						}
					})
					taskStackField(c, "description", i18n.T(c, "assistant_task_description"), func() {
						taskTextArea(c, "input", &f.form.Description, i18n.T(c, "assistant_task_description"), i18n.T(c, "assistant_task_optional"), locked)
					})
					taskStackField(c, "acceptance", i18n.T(c, "assistant_task_acceptance"), func() {
						taskTextArea(c, "input", &f.form.Acceptance, i18n.T(c, "assistant_task_acceptance"), i18n.T(c, "assistant_task_optional"), locked)
					})
					ui.Row(c.Key("choices")).FillWidth().Shrink(0).Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
						projEl, _ := kit.SelectField(c.Key("project"), "assistant-task-create-project", &f.form.Project, kit.SelectProps{
							Label:       i18n.T(c, "assistant_project"),
							Placeholder: i18n.T(c, "assistant_no_project"),
							Options:     taskProjectSelectOptions(c, s),
							Disabled:    locked,
						})
						projEl.Value(taskProjectLabel(c, s, f.form.Project))
						ownerEl, _ := kit.SelectField(c.Key("owner"), "assistant-task-create-owner", &f.form.Owner, kit.SelectProps{
							Label:       i18n.T(c, "assistant_task_owner"),
							Placeholder: i18n.T(c, "assistant_task_owner_none"),
							Options:     taskOwnerSelectOptions(c, s, true, f.form.Owner),
							Disabled:    locked,
						})
						ownerEl.Value(taskOwnerName(c, s, f.form.Owner))
					})
				})
			})
			ui.Row(c.Key("footer")).FillWidth().Shrink(0).Gap(m.item).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				kit.Secondary(c.Key("cancel"), i18n.T(c, "assistant_group_cancel")).Disabled(f.busy).Shrink(0).OnClick(cancel)
				kit.PrimaryBusy(c.Key("create"), i18n.T(c, "assistant_group_create"), locked, f.busy).Shrink(0).OnClick(submit)
			})
		})
	})
	// Assistive technology and the window name the dialog by its heading.
	panel.Label(heading)
	if !open {
		cancel()
	}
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
				"project", itemProjectName(c, s, item.Project))).FontSize(m.title).TextColor(p.MutedForeground).MaxLines(3).Shrink(1).MinWidth(0)
		})
		ui.Row(c.Key("choice")).FillWidth().Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
			kit.SelectField(c.Key("owner"), "assistant-task-pick-owner", &k.owner, kit.SelectProps{
				Label:       i18n.T(c, "assistant_task_owner"),
				Placeholder: i18n.T(c, "assistant_task_owner_choose"),
				Options:     taskOwnerSelectOptions(c, s, false, k.owner),
				Disabled:    k.busy || !s.CanWrite,
			})
			ui.Box(c.Key("space")).Grow(1)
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
