package codedesktop_test

import (
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

// A percentage minimum inside an unconstrained scroll previously left lanes
// at a fixed width even when most of the workspace was empty. Exercise the real
// board after dismissing a task dialog; opening a task no longer resizes the board.
func TestAssistantBoardResizesLanesWithoutScalingActions(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	card, err := workitems.NewStore(n.Profile).Create(workitems.Draft{Node: n.Owner.ID(), Title: "Check board geometry"})
	if err != nil {
		t.Fatal(err)
	}
	const wideWidth = 1760
	w.Tester.SetScale(1)
	w.Tester.SetSize(wideWidth, 910)
	w.App.Navigate(assistant.PageID)
	// Click the draggable card surface, not its title button: a press that
	// does not move still selects the task.
	var grip ui.Rect
	w.Await("the card surface was not shown", func() bool {
		var ok bool
		grip, _, _, ok = assistantCardGrip(w, card)
		return ok
	})
	w.Tester.ClickAt(grip.X+grip.W/2, grip.Y+grip.H/2)
	awaitAssistantUnlinkedTaskDetails(w, card)
	dismissAssistantTask(w, card)
	var actionSize ui.Rect
	var cappedWidth float32
	for _, size := range []struct {
		width, height int
		wide          bool
	}{{wideWidth, 910, true}, {700, 800, false}, {wideWidth, 966, true}, {2400, 966, true}, {2800, 966, true}} {
		w.Tester.SetSize(size.width, size.height)
		var lanes [4]ui.Rect
		w.Await("the four board lanes did not adopt the resized workspace", func() bool {
			var ok bool
			lanes, ok = assistantBoardLaneBounds(w, assistantBoardStages)
			return ok && assistantBoardLanesFit(lanes, float32(size.height)) &&
				(size.wide || lanes[3].X+lanes[3].W > float32(size.width))
		})
		// The title target stretches with its lane but keeps the control height.
		action, ok := assistantItemAction(w, card, card.Title, false)
		if !ok || action.Checked {
			t.Fatal("the board did not retain the dismissed task as an unselected card")
		}
		if actionSize.H != 0 && action.Bounds.H != actionSize.H {
			t.Fatalf("resizing changed the title target height from %+v to %+v", actionSize, action.Bounds)
		}
		actionSize = action.Bounds
		if size.width >= 2400 {
			main, _ := assistantColumns(w)
			left := lanes[0].X - main.X
			right := main.X + main.W - (lanes[3].X + lanes[3].W)
			if math.Abs(float64(left-right)) > 2 {
				t.Fatalf("capped lanes not centered in board: margins %.1f / %.1f", left, right)
			}
			if cappedWidth != 0 && lanes[0].W != cappedWidth {
				t.Fatalf("reported lane width did not cap in large windows: %.0f -> %.0f", cappedWidth, lanes[0].W)
			}
			cappedWidth = lanes[0].W
		}
		t.Logf("%dx%d: lanes %+v; title target %.0fx%.0f", size.width, size.height, lanes, action.Bounds.W, action.Bounds.H)
		if !size.wide {
			main, _ := assistantColumns(w)
			x, y := main.X+main.W/2, main.Y+main.H/2
			w.Tester.Scroll(x, y, 2*float32(wideWidth), 0)
			w.Await("horizontal scroll did not expose the final lane without moving navigation", func() bool {
				end, ok := assistantBoardLaneBounds(w, assistantBoardStages)
				now, _ := assistantColumns(w)
				return ok && main == now && end[0].X < lanes[0].X && end[3].X+end[3].W <= main.X+main.W+1
			})
			w.Tester.Scroll(x, y, -2*float32(wideWidth), 0)
		}
	}
}

func assistantBoardLaneBounds(w *support.Window, labels [4]string) (lanes [4]ui.Rect, found bool) {
	for i, label := range labels {
		entry, ok := w.Tester.AccessByRole(ui.RoleGroup, label)
		if !ok || entry.Bounds.W <= 0 || entry.Bounds.H <= 0 {
			return lanes, false
		}
		lanes[i] = entry.Bounds
	}
	return lanes, true
}

func assistantBoardLanesFit(lanes [4]ui.Rect, height float32) bool {
	for i, lane := range lanes {
		if lane.Y < native.HeaderHeight || lane.Y != lanes[0].Y || lane.Y+lane.H < height-32 ||
			lane.Y+lane.H > height || math.Abs(float64(lane.W-lanes[0].W)) > 2 {
			return false
		}
		if i > 0 && lane.X <= lanes[i-1].X+lanes[i-1].W {
			return false
		}
	}
	return true
}
