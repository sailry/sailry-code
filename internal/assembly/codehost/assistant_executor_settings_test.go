package codehost_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestExecutorProtectsAssistantSettingsBeforeModuleDispatch(t *testing.T) {
	executor := nodetest.Start(t, filepath.Join(t.TempDir(), "executor"), nil, node.Options{Headless: true, Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = executor.Stop(context.Background()) })
	for _, action := range []string{"source_save", "source_delete", "set_contact_permission"} {
		_, fault := callAssistantBoard[any](t, executor, action, protocol.ProjectID{}, nil)
		nodetest.RequireFault(t, action, fault, protocol.ErrorCodePermissionDenied, "change executor settings on the paired desktop")
	}
	for _, action := range []string{"channel_qr_start", "channel_qr_status"} {
		_, fault := callAssistantBoard[any](t, executor, action, protocol.ProjectID{}, nil)
		nodetest.RequireFault(t, action, fault, protocol.ErrorCodeInvalidRequest, "invalid "+action+" payload")
	}
	if _, fault := callAssistantBoard[any](t, executor, "command_center_list", protocol.ProjectID{}, nil); fault != nil {
		t.Fatal(fault)
	}
}
