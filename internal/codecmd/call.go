// Package codecmd builds and decodes profile-scoped CallNativeModule commands
// for Sailry Code desktop modules.
package codecmd

import (
	"encoding/json"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Command wraps a typed module action payload in a profile-scoped
// CallNativeModule command.
func Command(module, action string, readOnly bool, payload any) (protocol.Command, error) {
	var raw json.RawMessage
	if payload == nil {
		raw = json.RawMessage(`{}`)
	} else {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return protocol.Command{}, err
		}
		raw = encoded
	}
	return protocol.Command{
		Kind: protocol.CallNativeModule,
		Data: &protocol.NativeModuleCall{
			Module:   module,
			Action:   action,
			Scope:    protocol.NativeModuleScopeProfile,
			ReadOnly: readOnly,
			Input:    raw,
		},
	}, nil
}

// MustCommand is like Command for statically valid in-memory payloads.
func MustCommand(module, action string, readOnly bool, payload any) protocol.Command {
	cmd, err := Command(module, action, readOnly, payload)
	if err != nil {
		panic(err)
	}
	return cmd
}

// Decode unwraps a NativeModuleResult output JSON into T.
func Decode[T any](out protocol.Output) (T, bool) {
	var zero T
	var raw json.RawMessage
	switch data := out.Data.(type) {
	case *protocol.NativeModuleResult:
		if data != nil {
			raw = data.Output
		}
	case protocol.NativeModuleResult:
		raw = data.Output
	default:
		return zero, false
	}
	if len(raw) == 0 {
		return zero, false
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		return zero, false
	}
	return value, true
}

// ActionOf returns the (module, action) of a CallNativeModule command, or
// ("", cmd.Kind, false) for non-module commands.
func ActionOf(cmd protocol.Command) (module, action string, isModule bool) {
	if cmd.Kind != protocol.CallNativeModule {
		return "", cmd.Kind, false
	}
	switch call := cmd.Data.(type) {
	case *protocol.NativeModuleCall:
		if call != nil {
			return call.Module, call.Action, true
		}
	case protocol.NativeModuleCall:
		return call.Module, call.Action, true
	}
	return "", "", false
}
