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

func TestWelcomeDestinationSwitch(t *testing.T) {
	w := support.Open(t, codehost.Assembly(), codedesktop.Assembly())
	w.App.SetWelcome(true)
	project := w.CreateProject("Fixture", t.TempDir())
	session := w.OpenProjectSession(project.ID)
	model := &protocol.RoleModel{Model: session.Config.Model, Provider: session.Config.Provider}
	for _, name := range []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot"} {
		e2eSaveRole(t, w.Owner, name, name, false, model)
	}
	w.Tester.SetSize(1440, 1000)
	find := func(label string) (ui.AccessInfo, bool) {
		for _, e := range w.Tester.AccessAll() {
			if e.Name == label && e.Role == ui.RoleButton && e.Bounds.H > 50 && e.Bounds.W > 0 && !e.Offscreen {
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
		for _, e := range w.Tester.AccessAll() {
			if e.Role == ui.RoleTextField && e.Bounds.W > 400 && !e.Offscreen {
				return e
			}
		}
		t.Fatal("missing draft editor")
		return ui.AccessInfo{}
	}
	projectTile := button("Project")
	input := field().Bounds
	card := button(support.Label("welcome_explore"))
	w.Tester.Move(card.Bounds.X+60, card.Bounds.Y+38)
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
	w.Tester.Scroll(first.Bounds.X+30, first.Bounds.Y+36, 0, 700)
	last := button("foxtrot")
	if button("Project").Bounds != projectTile.Bounds {
		t.Fatal("project scrolled with contacts")
	}
	w.Click(last)
	w.Await("contact did not open", func() bool { return w.App.Page == bot.PageID })
	w.Tester.Move(0, 0)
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
	w.Await("project did not reopen", func() bool { return w.App.Page == native.ConversationPage })
	button("Project")
	if got := field(); got.Bounds != input || got.Value != draft {
		t.Fatalf("project draft changed: %q at %v, want %q at %v", got.Value, got.Bounds, draft, input)
	}
}
