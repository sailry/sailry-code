package settings

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type uncertainChannel struct {
	calls, checks []string
	reply         obj
	resolveErr    error
}

func (c *uncertainChannel) Watch(context.Context, obj, func(obj)) error { panic("unexpected watch") }
func (c *uncertainChannel) Command(_ context.Context, command obj) (obj, error) {
	kind := str(command, "kind")
	c.calls = append(c.calls, kind)
	if kind == "list_providers" {
		return obj{"kind": "providers", "data": []obj{}}, nil
	}
	return nil, &wire.CommandError{Request: "original", Fault: protocol.Fault{Code: "outcome_unknown"}}
}
func (c *uncertainChannel) Resolve(_ context.Context, request string) (obj, error) {
	c.checks = append(c.checks, request)
	return c.reply, c.resolveErr
}

func TestChannelWriteUsesOriginalRequestUntilConfirmed(t *testing.T) {
	client := &uncertainChannel{}
	callbacks := make(chan func(), 1)
	await := func() {
		t.Helper()
		select {
		case fn := <-callbacks:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("missing channel response")
		}
	}
	v := New(t.Context(), client, "models", func(fn func()) { callbacks <- fn }, func() {})
	defer v.Close()
	await()
	p := newChannel()
	p["name"] = "API"
	v.provider, v.page = p, "connection"
	v.save(p, "")
	await()
	if v.pending == nil || v.pending.request != "original" {
		t.Fatal("lost pending save")
	}
	v.save(p, "")
	if v.busy {
		t.Fatal("resent an unconfirmed save")
	}
	tt := ui.NewTester(func(c *ui.Context) { ui.Column(c).Fill().Children(func() { v.Draw(c) }) }, 320, 580)
	tap := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		await()
		tt.Frame()
	}
	if _, ok := tt.Access("Save"); ok {
		t.Fatal("save is still offered while the result is unknown")
	}
	client.resolveErr = errors.New("offline")
	tap("Check result")
	client.resolveErr = nil
	client.reply = obj{"kind": "provider", "data": obj{"id": p["id"], "revision": 1, "name": "Confirmed"}}
	tap("Check result")
	if v.pending != nil || v.page != "channel" || v.provider["name"] != "Confirmed" || !slices.Equal(client.checks, []string{"original", "original"}) {
		t.Fatal("did not recover the acknowledged save")
	}

	v.remove()
	await()
	client.resolveErr = &wire.CommandError{Released: true, Request: "original", Fault: protocol.Fault{Code: "outcome_unknown"}}
	tt.Frame()
	tap("Check result")
	if v.pending == nil || v.pending.request != "" {
		t.Fatal("released unknown request remained queryable")
	}
	v.remove()
	v.checkChange()
	if v.busy {
		t.Fatal("attempted to query or replay a released request")
	}
	tap("Refresh channels")
	if v.pending != nil || v.page != "models" || len(client.checks) != 3 || !slices.Equal(client.calls, []string{"list_providers", "save_provider", "remove_provider", "list_providers"}) {
		t.Fatal("refresh must only read host state")
	}
}

func TestReleasedAbsentChangeDoesNotBlockEditing(t *testing.T) {
	v := &View{pending: &pendingChange{request: "retained"}}
	v.changeFailed(&wire.CommandError{Released: true, Fault: protocol.Fault{Code: "unavailable"}}, nil)
	if v.pending != nil || v.notice == "" {
		t.Fatal("absent request should allow a deliberate retry")
	}
}
