package codedesktop_test

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
)

func TestAssistantTaskModalFitsContentAndScrollsOverflow(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	project := w.CreateProject("Installer project", t.TempDir())
	store := workitems.NewStore(n.Profile)
	short, err := store.Create(workitems.Draft{Node: n.Owner.ID(), Project: project.ID, Owner: "self", Title: "Check installer name"})
	if err != nil {
		t.Fatal(err)
	}
	// The long checklist forces overflow even in a tall window. Claim and
	// deliver manually so the review and its history need no running session.
	rich, err := store.Create(workitems.Draft{
		Node: n.Owner.ID(), Project: project.ID, Title: "Review offline installation",
		Description:        strings.Repeat("Check the package on a clean machine.\nRecord the version and platform.\n", 40),
		AcceptanceCriteria: "The installer runs without network access.",
	})
	if err != nil {
		t.Fatal(err)
	}
	rich, err = store.Claim(rich.ID, rich.Revision, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	rich, err = store.Deliver(rich.ID, rich.Revision, "Installer and checksum are ready for review.")
	if err != nil {
		t.Fatal(err)
	}

	w.Tester.SetSize(1760, 1000)
	openAssistantSidebar(w, "Board")
	history, closeLabel := assistantTaskLabel("history"), support.Label("close")
	open := func(item workitems.Item) ui.Rect {
		t.Helper()
		w.Click(awaitAssistantItemAction(w, item, item.Title, false))
		awaitAssistantUnlinkedTaskDetails(w, item)
		w.Await("task history did not load for "+item.Title, func() bool {
			entry, mounted := w.Tester.AccessByRole(ui.RoleList, history)
			return mounted && entry.Bounds.H > 0
		})
		awaitAssistantDetailsButton(w, closeLabel) // Wait for the opening geometry to settle.
		return assistantTaskModal(w)
	}

	shortModal := open(short)
	wide := w.Bounds()
	if !inAssistantColumn(wide, shortModal) || shortModal.H >= 0.8*wide.H {
		t.Fatalf("short task dialog should leave substantial space in the window: dialog %+v, window %+v", shortModal, wide)
	}
	if _, shown := assistantColumnControl(w, shortModal, ui.RoleList, history); !shown {
		t.Fatal("short task history should fit without scrolling")
	}
	dismissAssistantTask(w, short)

	richModal := open(rich)
	if !inAssistantColumn(wide, richModal) || richModal.H <= shortModal.H {
		t.Fatalf("review dialog should be taller than the short dialog but stay in the window: review %+v, short %+v, window %+v", richModal, shortModal, wide)
	}
	details, shown := assistantColumnControl(w, richModal, ui.RoleScroll, assistantTaskLabel("details"))
	if !shown {
		t.Fatal("the review dialog has no visible details scroll area")
	}
	body := details.Bounds
	timeline, mounted := w.Tester.AccessByRole(ui.RoleList, history)
	if !mounted || timeline.Bounds.Y < body.Y+body.H {
		t.Fatalf("expected the review history below the initially visible details: history %+v, details %+v", timeline.Bounds, body)
	}
	w.Tester.Scroll(body.X+body.W/2, body.Y+body.H/2, 0, 8*wide.H)
	w.Await("scrolling the review details did not reveal the final history", func() bool {
		details, shown := assistantColumnControl(w, assistantTaskModal(w), ui.RoleScroll, assistantTaskLabel("details"))
		_, historyShown := assistantColumnControl(w, details.Bounds, ui.RoleList, history)
		return shown && historyShown
	})
	if afterScroll := assistantTaskModal(w); afterScroll.H != richModal.H {
		t.Fatalf("scrolling resized the review dialog from %+v to %+v", richModal, afterScroll)
	}

	w.App.Settings.ViewZoom = 2 // 125%.
	w.Tester.SetSize(690, 910)
	close := awaitAssistantDetailsButton(w, closeLabel)
	if window, modal := w.Bounds(), assistantTaskModal(w); window.W >= wide.W || !inAssistantColumn(window, modal) {
		t.Fatalf("the open dialog did not fit the narrowed window: dialog %+v, window %+v", modal, window)
	}
	w.Click(close)
	w.Await("the resized dialog's Close button did not return focus to its board card", func() bool {
		card, shown := assistantItemAction(w, rich, rich.Title, false)
		return w.App.Page == assistant.PageID && assistantTaskModal(w).W == 0 && shown && card.Focused && !card.Checked
	})
}
