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
// shell slots with a task selected so that the board shares space with details.
func TestAssistantBoardResizesLanesWithoutScalingActions(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	card, err := workitems.NewStore(n.Profile).Create(workitems.Draft{Node: n.Owner.ID(), Title: "Check board geometry"})
	if err != nil {
		t.Fatal(err)
	}
	const wideWidth = 1760 // Leaves space for four lanes with the task details open.
	w.Tester.SetScale(1)
	w.Tester.SetSize(wideWidth, 910)
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantItemAction(w, card, card.Title, false))
	w.Await("a selected task did not open details alongside the board", func() bool {
		main, details := assistantColumns(w)
		return assistantColumnText(w, details, "Not linked") && assistantBoardVisible(w, main)
	})
	var actionSize ui.Rect
	for _, size := range []struct {
		width, height int
		wide          bool
	}{{wideWidth, 910, true}, {1000, 800, false}, {wideWidth, 966, true}} {
		w.Tester.SetSize(size.width, size.height)
		var lanes [4]ui.Rect
		w.Await("the four board lanes did not adopt the resized workspace", func() bool {
			var ok bool
			lanes, ok = assistantBoardLaneBounds(w, assistantBoardStages)
			return ok && assistantBoardLanesFit(lanes, float32(size.height), size.wide) &&
				(size.wide || lanes[0].H < float32(size.height)/2)
		})
		main, _ := assistantColumns(w)
		action, ok := assistantStagePicker(w, main, card)
		if !ok {
			t.Fatal("stage selector missing from the card")
		}
		if actionSize.W != 0 && (action.Bounds.H != actionSize.H || action.Bounds.W != actionSize.W) {
			t.Fatalf("resizing changed the action target from %+v to %+v", actionSize, action.Bounds)
		}
		actionSize = action.Bounds
		t.Logf("%dx%d: lanes %+v; stage selector %.0fx%.0f", size.width, size.height, lanes, action.Bounds.W, action.Bounds.H)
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

func assistantBoardLanesFit(lanes [4]ui.Rect, height float32, wide bool) bool {
	if !wide {
		for i := 1; i < len(lanes); i++ {
			if lanes[i].Y < lanes[i-1].Y+lanes[i-1].H {
				return false
			}
		}
		return true
	}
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
