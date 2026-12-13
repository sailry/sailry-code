package term

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func ownedView(t *testing.T) (*View, *ui.Tester) {
	t.Helper()
	tree := protocol.NewWorktreeID().String()
	info := object{"worktree": tree, "id": protocol.NewTerminalID().String(), "status": object{"kind": "running"}, "owner": "device", "revision": 1, "access": "unrestricted"}
	v := New(t.Context(), &terminalClient{}, object{"worktree": tree, "terminals": []object{info}}, func() {})
	t.Cleanup(v.Close)
	v.started, v.appearanceSet, v.lease = true, true, 1
	v.viewport = size{40, 27}
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 0, v.viewport, []byte("hello 🌐🌍\x1b[8msecret\x1b[0m\r\n$ "))}}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(v.Draw, 390, 700)
	tt.Frame()
	return v, tt
}
func TestCopyAndPaste(t *testing.T) {
	v, tt := ownedView(t)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v (%v)", label, err, tt.Texts())
		}
		tt.Frame()
	}
	tt.Scroll(190, 670, 2000, 0)
	tt.Frame()
	click("Copy screen")
	if copied := tt.Clipboard(); copied != "hello 🌐🌍\n$" {
		t.Fatalf("copied %q", copied)
	}
	tt.FailClipboard(errors.New("busy"))
	tt.Scroll(190, 670, 2000, 0)
	tt.Frame()
	click("Copy screen")
	if !tt.HasText("Copy failed") {
		t.Fatal(tt.Texts())
	}
	tt.SetClipboard("pwd\n")
	tt.Scroll(190, 670, 2000, 0)
	tt.Frame()
	click("Paste")
	if v.paste == "" || len(v.queue) != 0 {
		t.Fatal("executed pasted newline")
	}
	click("Cancel")
	if v.paste != "" || len(v.queue) != 0 {
		t.Fatal("did not cancel paste")
	}
	tt.Scroll(190, 670, 2000, 0)
	tt.Frame()
	click("Paste")
	click("Confirm paste")
	op := receive(t, v.queue)
	if s := wire.Encode(op.input["inputs"]); s != "[{\"paste\":{\"text\":\"pwd\\n\"}}]" {
		t.Fatal(s)
	}
	var payload protocol.CommandInputTerminalPayload
	if err := json.Unmarshal([]byte(wire.Encode(op.input)), &payload); err != nil {
		t.Fatal(err)
	}
	v.enter("invalid\x1b", true)
	v.enter(strings.Repeat("x", 65537), true)
	if len(v.queue) != 0 {
		t.Fatal("invalid paste escaped")
	}
	v.enter("pwd\n", true)
	v.invalidate()
	if v.paste != "" {
		t.Fatal("stale paste retained after losing control")
	}
}

func TestResizeSettlesBeforeSending(t *testing.T) {
	v, tt := ownedView(t)
	tt.SetSize(390, 450)
	tt.Frame()
	tt.Advance(90 * time.Millisecond)
	tt.SetSize(390, 340)
	tt.Frame()
	tt.Advance(110 * time.Millisecond)
	if len(v.queue) != 0 {
		t.Fatal("resize was sent before keyboard settled")
	}
	tt.Advance(180 * time.Millisecond)
	op := receive(t, v.queue)
	if op.action != "resize_terminal" {
		t.Fatal(op)
	}
	var resize protocol.CommandResizeTerminalPayload
	if err := json.Unmarshal([]byte(wire.Encode(op.input)), &resize); err != nil || resize.Viewport.Rows > 15 || resize.Viewport.Rows < 9 || resize.Viewport.Columns != 40 {
		t.Fatal(op, err)
	}
	tt.SetDark(true)
	tt.Frame()
	op = receive(t, v.queue)
	if op.action != "set_terminal_appearance" || nested(op.input, "appearance")["color_scheme"] != "dark" {
		t.Fatal(op)
	}
	tt.Advance(time.Second)
	if len(v.queue) != 0 {
		t.Fatal("duplicate resize or theme")
	}
}

type interrupted struct {
	wire.Client
	info         object
	attempts     chan object
	disconnected bool
}

