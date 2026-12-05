package databasesnode

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type dbAuthHost struct {
	native.Host
	nodeID protocol.NodeID
	err    error
	called bool
	gotReq protocol.Request
}

func (h *dbAuthHost) LocalNodeID() protocol.NodeID { return h.nodeID }
func (h *dbAuthHost) AuthorizeCommand(_ context.Context, _ protocol.NodeID, req protocol.Request) error {
	h.called = true
	h.gotReq = req
	return h.err
}

type dbPlainHost struct {
	native.Host
	nodeID protocol.NodeID
}

func (h *dbPlainHost) LocalNodeID() protocol.NodeID { return h.nodeID }

func TestDatabaseServiceCallEnforcesCommandAuthorization(t *testing.T) {
	handle := &databaseServiceHandle{mod: &module{}}
	caller := protocol.NodeID{2}
	local := protocol.NodeID{1}
	payload, _ := json.Marshal(protocol.CommandCheckDatabasePayload{Profile: protocol.NewDatabaseID()})
	call := protocol.NativeModuleCall{
		Module: "databases",
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "check_database",
		Input:  payload,
	}

	plain := &dbPlainHost{nodeID: local}
	if _, err := handle.Call(sdktest.WithModuleCallEnvironment(t.Context(), plain, ""), caller, protocol.NewRequestID(), call); err == nil {
		t.Fatal("expected Call to fail closed when host lacks CommandAuthorizer")
	}

	deny := &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "denied"}
	host := &dbAuthHost{nodeID: local, err: deny}
	_, err := handle.Call(sdktest.WithModuleCallEnvironment(t.Context(), host, ""), caller, protocol.NewRequestID(), call)
	if !host.called || !errors.Is(err, deny) {
		t.Fatalf("expected authorization denial, called=%v err=%v", host.called, err)
	}
	if host.gotReq.Command.Kind != "check_database" || host.gotReq.Target != local {
		t.Fatalf("unexpected authorized request: %+v", host.gotReq)
	}
}
