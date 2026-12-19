//go:build mygo1

package resources

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func tap(t testing.TB, screen *ui.Tester, label string) {
	t.Helper()
	if err := screen.Click(label); err != nil {
		t.Fatal(err)
	}
	screen.Frame()
}

func checkBindings(t testing.TB, tt *ui.Tester) {
	t.Helper()
	if len(tt.Untracked()) != 0 || len(tt.OwnedWrites()) != 0 || len(tt.StaticEffects()) != 0 {
		t.Errorf("untracked reads %v, owned writes %v, static effects %v", tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects())
	}
}

func TestNativeGitDiffRetainsDraft(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "git", nil, func() {})
	defer v.Close()
	screen := newTester(t, v, 390, 844).Tester
	screen.SetReduceMotion(true)
	tap(t, screen, "Commit message")
	screen.Type("fix")
	rows := v.rowsRevision
	tap(t, screen, "More")
	if v.rowsRevision != rows {
		t.Fatal("loading remote information replaced the changes list")
	}
	tap(t, screen, "Close")
	tap(t, screen, "README.md")
	screen.Resize(650, 320)
	screen.Frame()
	if v.diff == nil || v.message != "fix" || !screen.HasText("View source") {
		t.Fatal("diff lost context on rotation")
	}
	checkBindings(t, screen)
}

func TestNativeSearchKeepsListAndComposition(t *testing.T) {
	v := New(t.Context(), nil, object{"id": "atlas", "sample": object{}}, "files", nil, func() {})
	defer v.Close()
	recovering := ui.NewSignal(false)
	v.Recovering = recovering.Get
	screen := newTester(t, v, 390, 844).Tester
	list := v.list.list
	tap(t, screen, "Search file contents")
	screen.Type("login")
	screen.Compose("zhong", 5)
	recovering.Set(true)
	screen.Resize(320, 700)
	tap(t, screen, "Search")
	if list == nil || v.list.list != list || v.matches != nil || !screen.Focused("Search file contents") || v.query != "login" {
		t.Fatalf("typing or recovery replaced the browser or submitted marked text: %v", screen.Texts())
	}
	screen.Compose("", 0)
	tap(t, screen, "Search")
	if v.matches == nil || v.list.list == list || v.NavigationDepth() != 1 {
		t.Fatal("submitted search did not replace the results region")
	}
	if !v.Back() {
		t.Fatal("Back left the browser")
	}
	screen.Frame()
	if v.signals.query.Peek() != "" || screen.HasText("Clear search") || !screen.HasText("go.mod") {
		t.Fatal("external Back did not reset the search field and listing")
	}
	checkBindings(t, screen)
}

func TestNativeForwardAndUnmount(t *testing.T) {
	v, h := open(t, "ports", nil)
	mounted := ui.NewSignal(true)
	screen := ui.NewTester(func() { ui.Show(mounted, func() { v.Draw(ui.Current()) }) }, 390, 844)
	t.Cleanup(screen.Close)
	tap(t, screen, "Remote port")
	screen.Type("4200")
	tap(t, screen, "Forward")
	if !screen.HasText("Working") {
		t.Fatal("missing busy state")
	}
	h.receive(t)
	screen.Frame()
	if screen.HasText("Working") || !screen.HasText("127.0.0.1:51234") || v.signals.port.Peek() != "" {
		t.Fatalf("forward reply did not update the panel: %v", screen.Texts())
	}
	old := v.event(func() { t.Fatal("detached action ran") })
	mounted.Set(false)
	screen.Frame()
	if v.signals != nil || h.forwarded.Err() != nil {
		t.Fatal("unmount must release bindings without closing the project")
	}
	mounted.Set(true)
	screen.Frame()
	old()
	if !screen.HasText("127.0.0.1:51234") {
		t.Fatal("lost forwarding on remount")
	}
	checkBindings(t, screen)
	v.Close()
	if h.forwarded.Err() == nil {
		t.Fatal("project closure did not stop forwarding")
	}
}