func (h *interrupted) Watch(ctx context.Context, topic object, receive func(object)) error {
	receive(object{"connected": true, "reset": true, "updates": []object{delivery(h.info, 0, size{24, 8}, []byte("snapshot"))}})
	h.attempts <- topic
	if !h.disconnected {
		h.disconnected = true
		return io.EOF
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestReconnectRequiresNewClaim(t *testing.T) {
	info := object{"worktree": "tree", "id": "term", "access": "unrestricted", "status": object{"kind": "running"}, "owner": "node", "revision": 3}
	h := &interrupted{info: info, attempts: make(chan object, 2)}
	v := New(t.Context(), h, object{"worktree": "tree", "terminals": []object{info}}, func() {})
	defer v.Close()
	v.lease = 3
	go v.watch()
	for range 2 {
		if sub := receive(t, h.attempts); sub["data"] != "term" || sub["topic"] != "terminal" {
			t.Fatal(sub)
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.connected || v.controls() || v.lease != 0 || len(v.queue) != 0 {
		t.Fatal("reconnected with stale control")
	}
}

func TestTouchCopyAndTextBatching(t *testing.T) {
	v, tt := ownedView(t)
	tt.FingerDown(72, 70)
	tt.Advance(700 * time.Millisecond)
	tt.FingerUp(72, 70)
	if got := tt.Clipboard(); got != "hello 🌐🌍\n$" {
		t.Fatalf("long press: %q", got)
	}
	tt.ClickAt(60, 70)
	tt.Type("a")
	tt.Type("b")
	tt.SetClipboard("Hello 🌍")
	tt.Command("paste")
	tt.Frame()
	tt.Type("c")
	tt.Key(0, ui.KeyEnter)
	if len(v.queue) != 4 {
		t.Fatalf("queued %d actions", len(v.queue))
	}
	for _, want := range []string{`[{"text":{"text":"ab"}}]`, `[{"paste":{"text":"Hello 🌍"}}]`, `[{"text":{"text":"c"}}]`, `[]`} {
		op := receive(t, v.queue)
		if got := wire.Encode(op.input["inputs"]); got != want {
			t.Fatalf("want %s got %s", want, got)
		}
	}
}

func TestRecoveringTopicKeepsObserver(t *testing.T) {
	v, _ := ownedView(t)
	err := v.observe(object{"connected": false, "recovering": true, "error": object{"code": "unavailable"}})
	if err != nil || v.connected || v.controls() || v.lease != 0 {
		t.Fatal("transient fault must revoke control without restarting observer", err)
	}
	info := object{"id": v.terminal, "worktree": v.worktree, "owner": "device", "revision": 1, "status": object{"kind": "running"}}
	if err := v.observe(object{"connected": true, "reset": true, "updates": []object{delivery(info, 0, size{40, 30}, []byte("fresh"))}}); err != nil || !v.connected || v.controls() {
		t.Fatal("invalid recovery", err)
	}
}

func TestLongOutputAtPhoneWidth(t *testing.T) {
	v, tt := ownedView(t)
	tt.SetSize(320, 310)
	tt.SetDark(true)
	original := v.screen.vt
	data := strings.Repeat("log entry\r\n", 2800) + "last line"
	info := object{"id": v.terminal, "worktree": v.worktree, "status": object{"kind": "running"}, "owner": "device", "revision": 1}
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 1, v.screen.size, []byte(data))}}); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if v.screen.history() != 1000 || !strings.Contains(v.visible(ui.Rect{W: 290, H: 250}), "last line") {
		t.Fatalf("visible %q, scroll = %+v", v.visible(ui.Rect{W: 290, H: 250}), v.scroll)
	}
	if tt.HasText("…") {
		t.Fatal("keys require a second toolbar")
	}
	tt.Scroll(160, 280, 2000, 0)
	tt.Frame()
	for _, label := range []string{"Copy screen", "Paste"} {
		if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 320 || r.Y+r.H > 310 {
			t.Fatalf("%q clipped at %v", label, r)
		}
	}
	v.Close()
	v.Close()
	if v.screen.vt != nil || v.controls() {
		t.Fatal("emulator retained after page close")
	}
	if _, err := original.Write([]byte("late")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal("emulator not closed", err)
	}
}

