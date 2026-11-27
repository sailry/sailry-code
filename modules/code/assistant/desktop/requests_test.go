package desktop

import (
	"context"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestLegacyUncertainConversationChecksOriginalRequestWithoutReplaying(t *testing.T) {
	store := service.NewStore(t.TempDir())
	scope := service.Scope{Node: protocol.NodeID{1}, Target: sailry}
	session := view.Session{ID: protocol.SessionID{3}, Revision: 1}
	command, err := nodeCommand("create_session", map[string]any{"project": nil, "config": nil})
	if err != nil {
		t.Fatal(err)
	}
	id := protocol.RequestID{7}
	original := protocol.Request{ID: id, Target: scope.Node, Command: command}
	pending := service.Binding{Scope: scope, Pending: &original}
	if err := store.SaveBinding(service.Binding{Scope: scope}, pending); err != nil {
		t.Fatal(err)
	}
	var resolved int
	services := view.Services{Node: scope.Node}
	services.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		t.Fatal("legacy recovery resent a request")
		return protocol.Output{}, nil
	}
	services.Resolve = func(_ context.Context, request protocol.Request) (view.Receipt, error) {
		resolved++
		if request.ID != id || request.Target != scope.Node || request.Command.Kind != command.Kind {
			t.Fatalf("inspected a different request: %+v", request)
		}
		if resolved == 1 {
			return view.Receipt{State: "pending"}, nil
		}
		return view.Receipt{State: "applied", Output: protocol.Output{Kind: "session", Data: session}}, nil
	}
	if _, _, err := resolveConversation(t.Context(), services, store, pending, recipient{}); err == nil {
		t.Fatal("uncertain request reported as complete")
	}
	_, bindings, err := store.Read()
	if err != nil || len(bindings) != 1 || bindings[0].Pending == nil || bindings[0].Pending.ID != id || bindings[0].Ready {
		t.Fatalf("uncertain receipt was not preserved: %+v, %v", bindings, err)
	}
	if _, _, err := resolveConversation(t.Context(), services, store, bindings[0], recipient{}); err != nil {
		t.Fatal(err)
	}
	_, bindings, err = store.Read()
	if err != nil || resolved != 2 || len(bindings) != 1 || !bindings[0].Ready || bindings[0].Session != session.ID {
		t.Fatalf("recovery resolved %d requests: %+v, %v", resolved, bindings, err)
	}
}

func TestConversationResultChecksRosterAndProject(t *testing.T) {
	role := recipient{recipientRow: recipientRow{Group: "role"}}
	session := view.Session{ID: protocol.SessionID{2}, Revision: 3}
	if configured(session, role) {
		t.Fatal("unconfigured session matched a named role")
	}
	if _, err := sessionOutput(protocol.Output{Kind: "session", Data: session}, service.Scope{Project: protocol.ProjectID{4}}); err == nil {
		t.Fatal("accepted an unscoped session for a project-bound target")
	}
}
