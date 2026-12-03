package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The pinned SDK exposes the command envelope but not these core payload
// types. Decode through its protocol codec, as the database workspace does.
func nodeCommand(kind string, data any) (protocol.Command, error) {
	body, err := json.Marshal(struct {
		Kind string `json:"kind"`
		Data any    `json:"data"`
	}{kind, data})
	if err != nil {
		return protocol.Command{}, err
	}
	var command protocol.Command
	if err := json.Unmarshal(body, &command); err != nil {
		return protocol.Command{}, err
	}
	return command, nil
}

func configured(session view.Session, r recipient) bool {
	switch r.Group {
	case "team":
		return session.Roles.Team != nil && session.Roles.Team.ID == r.draft.Team
	case "role":
		return session.Roles.Team == nil && len(session.Roles.Profiles) == 1 && session.Roles.Profiles[0].ID == r.draft.Role
	default:
		return true
	}
}

func sessionOutput(out protocol.Output, scope service.Scope) (view.Session, error) {
	var session view.Session
	switch value := out.Data.(type) {
	case view.Session:
		session = value
	case *view.Session:
		if value != nil {
			session = *value
		}
	}
	if out.Kind != "session" || session.ID == (protocol.SessionID{}) || !inProject(session, scope.Project) {
		return view.Session{}, errors.New("unexpected assistant session result")
	}
	return session, nil
}

// resolveConversation supports requests persisted by the original empty-session flow.
func resolveConversation(ctx context.Context, services view.Services, store *service.Store, b service.Binding, r recipient) (service.Binding, view.Session, error) {
	result, err := services.Resolve(ctx, *b.Pending)
	if err != nil {
		return b, view.Session{}, err
	}
	switch result.State {
	case "applied":
		return saveConversationResult(store, b, r, result.Output)
	case "absent", "failed":
		next := b
		next.Pending = nil
		if err := store.SaveBinding(b, next); err != nil {
			return b, view.Session{}, err
		}
		if result.Fault != nil {
			return next, view.Session{}, errors.New(result.Fault.Message)
		}
		return next, view.Session{}, errors.New("the Node did not create or configure the conversation")
	default:
		return b, view.Session{}, fmt.Errorf("conversation request %s is not confirmed; check its outcome before trying again", b.Pending.ID)
	}
}

func saveConversationResult(store *service.Store, b service.Binding, r recipient, out protocol.Output) (service.Binding, view.Session, error) {
	session, err := sessionOutput(out, b.Scope)
	if err != nil {
		return b, view.Session{}, err
	}
	creating := b.Pending.Command.Kind == "create_session"
	if !creating && (session.ID != b.Session || !configured(session, r)) {
		return b, view.Session{}, errors.New("the Node did not apply the selected conversation recipient")
	}
	next := b
	next.Pending, next.Session, next.Ready = nil, session.ID, !creating || r.Group == ""
	if err := store.SaveBinding(b, next); err != nil {
		return b, view.Session{}, err
	}
	return next, session, nil
}