func TestAuxiliaryKeysAndSampleEnd(t *testing.T) {
	v := New(t.Context(), nil, object{"sample": true}, func() {})
	t.Cleanup(v.Close)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Row(c).Height(48).Children(func() { v.HeaderAction(c) })
			v.Draw(c)
		})
	}, 390, 700)
	frame := func() { tt.Frame(); tt.Advance(350 * time.Millisecond); tt.Frame() }
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v %v", label, err, tt.Texts())
		}
		frame()
	}
	frame()
	click("Take control")
	grid := "Terminal"
	keyboard := "Keyboard"
	if !tt.Focused(grid) {
		t.Fatal("terminal did not receive focus after taking control")
	}
	click(keyboard)
	if tt.Focused(grid) {
		t.Fatal("keyboard toggle did not dismiss the keyboard")
	}
	click(keyboard)
	if !tt.Focused(grid) {
		t.Fatal("keyboard toggle did not focus the terminal")
	}
	tt.Scroll(188, 670, 2500, 0)
	frame()
	click("Ctrl+D")
	if !v.ended || v.controls() || !tt.HasText("Ended") || !tt.HasText("Copy screen") {
		t.Fatal("empty Ctrl+D should leave the output available for copying")
	}
	tt.SetSize(335, 550)
	frame()
	click("Copy screen")
	if !strings.HasSuffix(tt.Clipboard(), "[Process completed]") || tt.HasText("Esc") {
		t.Fatalf("terminal reopened on resize: %q", tt.Clipboard())
	}
}

func TestDismissPendingTerminalInput(t *testing.T) {
	v, tt := ownedView(t)
	v.enter("ls\npwd\nwhoami", true)
	tt.Frame()
	tt.Advance(350 * time.Millisecond)
	if !tt.HasText("Paste into terminal") || !tt.HasText("ls\npwd\nwhoami") {
		t.Fatalf("missing multiline preview: %v", tt.Texts())
	}
	if !v.Back() || v.paste != "" || len(v.queue) != 0 || v.Back() {
		t.Fatal("back submitted pending paste or closed the wrong layer")
	}
	v.invalidate()
	v.enqueue("claim_terminal", object{})
	op := receive(t, v.queue)
	tt.Frame()
	if !tt.HasText("Taking control") || !v.Back() || v.awaitingClaim() || op.generation == v.generation || v.controls() {
		t.Fatal("cancelled claim can still accept a late lease")
	}
}

func TestLandscapeKeyboardKeepsFocusedTerminalVisible(t *testing.T) {
	v := New(t.Context(), nil, object{"sample": true}, func() {})
	t.Cleanup(v.Close)
	screen := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			ui.Row(c).Height(56).Shrink(0).Children(func() { v.HeaderAction(c) })
			v.Draw(c)
		})
	}, 390, 844)
	screen.SetInsets(48, 0, 34, 0)
	screen.Frame()
	if err := screen.Click("Take control"); err != nil {
		t.Fatal(err)
	}
	screen.Advance(300 * time.Millisecond)
	screen.SetSize(844, 390)
	screen.SetInsets(0, 48, 188, 48)
	for range 4 {
		screen.Advance(150 * time.Millisecond)
	}
	grid := "Terminal"
	r, ok := screen.Find(grid)
	esc, hasKey := screen.AccessByRole(ui.RoleButton, "Esc")
	key := esc.Bounds
	if !ok || !screen.Focused(grid) || r.H < cellHeight*2 || r.X < 48 || r.X+r.W > 796 || !hasKey || r.Y+r.H > key.Y || key.Y+key.H > 202 {
		t.Fatalf("grid %v or key %v lost on rotation: %v", r, key, screen.Texts())
	}
	screen.SetSize(390, 844)
	screen.SetInsets(48, 0, 320, 0)
	screen.Advance(300 * time.Millisecond)
	if !screen.Focused(grid) {
		t.Fatal("terminal lost focus rotating to portrait")
	}
}
