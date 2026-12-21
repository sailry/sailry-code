package term

import (
	"strings"
	"testing"
	"time"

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

func TestRepeatedNoticeRenewsTimeout(t *testing.T) {
	v, tt := ownedView(t)
	defer tt.Close()
	for range 2 {
		v.mu.Lock()
		v.message("Copied again")
		v.mu.Unlock()
		tt.Frame()
		tt.Advance(1200 * time.Millisecond)
		if !tt.HasText("Copied again") {
			t.Fatal("notice expired before the last action's deadline")
		}
	}
	tt.Advance(time.Second)
	tt.Frame()
	if tt.HasText("Copied again") {
		t.Fatal("notice did not expire")
	}
}

func TestTerminalUpdatesAfterPageReplacement(t *testing.T) {
	v := controlledTerminal(t)
	locale := ui.NewSignal("en")
	tt := ui.NewTester(func() {
		ui.DynamicOn(locale.Get, func(string) { v.Draw(ui.Current()) })
	}, 390, 700)
	defer tt.Close()
	tt.Frame()
	// Replace the page before the previous mount's queued update arrives.
	v.mu.Lock()
	v.message("before replacement")
	v.mu.Unlock()
	locale.Set("zh")
	tt.Frame()
	v.mu.Lock()
	v.enter("pwd\n", true)
	v.mu.Unlock()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("Cancel"); err != nil {
		t.Fatalf("missing paste confirmation after page replacement: %v, %v", err, tt.Texts())
	}
	tt.Frame()
	if v.paste != "" || len(v.queue) != 0 {
		t.Fatal("the remounted confirmation did not cancel the paste")
	}
	info := object{"id": v.terminal, "worktree": v.worktree, "owner": "device", "revision": 1, "status": object{"kind": "running"}}
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 1, v.viewport, []byte(strings.Repeat("\r\noutput", 70)))}}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if v.scroll.Y() == 0 || v.scroll.Y() != v.scroll.MaxY() {
		t.Fatal("the new grid did not follow subsequent output")
	}
}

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
	if len(tt.OwnedWrites())+len(tt.Untracked())+len(tt.StaticEffects())+len(tt.DisposedMemos())+len(tt.StoreWrites()) != 0 {
		t.Fatalf("unexpected reactive diagnostics: %v / %v / %v / %v / %v", tt.OwnedWrites(), tt.Untracked(), tt.StaticEffects(), tt.DisposedMemos(), tt.StoreWrites())
	}
}

func TestResizeDebounceReschedulesOnEarlyTick(t *testing.T) {
	v, tt := ownedView(t)
	defer tt.Close()
	v.mu.Lock()
	initial := v.viewport.cols
	v.mu.Unlock()
	tt.SetSize(460, 700)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.SetSize(520, 700)
	tt.Frame()
	// Advance past the first deadline only; the rescheduled timer must still fire resize_terminal.
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.viewport.cols <= initial {
		t.Fatalf("expected resized viewport cols > %d, got %+v", initial, v.viewport)
	}
	// Also confirm an early callback while due is still in the future reschedules instead of dropping.
	var ctx *ui.Context
	clockTester := ui.NewTester(func() { ctx = ui.Current() }, 600, 700)
	defer clockTester.Close()
	clockTester.Frame()
	var delays []time.Duration
	var sched func(time.Duration)
	sched = func(d time.Duration) { delays = append(delays, d) }
	target := ui.Size{Width: 600, Height: 700}
	v.resize(ctx, target, ui.LightTheme(), sched)
	if len(delays) != 1 {
		t.Fatalf("expected initial debounce delay, got %v", delays)
	}
	v.resize(ctx, target, ui.LightTheme(), sched)
	if len(delays) != 2 {
		t.Fatalf("expected early wakeup to reschedule debounce, got %v", delays)
	}
}
