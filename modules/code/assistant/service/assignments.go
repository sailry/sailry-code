package assistant

import (
	"errors"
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

func (k assignmentKey) validFor(parent protocol.SessionID, allowNoSource bool) bool {
	return k.node != (protocol.NodeID{}) && k.child != (protocol.SessionID{}) && (allowNoSource || parent != (protocol.SessionID{})) && parent != k.child
}

// ErrAssignmentConflict indicates that the execution has already been used by
// another item, or is a retired execution of this item.
var ErrAssignmentConflict = errors.New("execution is already linked to a work item")

func (data *storeData) indexAssignment(item Item, child, parent protocol.SessionID) bool {
	key := assignmentKey{item.Node, child}
	// Saved cards may know the exact child without an originating discussion.
	// Legacy import and manual linking still validate new associations.
	if owner := data.assignments[key]; !key.validFor(parent, true) || owner != 0 && owner != item.ID {
		return false
	}
	data.assignments[key] = item.ID
	return true
}

// LinkAssignment attaches an independent dispatch to an existing work item,
// without changing its owner or workflow status. The caller resolves the
// dispatch under Node; a plain conversation or delegated child is not one.
// Replacing an execution retains its history and reserves its identity so an
// old dispatch notification cannot create another card.
func (s *Store) LinkAssignment(id, revision uint64, a Assignment) (Item, error) {
	key := assignmentKey{a.Node, a.Child}
	return s.update(id, revision, func(data *storeData, item *Item) (TaskRecord, error) {
		if !key.validFor(a.Session, item.WorkID != (protocol.RequestID{})) {
			return TaskRecord{}, errors.New("invalid work item execution")
		}
		if item.Node != (protocol.NodeID{}) && item.Node != a.Node {
			return TaskRecord{}, errors.New("execution is outside the work item node")
		}
		if item.Project != a.Project && (item.Project != (protocol.ProjectID{}) || item.executionProjectLocked()) {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		if owner := data.assignments[key]; owner != 0 {
			if owner != item.ID || item.Assignment != a.Child {
				return TaskRecord{}, ErrAssignmentConflict
			}
			if item.Session != a.Session {
				return TaskRecord{}, errors.New("cannot change the source of an existing execution")
			}
			// Replaying the active association cannot reset its event cursor or
			// the authority of recorded user decisions.
			return TaskRecord{}, nil
		}
		if item.WorkID != (protocol.RequestID{}) || item.PendingStart != "" {
			return TaskRecord{}, ErrAssignmentConflict
		}
		record := TaskRecord{
			Kind: RecordExecutionLinked, Session: a.Session, Assignment: a.Child,
			PreviousSession: item.Session, PreviousAssignment: item.Assignment,
		}
		item.Node, item.Project = a.Node, a.Project
		item.Session, item.Assignment, item.ExecutionState = a.Session, a.Child, ExecutionLinked
		item.WorkExecutor = "" // An assignment link alone has no confirmed dispatch target.
		return record, nil
	})
}

// ImportAssignments appends a Todo item for each newly observed (Node, Child)
// in input order. Replaying an assignment preserves the original card, even
// after it has been replaced by another execution.
func (s *Store) ImportAssignments(assignments []Assignment) error {
	if len(assignments) == 0 {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	originalCount := len(data.Items)
	for i, a := range assignments {
		key := assignmentKey{a.Node, a.Child}
		title := strings.TrimSpace(a.Title)
		if !key.validFor(a.Session, false) || title == "" {
			return fmt.Errorf("invalid assignment at position %d", i+1)
		}
		if data.assignments[key] != 0 || data.assignments[assignmentKey{child: a.Child}] != 0 {
			continue
		}
		item := Item{
			ID: data.nextItemID(), Revision: 1, Title: title, Status: Todo,
			Node: a.Node, Project: a.Project, Session: a.Session, Assignment: a.Child, Target: a.Target,
			CreatedAt: a.CreatedAt, UpdatedAt: a.CreatedAt,
		}
		data.Items = append(data.Items, item)
		data.assignments[key] = item.ID
		data.appendRecord(item, TaskRecord{Kind: RecordExecutionLinked, Session: a.Session, Assignment: a.Child})
	}
	if len(data.Items) == originalCount {
		return nil
	}
	return s.save(data)
}
