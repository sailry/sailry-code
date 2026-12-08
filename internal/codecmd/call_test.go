package codecmd

import (
	"encoding/json"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestCommandAndMustCommand(t *testing.T) {
	t.Parallel()

	cmd, err := Command("tasks", "list", true, nil)
	if err != nil {
		t.Fatalf("Command(nil): %v", err)
	}
	if cmd.Kind != protocol.CallNativeModule {
		t.Fatalf("Kind = %q, want %q", cmd.Kind, protocol.CallNativeModule)
	}
	call, ok := cmd.Data.(*protocol.NativeModuleCall)
	if !ok || call == nil {
		t.Fatalf("Data = %T, want *protocol.NativeModuleCall", cmd.Data)
	}
	if call.Module != "tasks" || call.Action != "list" || call.Scope != protocol.NativeModuleScopeProfile || !call.ReadOnly || string(call.Input) != "{}" {
		t.Fatalf("unexpected call: %+v", call)
	}

	type payload struct {
		ID string `json:"id"`
	}
	must := MustCommand("git", "status", false, payload{ID: "abc"})
	gotMod, gotAct, isMod := ActionOf(must)
	if !isMod || gotMod != "git" || gotAct != "status" {
		t.Fatalf("ActionOf = (%q, %q, %v)", gotMod, gotAct, isMod)
	}
	if string(must.Data.(*protocol.NativeModuleCall).Input) != `{"id":"abc"}` {
		t.Fatalf("Input = %s", must.Data.(*protocol.NativeModuleCall).Input)
	}

	if _, err := Command("git", "bad", false, make(chan int)); err == nil {
		t.Fatal("expected marshal error for channel payload")
	}

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected MustCommand to panic on unmarshalable payload")
		}
	}()
	_ = MustCommand("git", "bad", false, make(chan int))
}

func TestDecodeAndActionOf(t *testing.T) {
	t.Parallel()

	type res struct {
		Count int `json:"count"`
	}

	// Pointer NativeModuleResult
	got, ok := Decode[res](protocol.Output{Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{"count":7}`)}})
	if !ok || got.Count != 7 {
		t.Fatalf("Decode(ptr) = (%+v, %v)", got, ok)
	}
	// Value NativeModuleResult
	got, ok = Decode[res](protocol.Output{Data: protocol.NativeModuleResult{Output: json.RawMessage(`{"count":9}`)}})
	if !ok || got.Count != 9 {
		t.Fatalf("Decode(val) = (%+v, %v)", got, ok)
	}
	// Nil pointer, empty output, malformed JSON, wrong type
	for _, out := range []protocol.Output{
		{Data: (*protocol.NativeModuleResult)(nil)},
		{Data: &protocol.NativeModuleResult{}},
		{Data: &protocol.NativeModuleResult{Output: json.RawMessage(`{bad`)}},
		{Data: "not-a-result"},
	} {
		if _, ok := Decode[res](out); ok {
			t.Fatalf("Decode(%#v) unexpectedly succeeded", out.Data)
		}
	}

	// ActionOf value, nil pointer, wrong type, non-module kind
	if mod, act, isMod := ActionOf(protocol.Command{Kind: protocol.CallNativeModule, Data: protocol.NativeModuleCall{Module: "ssh", Action: "list"}}); !isMod || mod != "ssh" || act != "list" {
		t.Fatalf("ActionOf(val) = (%q, %q, %v)", mod, act, isMod)
	}
	if mod, act, isMod := ActionOf(protocol.Command{Kind: protocol.CallNativeModule, Data: (*protocol.NativeModuleCall)(nil)}); isMod || mod != "" || act != "" {
		t.Fatalf("ActionOf(nil ptr) = (%q, %q, %v)", mod, act, isMod)
	}
	if mod, act, isMod := ActionOf(protocol.Command{Kind: protocol.CallNativeModule, Data: "wrong"}); isMod || mod != "" || act != "" {
		t.Fatalf("ActionOf(wrong) = (%q, %q, %v)", mod, act, isMod)
	}
	if mod, act, isMod := ActionOf(protocol.Command{Kind: "create_session"}); isMod || mod != "" || act != "create_session" {
		t.Fatalf("ActionOf(other) = (%q, %q, %v)", mod, act, isMod)
	}
}
