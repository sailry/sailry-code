package codedesktop_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestWelcomeProviderCatalog(t *testing.T) {
	w := support.Open(t, codehost.Assembly(), codedesktop.Assembly())
	defer checkWindowSignals(t, w.Tester)
	w.App.SetWelcome(false)
	w.Notify()
	button := func(label string, guide bool) ui.AccessInfo {
		t.Helper()
		var entry ui.AccessInfo
		w.Await("missing welcome flow button "+label, func() bool {
			var ok bool
			entry, ok = w.Tester.AccessByRole(ui.RoleButton, label)
			return w.App.Welcome.Open == guide && ok && !entry.Disabled && !entry.Offscreen && entry.Bounds.H > 0
		})
		return entry
	}
	w.Click(button("DeepSeek", true))
	w.Click(button(support.Label("provider_step_back"), false))
	button("DeepSeek", true)
}

func TestWelcomeDestinationSwitch(t *testing.T) {
	w := support.Open(t, codehost.Assembly(), codedesktop.Assembly())
	defer checkWindowSignals(t, w.Tester)
	w.App.SetWelcome(true)
	w.Notify()
	w.Await("first-launch guide did not close", func() bool {
		for _, e := range w.Tester.AccessAll() {
			if e.Role == ui.RoleDialog && !e.Offscreen {
				return false
			}
		}
		return !w.App.Welcome.Open
	})
	project := w.CreateProject("Fixture", t.TempDir())
	session := w.OpenProjectSession(project.ID)
	model := &protocol.RoleModel{Model: session.Config.Model, Provider: session.Config.Provider}
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"} {
		e2eSaveRole(t, w.Owner, name, name, false, model)
	}
	w.Resize(1440, 1000)
	find := func(label string) (ui.AccessInfo, bool) {
		main := assistantMain(w)
		for _, e := range w.Tester.AccessAll() {
			if e.Name == label && e.Role == ui.RoleButton && e.Bounds.H > 50 && !e.Offscreen && inAssistantColumn(main, e.Bounds) {
				return e, true
			}
		}
		return ui.AccessInfo{}, false
	}
	button := func(label string) ui.AccessInfo {
		t.Helper()
		var hit ui.AccessInfo
		w.Await("missing welcome button "+label, func() bool { var ok bool; hit, ok = find(label); return ok })
		return hit
	}
	field := func() ui.AccessInfo {
		t.Helper()
		main := assistantMain(w)
		for _, e := range w.Tester.AccessAll() {
			if e.Role == ui.RoleTextField && e.Bounds.W > 400 && !e.Offscreen && inAssistantColumn(main, e.Bounds) {
				return e
			}
		}
		t.Fatal("missing draft editor")
		return ui.AccessInfo{}
	}
	// The Node publishes contacts incrementally. Four visible slots alone
	// do not mean the last offscreen contact has reached the scroll strip.
	var projectTile ui.AccessInfo
	w.Await("welcome destinations did not settle", func() bool {
		next, ok := find("Project")
		if !ok || w.App.Page != native.ConversationPage || w.App.FocusedConversation() != session.ID.String() {
			return false
		}
		main, pinned := assistantMain(w), next.Bounds
		visible := 0
		for _, e := range w.Tester.AccessAll() {
			b := e.Bounds
			if e.Role == ui.RoleButton && !e.Offscreen && inAssistantColumn(main, b) &&
				b.X >= pinned.X+pinned.W && b.Y == pinned.Y && b.H == pinned.H {
				visible++
			}
		}
		if visible != 4 || !w.Tester.HasExactText("foxtrot") {
			return false
		}
		stable := pinned == projectTile.Bounds
		projectTile = next
		return stable
	})
	input := field().Bounds
	card := button(support.Label("welcome_explore"))
	movePointer(w.Tester, ui.Point{X: card.Bounds.X + 60, Y: card.Bounds.Y + 38})
	w.Tester.Frame()
	w.Tester.Advance(350 * time.Millisecond)
	w.Tester.Frame()
	if raised := button(card.Name); raised.Bounds.Y > card.Bounds.Y-25 || field().Bounds != input {
		t.Fatalf("unexpected card motion: %v to %v", card.Bounds, raised.Bounds)
	}
	w.Click(button(card.Name))
	w.Tester.Frame()
	draft := w.App.Composer(session.ID.String()).Draft
	if draft == "" {
		t.Fatal("starter did not fill the project draft")
	}
	first := button("alpha")
	if _, ok := find("foxtrot"); ok {
		t.Fatal("more than four visible contacts")
	}
	if before, ok := find("Project"); !ok || before.Bounds != projectTile.Bounds {
		t.Fatalf("project moved before scrolling: %v to %v", projectTile.Bounds, before.Bounds)
	}
	b := first.Bounds
	scrollContacts(w.Tester, ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, 700)
	last := button("foxtrot")
	if after, ok := find("Project"); !ok || after.Bounds != projectTile.Bounds {
		t.Fatalf("project scrolled with contacts: %v to %v, alpha at %v, foxtrot at %v", projectTile.Bounds, after.Bounds, first.Bounds, last.Bounds)
	}
	w.Click(last)
	w.Await("foxtrot did not open", func() bool {
		contact, ok := find("foxtrot")
		return w.App.Page == bot.PageID && ok && contact.Selected
	})
	movePointer(w.Tester, ui.Point{})
	w.Click(button("Summarize"))
	w.Tester.Frame()
	if got := field(); got.Bounds != input || got.Value == "" || got.Value == draft {
		t.Fatalf("contact draft %q at %v, project input at %v", got.Value, got.Bounds, input)
	}
	back := button("Project")
	if back.Bounds != projectTile.Bounds {
		t.Fatalf("destination row moved: %v to %v", projectTile.Bounds, back.Bounds)
	}
	w.Click(back)
	// The centered page is hidden until the scroll viewport reports its size.
	// Wait for stable layout, not for the editor to match the expected value.
	var previous ui.Rect
	w.Await("project did not reopen", func() bool {
		project, ok := find("Project")
		if !ok || !project.Selected || w.App.Page != native.ConversationPage || w.App.FocusedConversation() != session.ID.String() {
			previous = ui.Rect{}
			return false
		}
		stable := project.Bounds == previous
		previous = project.Bounds
		return stable
	})
	if previous != projectTile.Bounds {
		t.Fatalf("project tile moved after returning: %v to %v", projectTile.Bounds, previous)
	}
	if got := field(); got.Bounds != input || got.Value != draft {
		t.Fatalf("project draft changed: %q at %v, want %q at %v", got.Value, got.Bounds, draft, input)
	}
}
