package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// taskOwnerPick asks for an owner when an unassigned card is moved into
// In progress. The card stays in its lane until the move with an owner is
// admitted; Cancel leaves it there.
type taskOwnerPick struct {
	item    service.Item
	owner   string
	busy    bool
	attempt int
	modal   bool
}

func (k *taskOwnerPick) open(item service.Item) {
	*k = taskOwnerPick{item: item, attempt: k.attempt + 1}
}

func (k *taskOwnerPick) openInModal(item service.Item) {
	*k = taskOwnerPick{item: item, attempt: k.attempt + 1, modal: true}
}

func (k *taskOwnerPick) reset() { *k = taskOwnerPick{attempt: k.attempt + 1} }

// renderTaskPanels draws the board's open task form: the owner pick in
// place above the lanes.
func renderTaskPanels(c *ui.Context, s screen, a screenActions) {
	state := taskUIOf(c)
	state.syncScope(s)
	flushTaskToasts(c, state)
	if k := &state.pick; k.item.ID != 0 && !k.modal {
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
	if state.cancelAsk && state.cancelItem.ID != 0 {
		target := state.cancelItem
		title := itemNumber(target.ID) + " " + target.Title
		if kit.AlertDialog(c.Key("board-task-cancel"), &state.cancelAsk, i18n.T(c, "assistant_task_cancel_title"),
			i18n.T(c, "assistant_task_cancel_message", "task", title),
			i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_task_cancel_confirm")) == 1 {
			state.cancelItem = service.Item{}
			if a.CancelTask != nil {
				a.CancelTask(target)
			} else if a.Move != nil {
				a.Move(target, service.Cancelled)
			}
		}
		if !state.cancelAsk {
			state.cancelItem = service.Item{}
		}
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
	ui.Column(c.Key(key)).Grow(1).Basis(0).MinWidth(c.Theme().Space(40)).Gap(m.item).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(m.title).TextColor(p.MutedForeground).SingleLine()
		control()
	})
}

// taskStackField is a field stacked in a form's column: its caption above
// the control at its natural height. taskField's zero basis would collapse
// it along the column, laying the caption over the control.
func taskStackField(c *ui.Context, key, label string, control func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Shrink(0).Gap(m.item).Children(func() {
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
				"project", itemProject(c, s, item.Project).Name)).FontSize(m.title).TextColor(p.MutedForeground).MaxLines(3).Shrink(1).MinWidth(0)
		})
		ui.Row(c.Key("choice")).FillWidth().Wrap().Gap(m.item).AlignItems(ui.Center).Children(func() {
			const menuID = "assistant-task-pick-owner"
			disabled := k.busy || !s.CanWrite
			kit.MenuButton(c.Key("owner"), menuID, func(b ui.Element) {
				open := kit.MenuOpen(c, menuID)
				b.Label(i18n.T(c, "assistant_task_owner")).MinWidth(220).Height(36).PaddingX(12).Gap(8).Radius(p.Radius).
					Border(1, p.Border).Background(p.Surface).AlignItems(ui.Center).Disabled(disabled)
				if !disabled && (open || b.Hovered() || b.Pressed()) {
					b.Background(p.Hover)
				}
				b.Children(func() {
					if k.owner != "" {
						renderOwnerAvatarAt(c, s, k.owner, 18)
						ui.Text(c, taskOwnerName(c, s, k.owner)).FontSize(m.title).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					} else {
						ui.Text(c, i18n.T(c, "assistant_task_owner_choose")).FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
					}
					ui.Icon(c, icons.ChevronDown).FontSize(14).Shrink(0).TextColor(p.MutedForeground)
				})
			}, func(menu *kit.Menu) {
				fillOwnerMenu(c, s, menu, k.owner, false, func(next string) { k.owner = next })
			}, kit.MenuOptions{MaxHeight: 320, Match: true})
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
