//go:build mygo1

package term

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type termTester struct{ *ui.Tester }

func newTermTester(v *View, w, h, header float32) *termTester {
	return &termTester{ui.NewTester(func() {
		c := ui.Current()
		if header == 0 {
			v.Draw(c)
			return
		}
		ui.Column().Style(s.Size(s.Fill)).Children(func() {
			ui.Row().Style(s.Height(header), s.Shrink(0)).Children(func() { v.HeaderAction(c) })
			v.Draw(c)
		})
	}, w, h)}
}

func (t *termTester) SetSize(w, h float32) { t.Resize(w, h) }
func (t *termTester) Scroll(x, y, dx, dy float32) {
	p := ui.Point{X: x, Y: y}
	t.MoveTo(p)
	t.Tester.Scroll(p, dx, dy)
}
func (t *termTester) ClickAt(x, y float32)    { t.Tester.ClickAt(ui.Point{X: x, Y: y}) }
func (t *termTester) FingerDown(x, y float32) { t.Tester.FingerDown(ui.Point{X: x, Y: y}) }
func (t *termTester) FingerUp(x, y float32)   { t.Tester.FingerUp(ui.Point{X: x, Y: y}) }

func TestNativeGridFollowsUpdatesWithoutTakingScrollback(t *testing.T) {
	v, tt := ownedView(t)
	defer tt.Close()
	tt.ClickAt(60, 90)
	tt.Compose("e", 1)
	if v.composing != "e" || len(v.queue) != 0 {
		t.Fatal("preedit escaped the native text client")
	}
	tt.Compose("", 0)
	info := object{"id": v.terminal, "worktree": v.worktree, "owner": "device", "revision": 1, "status": object{"kind": "running"}}
	update := func(seq int, text string) {
		t.Helper()
		if err := v.observe(object{"connected": true, "updates": []object{delivery(info, seq, v.viewport, []byte(text))}}); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	update(1, strings.Repeat("\r\noutput", 70))
	if v.scroll.Y() == 0 || v.scroll.Y() != v.scroll.MaxY() {
		t.Fatal("new output did not follow the bottom")
	}
	tt.Scroll(110, 180, 0, -160)
	tt.Frame()
	y := v.scroll.Y()
	if y >= v.scroll.MaxY() {
		t.Fatal("could not scroll into history")
	}
	update(2, "\r\nlast line")
	if v.scroll.Y() != y || !tt.Focused("Terminal") {
		t.Fatal("output displaced the reader or the focused grid")
	}
	if !tt.Command("copy") || strings.Contains(tt.Clipboard(), "last line") || !strings.Contains(tt.Clipboard(), "output") {
		t.Fatalf("copy did not respect the visible rows: %q", tt.Clipboard())
	}
	if len(tt.OwnedWrites()) != 0 || len(tt.Untracked()) != 0 {
		t.Fatalf("unexpected reactive diagnostics: %v / %v", tt.OwnedWrites(), tt.Untracked())
	}
}
