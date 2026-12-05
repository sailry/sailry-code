package databasesnode_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	databasesnode "github.com/sailry/sailry-code/modules/code/databases/node"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/process"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	protocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestDatabasesNativeModuleCallCancel(t *testing.T) {
	t.Parallel()
	environment := process.NewEnvironment(os.Environ())
	owner, err := native.StartWithOptions(t.Context(), filepath.Join(t.TempDir(), "profile"), native.Options{
		Assembly:    native.Assembly{Modules: []native.Module{databasesnode.Module()}},
		Environment: &environment,
		MCP:         sdktest.MCPOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	target := nativeprotocol.NewRequestID()
	input, err := json.Marshal(nativeprotocol.CommandCancelDatabasePayload{Request: target})
	if err != nil {
		t.Fatal(err)
	}
	out := nodetest.Command(t, owner, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module: "databases",
			Action: "cancel_database",
			Scope:  nativeprotocol.NativeModuleScopeProfile,
			Input:  input,
		},
	})
	res, ok := out.Data.(*nativeprotocol.NativeModuleResult)
	if !ok || res == nil {
		t.Fatalf("unexpected output type %T", out.Data)
	}
	var payload nativeprotocol.OutputDatabaseCancelledPayload
	if err := json.Unmarshal(res.Output, &payload); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if payload.Request != target {
		t.Fatalf("cancelled request = %v, want %v", payload.Request, target)
	}
}
