package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestStartUsesNodeTeamAndDoesNotSendMessage(t *testing.T) {
	store := service.NewStore(t.TempDir())
	scope := service.Scope{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Target: "team:release"}
	r := recipient{recipientRow: recipientRow{Group: "team"}, ref: targetRef{protocol.SessionID{4}.String(), 9}}
	created := view.Session{ID: protocol.SessionID{3}, Project: &scope.Project, Revision: 1}
	configured := created
	configured.Revision++
	if err := json.Unmarshal([]byte(`{"id":"`+r.ref.ID+`","revision":9}`), &configured.Roles.Team); err != nil {
		t.Fatal(err)
	}
	services := view.Services{Node: scope.Node}
	var sent []string
	services.Prepare = func(command protocol.Command) protocol.Request {
		return protocol.Request{ID: protocol.RequestID{byte(len(sent) + 1)}, Target: scope.Node, Command: command}
	}
	services.Execute = func(_ context.Context, request protocol.Request) (protocol.Output, error) {
		_, bindings, err := store.Read()
		if err != nil || len(bindings) != 1 || bindings[0].Pending == nil || bindings[0].Pending.ID != request.ID || bindings[0].Ready {
			t.Fatalf("request was not saved before execution: %+v, %v", bindings, err)
		}
		sent = append(sent, request.Command.Kind)
		switch request.Command.Kind {
		case "create_session":
			return protocol.Output{Kind: "session", Data: &created}, nil
		case "set_session_team":
			return protocol.Output{Kind: "session", Data: configured}, nil
		default:
			t.Fatalf("unexpected request %s", request.Command.Kind)
			return protocol.Output{}, nil
		}
	}
	if err := advanceConversation(t.Context(), services, store, service.Binding{Scope: scope}, r, view.Session{}, nil); err != nil {
		t.Fatal(err)
	}
	_, bindings, err := store.Read()
	if err != nil || len(sent) != 2 || len(bindings) != 1 || !bindings[0].Ready || bindings[0].Session != created.ID || bindings[0].Pending != nil {
		t.Fatalf("conversation not committed: %+v, %v, requests %v", bindings, err, sent)
	}
}

func TestUncertainConversationChecksOriginalRequestWithoutReplaying(t *testing.T) {
	store := service.NewStore(t.TempDir())
	scope := service.Scope{Node: protocol.NodeID{1}, Target: sailry}
	session := view.Session{ID: protocol.SessionID{3}, Revision: 1}
	var sent, resolved int
	id := protocol.RequestID{7}
	services := view.Services{Node: scope.Node}
	services.Prepare = func(command protocol.Command) protocol.Request {
		return protocol.Request{ID: id, Target: scope.Node, Command: command}
	}
	services.Execute = func(context.Context, protocol.Request) (protocol.Output, error) {
		sent++
		return protocol.Output{}, errors.New("transport interrupted")
	}
	services.Resolve = func(_ context.Context, request protocol.Request) (view.Receipt, error) {
		resolved++
		if request.ID != id || request.Target != scope.Node {
			t.Fatalf("inspected a different request: %v", request.ID)
		}
		if resolved == 1 {
			return view.Receipt{State: "pending"}, nil
		}
		return view.Receipt{State: "applied", Output: protocol.Output{Kind: "session", Data: session}}, nil
	}
	if err := advanceConversation(t.Context(), services, store, service.Binding{Scope: scope}, recipient{}, view.Session{}, nil); err == nil {
		t.Fatal("uncertain request reported as complete")
	}
	_, bindings, err := store.Read()
	if err != nil || len(bindings) != 1 || bindings[0].Pending == nil || bindings[0].Ready {
		t.Fatalf("uncertain receipt was not preserved: %+v, %v", bindings, err)
	}
	if err := advanceConversation(t.Context(), services, store, bindings[0], recipient{}, view.Session{}, nil); err != nil {
		t.Fatal(err)
	}
	_, bindings, err = store.Read()
	if err != nil || sent != 1 || resolved != 2 || !bindings[0].Ready || bindings[0].Session != session.ID {
		t.Fatalf("recovery sent %d requests and resolved %d: %+v, %v", sent, resolved, bindings, err)
	}
}

func TestRoleCommandChecksRosterAndProject(t *testing.T) {
	role := recipient{recipientRow: recipientRow{Group: "role"}, ref: targetRef{protocol.SessionID{1}.String(), 4}}
	session := view.Session{ID: protocol.SessionID{2}, Revision: 3}
	command, err := targetCommand(role, session.ID, session.Revision)
	if err != nil || command.Kind != "set_session_roles" {
		t.Fatalf("role command = %+v, %v", command, err)
	}
	if configured(session, role) {
		t.Fatal("unconfigured session matched a named role")
	}
	if _, err := sessionOutput(protocol.Output{Kind: "session", Data: session}, service.Scope{Project: protocol.ProjectID{4}}); err == nil {
		t.Fatal("accepted an unscoped session for a project-bound target")
	}
}
