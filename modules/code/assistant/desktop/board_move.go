package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
)

// Cards move between lanes with MyGo's in-window value drag (Element.Drag,
// ui.DragOver, ui.Drop), the same mechanism the shell's sidebar and rail use:
// the whole card is the source, a press that moves past the drag threshold is
// no click, Escape gives the drag up, and only the drop calls Move. The
// keyboard moves the focused card with Alt+Left/Right, and the card's native
// context menu (right click, the menu key or Shift+F10) lists the stages.

// boardCardDrag is the value a dragged card carries. The card refreshes it
// every frame, so From is the stage the item has now.
type boardCardDrag struct {
	ID   uint64
	From service.Status
}

// boardRefocus returns keyboard focus to a card that a key moved into
// another lane, where it is built as a new element. Seen records that the
// write started, so a refused move gives focus back in the old lane.
type boardRefocus struct {
	ID   uint64
	To   service.Status
	Seen bool
}

// boardMover moves cards for one board frame.
type boardMover struct {
	s        screen
	move     func(service.Item, service.Status)
	pick     func(service.Item) // asks for an owner before an unassigned card starts
	refocus  *boardRefocus
	dragging *bool // set when a card of this frame is being dragged
}

func (b boardMover) enabled() bool { return b.s.CanWrite && b.move != nil }

// to moves item to status, once, and only to another stage.
func (b boardMover) to(item service.Item, status service.Status) bool {
	if !b.enabled() || item.Status == status || !slices.Contains(boardStages[:], status) {
		return false
	}
	// Work without an owner cannot start; the card stays until one is chosen.
	if status == service.InProgress && item.Owner == "" && b.pick != nil {
		b.pick(item)
		return false
	}
	b.move(item, status)
	return true
}

// dropped moves the card a drop on the lane of status carried there.
func (b boardMover) dropped(lane ui.Element, status service.Status) (over bool) {
	if !b.enabled() {
		return false
	}
	if v, ok := ui.DragOver[boardCardDrag](lane); ok && v.From != status {
		over = true
	}
	if v, ok := ui.Drop[boardCardDrag](lane); ok && v.From != status {
		if i := slices.IndexFunc(b.s.Items, func(item service.Item) bool { return item.ID == v.ID }); i >= 0 {
			b.to(b.s.Items[i], status)
		}
	}
	return over
}

// source makes card drag item, and gives it the keyboard and menu moves.
func (b boardMover) source(c *ui.Context, card ui.Element, item service.Item) {
	if !b.enabled() {
		return
	}
	card.Drag(boardCardDrag{ID: item.ID, From: item.Status})
	if card.Dragging() {
		// The window paints the moving copy; the card marks its place.
		card.Opacity(0.4)
		if b.dragging != nil {
			*b.dragging = true
		}
	}
	stage := slices.Index(boardStages[:], item.Status)
	step := func(by int) {
		if next := stage + by; stage >= 0 && next >= 0 && next < len(boardStages) && b.to(item, boardStages[next]) {
			*b.refocus = boardRefocus{ID: item.ID, To: boardStages[next]}
		}
	}
	switch {
	case card.Shortcut(ui.Alt, ui.KeyRight):
		step(1)
	case card.Shortcut(ui.Alt, ui.KeyLeft):
		step(-1)
	}
}

// attachCardContextMenu builds the card's structured right-click menu:
// open/quick actions, stage moves, and task cancellation.
func attachCardContextMenu(c *ui.Context, card ui.Element, item service.Item, s screen, a screenActions, mover boardMover) {
	hasOpen := a.Open != nil
	hasConv := hasOpen && s.AvailableLinks[item.ID]
	hasAccept := item.Status == service.InReview && a.AcceptTask != nil
	hasMoves := mover.enabled()
	hasCancel := item.Status != service.Done && item.Status != service.Cancelled && (a.CancelTask != nil || a.Move != nil)
	if !hasOpen && !hasAccept && !hasMoves && !hasCancel {
		return
	}
	card.ContextMenu(func(m *ui.Menu) {
		group1 := false
		if hasOpen {
			group1 = true
			if m.Item(i18n.T(c, "assistant_inbox_open_task")).Chosen() {
				a.Open(item)
			}
		}
		if hasConv {
			group1 = true
			if m.Item(i18n.T(c, "assistant_task_open_conversation")).Chosen() {
				openTaskConversation(c, item, a.Open)
			}
		}
		if hasAccept {
			group1 = true
			if m.Item(i18n.T(c, "assistant_task_accept")).Disabled(!s.CanWrite).Chosen() {
				tasks := taskUIOf(c)
				msg := i18n.T(c, "assistant_task_accepted")
				a.AcceptTask(item, func(err error) { tasks.finish(c, err, msg) })
			}
		}
		if hasMoves {
			if group1 {
				m.Separator()
			}
			for _, status := range boardStages {
				if m.Item(i18n.T(c, "assistant_move_to", "stage", statusLabel(c, status))).Radio(status == item.Status).
					Disabled(status == item.Status).Chosen() {
					mover.to(item, status)
				}
			}
		}
		if hasCancel {
			if group1 || hasMoves {
				m.Separator()
			}
			if m.Item(i18n.T(c, "assistant_task_cancel")).Disabled(!s.CanWrite).Chosen() {
				tasks := taskUIOf(c)
				tasks.cancelAsk = true
				tasks.cancelItem = item
			}
		}
	})
}

// focus reports whether the card for item should take the focus now: once
// it shows in the lane a key moved it to, or back in its own lane once the
// write ended without moving it.
func (b boardMover) focus(item service.Item) bool {
	r := b.refocus
	if r == nil || r.ID != item.ID {
		return false
	}
	if !b.s.CanWrite {
		r.Seen = true
		return false
	}
	if item.Status == r.To || r.Seen {
		*r = boardRefocus{}
		return true
	}
	return false
}
