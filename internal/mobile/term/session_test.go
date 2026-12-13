package term

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func delivery(info object, sequence int, viewport size, data []byte) object {
	// Round-trip the production VT envelope and union through the JSON bridge.
	parsed := protocol.DefaultTerminalScreen()
	parsed.VT = &protocol.TerminalVT{Viewport: protocol.TerminalViewport{Columns: uint16(viewport.cols), Rows: uint16(viewport.rows)}, Bytes: data}
	kind := "terminal_snapshot"
	var update any = parsed
	if sequence != 0 {
		kind = "terminal_frame"
		update = protocol.TerminalScreenScreenUpdate{Kind: "replace", Data: protocol.TerminalScreenScreenUpdateReplacePayload{Screen: parsed}}
	}
	var result object
	if err := json.Unmarshal([]byte(wire.Encode(object{"kind": kind, "data": object{"info": info, "sequence": sequence, "screen": update}})), &result); err != nil {
		panic(err)
	}
	return result
}

func TestSequenceAndResize(t *testing.T) {
	var s screen
	defer s.close()
	view := size{24, 4}
	if err := s.apply(delivery(nil, 0, view, []byte("x\x1b[6n\x1b[31mHello 🌐🌍"))); err != nil {
		t.Fatal(err)
	}
	if s.vt.CellAt(1, 0).Style.Fg == nil || s.vt.CellAt(7, 0).Width != 2 {
		t.Fatal("lost foreground or wide cell")
	}
	if err := s.apply(delivery(nil, 2, view, []byte("gap"))); err != errGap {
		t.Fatalf("unexpected gap result %v", err)
	}
	if err := s.apply(delivery(nil, 1, view, []byte("\r\x1b[2Kprogress"))); err != nil || strings.TrimSpace(s.vt.String()) != "progress" {
		t.Fatalf("overwrite: %q %v", s.vt, err)
	}
	if err := s.apply(delivery(nil, 2, size{20, 3}, []byte("new"))); err != nil || strings.TrimSpace(s.vt.String()) != "new" {
		t.Fatalf("resize: %q %v", s.vt, err)
	}
	if err := s.apply(delivery(nil, 0, view, []byte("snapshot"))); err != nil || strings.TrimSpace(s.vt.String()) != "snapshot" {
		t.Fatalf("snapshot: %q %v", s.vt, err)
	}
	if err := s.apply(delivery(nil, 1, size{501, 900}, nil)); err != errFrame {
		t.Fatalf("invalid viewport result %v", err)
	}
}

type terminalClient struct {
	info      object
	calls     chan object
	feed      chan object
	closed    chan struct{}
	responses chan error
}

func (f *terminalClient) Command(ctx context.Context, cmd object) (object, error) {
	data := nested(cmd, "data")
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case f.calls <- data:
	}
	if data["action"] == "input_terminal" {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-f.responses:
			if err != nil {
				return nil, err
			}
		}
	}
	return object{"kind": "native_module_result", "data": object{"output": f.info}}, nil
}
func (f *terminalClient) Watch(ctx context.Context, topic object, receive func(object)) error {
	defer close(f.closed)
	if topic["topic"] != "terminal" || topic["data"] != f.info["id"] {
		return errors.New("unexpected topic")
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case batch := <-f.feed:
			receive(batch)
		}
	}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("timed out")
	}
	panic("unreachable")
}

