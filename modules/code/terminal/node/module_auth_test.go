package terminalnode

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type terminalAuthHost struct {
	node.Host
	nodeID protocol.NodeID
	err    error
	called bool
	gotReq protocol.Request
}

func (h *terminalAuthHost) LocalNodeID() protocol.NodeID { return h.nodeID }
func (h *terminalAuthHost) AuthorizeCommand(_ context.Context, _ protocol.NodeID, req protocol.Request) error {
	h.called = true
	h.gotReq = req
	return h.err
}

type terminalPlainHost struct {
	node.Host
	nodeID protocol.NodeID
}

func (h *terminalPlainHost) LocalNodeID() protocol.NodeID { return h.nodeID }

func TestTerminalServiceCallEnforcesCommandAuthorization(t *testing.T) {
	handle := &serviceHandle{}
	caller := protocol.NodeID{2}
	local := protocol.NodeID{1}
	call := protocol.NativeModuleCall{
		Module: "terminal",
		Scope:  protocol.NativeModuleScopeProfile,
		Action: "list_shells",
		Input:  json.RawMessage(`{}`),
	}

	// Host without CommandAuthorizer must fail closed.
	plain := &terminalPlainHost{nodeID: local}
	if _, err := handle.Call(sdktest.WithModuleCallEnvironment(t.Context(), plain, ""), caller, protocol.NewRequestID(), call); err == nil {
		t.Fatal("expected Call to fail closed when host lacks CommandAuthorizer")
	}

	// Denied caller must be rejected before ExecuteCommand runs.
	deny := &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "denied"}
	host := &terminalAuthHost{nodeID: local, err: deny}
	_, err := handle.Call(sdktest.WithModuleCallEnvironment(t.Context(), host, ""), caller, protocol.NewRequestID(), call)
	if !host.called || !errors.Is(err, deny) {
		t.Fatalf("expected authorization denial, called=%v err=%v", host.called, err)
	}
	if host.gotReq.Command.Kind != "list_shells" || host.gotReq.Target != local {
		t.Fatalf("unexpected authorized request: %+v", host.gotReq)
	}
}
