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

// A percentage minimum inside an unconstrained scroll previously left all three
// lanes at 280 px even when most of the workspace was empty. Exercise the real
// shell slots with a task selected so that the board shares space with details.
func TestAssistantBoardResizesLanesWithoutScalingActions(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	card, err := workitems.NewStore(n.Profile).Create(workitems.Draft{Node: n.Owner.ID(), Title: "Check board geometry"})
	if err != nil {
		t.Fatal(err)
	}
	w.Tester.SetScale(1)
	w.Tester.SetSize(1568, 910)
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
	}{{1568, 910, true}, {1000, 800, false}, {1568, 966, true}} {
		w.Tester.SetSize(size.width, size.height)
		var lanes [3]ui.Rect
		w.Await("board lanes did not adopt the resized workspace", func() bool {
			for i, label := range []string{"To do", "In progress", "Done"} {
				entry, ok := w.Tester.AccessByRole(ui.RoleGroup, label)
				if !ok || entry.Bounds.W <= 0 || entry.Bounds.H <= 0 {
					return false
				}
				lanes[i] = entry.Bounds
			}
			if !size.wide {
				return lanes[0].Y < lanes[1].Y && lanes[1].Y < lanes[2].Y && lanes[0].H < float32(size.height)/2
			}
			for i, lane := range lanes {
				if lane.Y < native.HeaderHeight || lane.Y != lanes[0].Y || lane.Y+lane.H < float32(size.height)-32 ||
					lane.Y+lane.H > float32(size.height) || math.Abs(float64(lane.W-lanes[0].W)) > 2 {
					return false
				}
				if i > 0 && lane.X <= lanes[i-1].X+lanes[i-1].W {
					return false
				}
			}
			return true
		})
		action, ok := w.Tester.AccessByRole(ui.RoleButton, "In progress")
		if !ok || action.Bounds.H <= 0 || action.Disabled {
			t.Fatal("status action missing from the card")
		}
		if actionSize.W != 0 && (action.Bounds.H != actionSize.H || action.Bounds.W != actionSize.W) {
			t.Fatalf("resizing changed the action target from %+v to %+v", actionSize, action.Bounds)
		}
		actionSize = action.Bounds
		t.Logf("%dx%d: lanes %+v; action target %.0fx%.0f", size.width, size.height, lanes, action.Bounds.W, action.Bounds.H)
	}
}