func TestInputOwnershipAndClose(t *testing.T) {
	tree := protocol.NewWorktreeID().String()
	info := object{"worktree": tree, "id": protocol.NewTerminalID().String(), "status": object{"kind": "running"}, "owner": "device", "revision": 1, "access": "unrestricted"}
	f := &terminalClient{info, make(chan object, 8), make(chan object, 4), make(chan struct{}), make(chan error)}
	changes := make(chan struct{}, 8)
	v := New(t.Context(), f, object{"worktree": tree}, func() { changes <- struct{}{} })
	defer v.Close()
	tt := ui.NewTester(v.Draw, 390, 700)
	tt.Frame()
	first := receive(t, f.calls)
	var launch protocol.TerminalLaunch
	if first["action"] != "create_terminal" {
		t.Fatal(first)
	}
	if err := json.Unmarshal([]byte(wire.Encode(first["input"])), &launch); err != nil {
		t.Fatal(err)
	}
	if launch.Worktree.String() != tree || launch.Viewport.Columns < 20 || launch.Viewport.Rows < 10 {
		t.Fatalf("invalid launch %+v", launch)
	}
	f.feed <- object{"connected": true, "reset": true, "updates": []object{delivery(info, 0, size{36, 12}, []byte("test"))}}
	receive(t, changes)
	tt.Frame()
	tt.FingerDown(60, 120)
	tt.FingerUp(60, 120)
	if active, _ := tt.TextInputActive(); !active {
		t.Fatal("terminal did not take focus")
	}
	tt.Type("hello")
	tt.Key(0, ui.KeyEnter)
	var input protocol.CommandInputTerminalPayload
	call := receive(t, f.calls)
	if err := json.Unmarshal([]byte(wire.Encode(call["input"])), &input); err != nil {
		t.Fatal(err)
	}
	if call["action"] != "input_terminal" || input.Revision != 1 || len(input.Inputs) != 1 || input.Inputs[0].Kind != "text" {
		t.Fatalf("unexpected input %+v", call)
	}
	f.responses <- errors.New("unknown outcome")
	receive(t, changes)
	v.mu.Lock()
	active := v.controls()
	v.mu.Unlock()
	if active {
		t.Fatal("failed input retained control")
	}
	v.Close()
	receive(t, f.closed)
	if len(f.calls) > 0 {
		t.Fatal("failed input was replayed or queued Enter escaped")
	}
	if v.screen.vt != nil {
		t.Fatal("emulator not released")
	}
}

func TestExistingShellNeedsExplicitClaim(t *testing.T) {
	info := object{"worktree": "id", "id": "terminal", "status": object{"kind": "running"}, "owner": "node", "revision": 2, "access": "unrestricted"}
	v := New(t.Context(), &terminalClient{}, object{"worktree": "id", "terminals": []object{info}}, func() {})
	defer v.Close()
	if v.terminal != "terminal" {
		t.Fatal("did not reuse terminal")
	}
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 0, size{20, 4}, nil)}}); err != nil {
		t.Fatal(err)
	}
	if v.controls() || v.input(ui.InputEvent{Kind: ui.InputText, Text: "x"}) {
		t.Fatal("existing terminal took input before claim")
	}
	v.enqueue("claim_terminal", object{})
	op := receive(t, v.queue)
	if op.input["expected_revision"] != 2 || op.input["terminal"] != "terminal" {
		t.Fatal(op)
	}
	v.lease = 2
	info["revision"] = 3
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 1, size{20, 4}, nil)}}); err != nil {
		t.Fatal(err)
	}
	if v.controls() || v.lease != 0 {
		t.Fatal("stale lease after another claim")
	}
}

func TestCursorModeAndIME(t *testing.T) {
	info := object{"id": "shell", "worktree": "root", "access": "unrestricted", "owner": "device", "revision": 4, "status": object{"kind": "running"}}
	v := New(t.Context(), &terminalClient{}, object{"worktree": "root", "terminals": []object{info}}, func() {})
	defer v.Close()
	v.lease = 4
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 0, size{24, 8}, []byte("\x1b[?1h"))}}); err != nil {
		t.Fatal(err)
	}
	if !v.input(ui.InputEvent{Kind: ui.InputCompose, Text: "e"}) || len(v.queue) != 0 {
		t.Fatal("preedit leaked to shell")
	}
	v.input(ui.InputEvent{Kind: ui.InputText, Text: "é"})
	v.input(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUp})
	if got := wire.Encode(receive(t, v.queue).input["inputs"]); got != "[{\"text\":{\"text\":\"é\"}}]" {
		t.Fatalf("commit: %s", got)
	}
	if got := wire.Encode(receive(t, v.queue).input["bytes"]); got != "[27,79,65]" {
		t.Fatalf("application cursor up: %s", got)
	}
	if err := v.observe(object{"connected": true, "updates": []object{delivery(info, 2, size{24, 8}, nil)}}); err != errGap {
		t.Fatal(err)
	}
	if v.controls() {
		t.Fatal("accepted input after losing frame synchronization")
	}
}
