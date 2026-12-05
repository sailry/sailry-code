package databasesnode

import (
	"context"
	"reflect"

	databasesservice "github.com/sailry/sailry-code/modules/code/databases/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type databaseOwner struct {
	caller  protocol.NodeID
	request protocol.RequestID
}

type databaseActive struct {
	cancel context.CancelFunc
	plugin *protocol.PluginContext
}

var databaseCommandPolicies = map[string]native.CommandPolicy{
	"test_database":   {},
	"check_database":  {},
	"browse_database": {},
	"query_database":  {},
	"cancel_database": {},
}

func (*module) RegisteredCommands() map[string]native.CommandPolicy {
	return databaseCommandPolicies
}

// ExecuteCommand executes external database operations outside any store writer
// and tracks per-caller active operations for cancellation.
func (m *module) ExecuteCommand(ctx context.Context, host native.Host, caller protocol.NodeID, request protocol.Request) (protocol.Output, []protocol.Event, error) {
	if input, ok := request.Command.Data.(*protocol.CommandCancelDatabasePayload); ok {
		m.mu.Lock()
		active, running := m.active[databaseOwner{caller, input.Request}]
		m.mu.Unlock()
		if running {
			if request.Plugin != nil && !reflect.DeepEqual(request.Plugin, active.plugin) {
				return protocol.Output{}, nil, &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "connection request belongs to another plugin scope"}
			}
			active.cancel()
		}
		return protocol.Output{Kind: "database_cancelled", Data: protocol.OutputDatabaseCancelledPayload{Request: input.Request}}, nil, nil
	}
	prepared, err := host.PrepareDatabaseOperation(ctx, request.Command)
	if err != nil {
		return protocol.Output{}, nil, err
	}
	scoped, cancel := context.WithCancel(ctx)
	owner := databaseOwner{caller, request.ID}
	m.mu.Lock()
	if m.active == nil {
		m.active = map[databaseOwner]databaseActive{}
	}
	m.active[owner] = databaseActive{cancel: cancel, plugin: request.Plugin}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.active, owner)
		m.mu.Unlock()
		cancel()
	}()
	outcome, err := databasesservice.ExecuteOperation(scoped, prepared)
	return protocol.Output{Kind: "database_outcome", Data: outcome}, nil, err
}
