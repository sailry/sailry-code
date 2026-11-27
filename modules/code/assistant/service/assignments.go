package assistant

import (
	"fmt"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Assignment identifies independent project work accepted by Node. Session is
// the originating discussion and Child is the work session, not a delegated
// agent. CreatedAt is the dispatch time in Unix milliseconds, or zero if unknown.
type Assignment struct {
	Node           protocol.NodeID
	Project        protocol.ProjectID
	Session, Child protocol.SessionID
	Title, Target  string
	CreatedAt      int64
}

type assignmentKey struct {
	node  protocol.NodeID
	child protocol.SessionID
}

func (k assignmentKey) validFor(parent protocol.SessionID) bool {
	return k.node != (protocol.NodeID{}) && k.child != (protocol.SessionID{}) && parent != (protocol.SessionID{}) && parent != k.child
}

// ImportAssignments appends a Todo item for each newly observed (Node, Child)
// in input order. Replaying an assignment preserves the original card.
func (s *Store) ImportAssignments(assignments []Assignment) error {
	if len(assignments) == 0 {
		return nil
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	originalCount := len(data.Items)
	for i, a := range assignments {
		key := assignmentKey{a.Node, a.Child}
		title := strings.TrimSpace(a.Title)
		if !key.validFor(a.Session) || title == "" {
			return fmt.Errorf("invalid assignment at position %d", i+1)
		}
		if data.assignments[key] {
			continue
		}
		data.Items = append(data.Items, Item{
			ID: uint64(len(data.Items)) + 1, Revision: 1, Title: title, Status: Todo,
			Node: a.Node, Project: a.Project, Session: a.Session, Assignment: a.Child, Target: a.Target,
			CreatedAt: a.CreatedAt, UpdatedAt: a.CreatedAt,
		})
		data.assignments[key] = true
	}
	if len(data.Items) == originalCount {
		return nil
	}
	return s.save(data)
}
