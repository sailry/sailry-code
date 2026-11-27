package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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

type targetRef struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
}

func createSessionCommand(project protocol.ProjectID, config *view.SessionConfig) (protocol.Command, error) {
	var ref *protocol.ProjectID
	if project != (protocol.ProjectID{}) {
		ref = &project
	}
	return nodeCommand("create_session", struct {
		Project *protocol.ProjectID `json:"project"`
		Config  *view.SessionConfig `json:"config"`
	}{Project: ref, Config: config})
}

func targetCommand(r recipient, session protocol.SessionID, revision uint64) (protocol.Command, error) {
	fields := struct {
		Session  protocol.SessionID `json:"session"`
		Revision uint64             `json:"expected_revision"`
		Team     *targetRef         `json:"team,omitempty"`
		Roles    []targetRef        `json:"roles,omitempty"`
	}{Session: session, Revision: revision}
	switch r.Group {
	case "team":
		fields.Team = &r.ref
		return nodeCommand("set_session_team", fields)
	case "role":
		fields.Roles = []targetRef{r.ref}
		return nodeCommand("set_session_roles", fields)
	default:
		return protocol.Command{}, errors.New("invalid assistant conversation recipient")
	}
}

func configured(session view.Session, r recipient) bool {
	switch r.Group {
	case "team":
		return session.Roles.Team != nil && session.Roles.Team.ID.String() == r.ref.ID
	case "role":
		return session.Roles.Team == nil && len(session.Roles.Profiles) == 1 && session.Roles.Profiles[0].ID.String() == r.ref.ID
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

// advanceConversation creates an empty session and then captures a team or a
// single-role roster through the Node. It never queues a message. A failed
// second operation leaves the created session linked but unavailable to send.
func advanceConversation(ctx context.Context, services view.Services, store *service.Store, b service.Binding, r recipient, current view.Session, config *view.SessionConfig) error {
	if b.Ready {
		return nil
	}
	if b.Pending != nil {
		next, session, err := resolveConversation(ctx, services, store, b, r)
		if err != nil || next.Ready {
			return err
		}
		b, current = next, session
	}
	if b.Session == (protocol.SessionID{}) {
		command, err := createSessionCommand(b.Project, config)
		if err != nil {
			return err
		}
		next, session, err := sendConversationCommand(ctx, services, store, b, r, command)
		if err != nil || next.Ready {
			return err
		}
		b, current = next, session
	}
	if current.ID != b.Session || !inProject(current, b.Project) {
		return errors.New("the assistant conversation is not available on this Node")
	}
	command, err := targetCommand(r, b.Session, current.Revision)
	if err != nil {
		return err
	}
	_, _, err = sendConversationCommand(ctx, services, store, b, r, command)
	return err
}

func sendConversationCommand(ctx context.Context, services view.Services, store *service.Store, b service.Binding, r recipient, command protocol.Command) (service.Binding, view.Session, error) {
	request := services.Prepare(command)
	pending := b
	pending.Pending = &request
	if err := store.SaveBinding(b, pending); err != nil {
		return b, view.Session{}, err
	}
	out, err := services.Execute(ctx, request)
	if err != nil {
		if ctx.Err() != nil {
			return pending, view.Session{}, err
		}
		return resolveConversation(ctx, services, store, pending, r)
	}
	return saveConversationResult(store, pending, r, out)
}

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

type preview struct {
	Session protocol.SessionID `json:"session"`
	Text    *string            `json:"text"`
}

func readPreviews(ctx context.Context, services view.Services, sessions []protocol.SessionID) (map[protocol.SessionID]string, error) {
	values := make(map[protocol.SessionID]string, len(sessions))
	for batch := range slices.Chunk(sessions, 8) {
		command, err := nodeCommand("read_activity", struct {
			Sessions []protocol.SessionID `json:"sessions"`
		}{batch})
		if err != nil {
			return nil, err
		}
		out, err := services.Execute(ctx, services.Prepare(command))
		if err != nil {
			return nil, err
		}
		if out.Kind != "activity" {
			return nil, errors.New("activity preview response expected")
		}
		body, err := json.Marshal(out.Data)
		if err != nil {
			return nil, err
		}
		var received []preview
		if err := json.Unmarshal(body, &received); err != nil {
			return nil, err
		}
		for _, row := range received {
			if row.Text != nil && slices.Contains(batch, row.Session) {
				values[row.Session] = strings.Join(strings.Fields(*row.Text), " ")
			}
		}
	}
	return values, nil
}
