package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBoardCardContextMenuAndCancelDialog(t *testing.T) {
	node := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	todoItem := service.Item{ID: 1, Node: node, Project: proj, Title: "Fix crash", Status: service.Todo}
	reviewItem := service.Item{ID: 2, Node: node, Project: proj, Title: "Review PR", Status: service.InReview}
	doneItem := service.Item{ID: 3, Node: node, Project: proj, Title: "Shipped", Status: service.Done}

	var opened []uint64
	var cancelled []uint64
	s := screen{
		Host:           node,
		CanWrite:       true,
		Items:          []service.Item{todoItem, reviewItem, doneItem},
		AvailableLinks: map[uint64]bool{reviewItem.ID: true},
	}
	a := screenActions{
		taskActions: taskActions{
			AcceptTask: func(service.Item, func(error)) {},
		},
		Open:       func(it service.Item) { opened = append(opened, it.ID) },
		Move:       func(service.Item, service.Status) {},
		CancelTask: func(it service.Item) { cancelled = append(cancelled, it.ID) },
	}

	var boardState *taskBoardUI
	tt := ui.NewTester(func(c *ui.Context) {
		boardState = taskUIOf(c)
		mover := boardMover{s: s, move: a.Move}
		renderTaskPanels(c, s, a)
		for _, it := range s.Items {
			card := ui.Column(c.Key(it.ID)).Width(200).Height(60)
			attachCardContextMenu(c, card, it, s, a, mover)
		}
	}, 400, 300)
	tt.Frame()

	// Trigger board cancel dialog via taskBoardUI state (as chosen from Cancel task menu item)
	// and confirm it invokes CancelTask.
	boardState.cancelAsk = true
	boardState.cancelItem = todoItem
	tt.Frame()
	if !tt.HasText(i18n.In("en", "assistant_task_cancel_title")) {
		t.Fatalf("cancel confirmation dialog did not open: %q", tt.Texts())
	}
	if err := tt.Click(i18n.In("en", "assistant_task_cancel_confirm")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(cancelled) != 1 || cancelled[0] != todoItem.ID {
		t.Fatalf("cancelled = %v, want [%d]", cancelled, todoItem.ID)
	}
	_ = opened
}
