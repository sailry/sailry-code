package terminalnode_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	terminalnode "github.com/sailry/sailry-code/modules/code/terminal/node"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/process"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	protocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestTerminalCallNativeModule(t *testing.T) {
	t.Parallel()
	environment := process.NewEnvironment([]string{"PATH=/usr/bin:/bin"})
	owner, err := native.StartWithOptions(t.Context(), filepath.Join(t.TempDir(), "profile"), native.Options{
		Assembly:    native.Assembly{Modules: []native.Module{terminalnode.Module()}},
		Environment: &environment,
		MCP:         sdktest.MCPOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	call := func(action string, readOnly bool, input any) json.RawMessage {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		out := nodetest.Command(t, owner, protocol.Command{
			Kind: nativeprotocol.CallNativeModule,
			Data: &nativeprotocol.NativeModuleCall{
				Module:   "terminal",
				Scope:    nativeprotocol.NativeModuleScopeProfile,
				Action:   action,
				ReadOnly: readOnly,
				Input:    raw,
			},
		})
		res, ok := out.Data.(*nativeprotocol.NativeModuleResult)
		if !ok || res == nil {
			t.Fatalf("%s: unexpected output %T", action, out.Data)
		}
		return res.Output
	}

	settingsRaw := call("read_terminal_settings", true, map[string]any{})
	var settings nativeprotocol.TerminalSettings
	if err := json.Unmarshal(settingsRaw, &settings); err != nil {
		t.Fatalf("decode terminal settings: %v (%s)", err, settingsRaw)
	}

	shellsRaw := call("list_shells", true, map[string]any{})
	var shells []nativeprotocol.TerminalShell
	if err := json.Unmarshal(shellsRaw, &shells); err != nil {
		t.Fatalf("decode shells: %v (%s)", err, shellsRaw)
	}
}
