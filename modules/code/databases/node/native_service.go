package databasesnode

import (
	"context"
	"encoding/json"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.ModuleServiceProvider = (*module)(nil)

type databaseServiceHandle struct {
	mod *module
}

var _ native.ProfileModuleService = (*databaseServiceHandle)(nil)

func (m *module) OpenModuleService(_ context.Context, _ string) (native.ModuleService, error) {
	return &databaseServiceHandle{mod: m}, nil
}

func (*databaseServiceHandle) AllowProfileScope() bool { return true }

func (*databaseServiceHandle) Close() error { return nil }

func (h *databaseServiceHandle) Call(ctx context.Context, caller protocol.NodeID, requestID protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "databases host is unavailable"}
	}
	var data any
	switch call.Action {
	case "test_database":
		var payload protocol.CommandTestDatabasePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid test_database payload"}
		}
		data = &payload
	case "check_database":
		var payload protocol.CommandCheckDatabasePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid check_database payload"}
		}
		data = &payload
	case "browse_database":
		var payload protocol.CommandBrowseDatabasePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid browse_database payload"}
		}
		data = &payload
	case "query_database":
		var payload protocol.CommandQueryDatabasePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid query_database payload"}
		}
		data = &payload
	case "cancel_database":
		var payload protocol.CommandCancelDatabasePayload
		if err := json.Unmarshal(call.Input, &payload); err != nil {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid cancel_database payload"}
		}
		data = &payload
	default:
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "unknown databases action"}
	}
	req := protocol.Request{
		ID:      requestID,
		Target:  host.LocalNodeID(),
		Command: protocol.Command{Kind: call.Action, Data: data},
	}
	if err := native.AuthorizeCommand(ctx, host, caller, req); err != nil {
		return nil, err
	}
	out, _, err := h.mod.ExecuteCommand(ctx, host, caller, req)
	if err != nil {
		return nil, err
	}
	if out.Data == nil {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(out.Data)
}
