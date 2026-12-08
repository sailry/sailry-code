package tasks

import (
	"errors"
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Scope is a recipient within one execution Node and optional project.
type Scope struct {
	Node    protocol.NodeID    `json:"node"`
	Project protocol.ProjectID `json:"project,omitzero"`
	Target  string             `json:"target"`
}

// Binding refers to a real Node session. A pending request is saved before
// submission so reopening the page can inspect that request without replaying it.
type Binding struct {
	Scope
	Session protocol.SessionID `json:"session,omitzero"`
	Ready   bool               `json:"ready"`
	Pending *protocol.Request  `json:"pending,omitempty"`
}

func (b Binding) valid() bool {
	if b.Node == (protocol.NodeID{}) || strings.TrimSpace(b.Target) == "" {
		return false
	}
	hasSession := b.Session != (protocol.SessionID{})
	if b.Ready {
		return hasSession && b.Pending == nil
	}
	if b.Pending == nil {
		return true
	}
	if b.Pending.ID == (protocol.RequestID{}) || b.Pending.Target != b.Node {
		return false
	}
	switch b.Pending.Command.Kind {
	case "create_session":
		return !hasSession
	case "set_session_team", "set_session_roles":
		return hasSession
	default:
		return false
	}
}

func (b Binding) pendingID() protocol.RequestID {
	if b.Pending == nil {
		return protocol.RequestID{}
	}
	return b.Pending.ID
}

// Read projects one consistent view of the local board and recipient bindings.
func (s *Store) Read() ([]Item, []Binding, error) {
	items, bindings, _, err := s.ReadWithGroups()
	return items, bindings, err
}

// ReadWithGroups also includes saved group definitions in creation order.
func (s *Store) ReadWithGroups() ([]Item, []Binding, []Group, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, nil, nil, err
	}
	items := slices.Clone(data.Items)
	bindings := slices.Clone(data.Bindings)
	groups := make([]Group, len(data.Groups))
	for i, g := range data.Groups {
		groups[i] = g
		groups[i].Members = slices.Clone(g.Members)
	}
	return items, bindings, groups, nil
}

// SaveBinding is conditional so two windows cannot create distinct sessions
// for the same recipient and project at the same time.
func (s *Store) SaveBinding(previous, next Binding) error {
	if previous.Scope != next.Scope || !next.valid() {
		return errors.New("invalid assistant conversation binding")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(data.Bindings, func(b Binding) bool { return b.Scope == next.Scope })
	current := Binding{Scope: next.Scope}
	if i >= 0 {
		current = data.Bindings[i]
	}
	if previous.Session != current.Session || previous.Ready != current.Ready || previous.pendingID() != current.pendingID() {
		return ErrRevisionConflict
	}
	if next.Session == (protocol.SessionID{}) && next.Pending == nil {
		if i < 0 {
			return nil
		}
		data.Bindings = slices.Delete(data.Bindings, i, i+1)
	} else if i < 0 {
		data.Bindings = append(data.Bindings, next)
	} else {
		data.Bindings[i] = next
	}
	return s.save(data)
}
