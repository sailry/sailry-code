package tasks

import (
	"errors"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// ExecutionState describes the linked execution, not the item's workflow.
// Legacy links without an observation have no execution state yet.
type ExecutionState string

const (
	ExecutionLinked    ExecutionState = "linked"
	ExecutionQueued    ExecutionState = "queued"
	ExecutionStarted   ExecutionState = "started"
	ExecutionTurnEnded ExecutionState = "turn_ended"
	ExecutionDelivered ExecutionState = "delivered"
)

func (s ExecutionState) observed() bool {
	return s == ExecutionStarted || s == ExecutionTurnEnded || s == ExecutionDelivered
}

func (s ExecutionState) valid() bool {
	return s == ExecutionLinked || s == ExecutionQueued || s.observed()
}

// ExecutionEvent reports an independent dispatch observation. Sequence must
// be nonzero and monotonic within (Node, Child). At is the observation's Unix
// time in milliseconds, if known. ExecutionDelivered is only for explicit
// delivery, never for a completed turn or a session's last reply.
type ExecutionEvent struct {
	Node     protocol.NodeID
	Child    protocol.SessionID
	Sequence uint64
	State    ExecutionState
	Text     string
	At       int64
}

// ApplyExecutionEvent records observations on the active linked execution.
// Stale, duplicate, unlinked, and retired notifications are ignored. The
// caller must resolve independent dispatches under Node before reporting one.
func (s *Store) ApplyExecutionEvent(event ExecutionEvent) error {
	key := assignmentKey{event.Node, event.Child}
	if key.node == (protocol.NodeID{}) || key.child == (protocol.SessionID{}) || event.Sequence == 0 || !event.State.observed() {
		return errors.New("invalid work item execution event")
	}
	text := strings.TrimSpace(event.Text)
	if event.State == ExecutionDelivered && text == "" {
		return errors.New("work item delivery is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	id := data.assignments[key]
	if id == 0 {
		return nil
	}
	item, err := data.item(id)
	if err != nil || item.Assignment != event.Child || item.ExecutionState == ExecutionDelivered {
		return nil
	}
	sequence, manual, _ := data.executionCursor(item)
	if event.Sequence <= sequence {
		return nil
	}
	delivered := false
	item.ExecutionState = event.State
	if !manual {
		switch {
		case event.State == ExecutionStarted && item.Status == Todo && item.Owner != "":
			item.Status = InProgress
		case event.State == ExecutionDelivered && (item.Status == Todo || item.Status == InProgress):
			item.Status, item.Delivery, item.ReviewNote = InReview, text, ""
			item.ReviewCommit = ""
			item.DeliveryVersion++
			data.resetDeliveryCheck(item)
			delivered = true
		}
	}
	if err := data.recordChange(item, TaskRecord{
		Kind: RecordExecutionEvent, State: event.State, Sequence: event.Sequence, At: event.At,
		Session: item.Session, Assignment: item.Assignment, Status: item.Status, Text: text,
	}); err != nil {
		return err
	}
	if delivered {
		data.syncTaskReviewInbox(*item, item.UpdatedAt)
	}
	return s.save(data)
}

// User decisions fence automatic workflow changes for the current execution.
// Linking or explicitly starting a distinct execution opens a new cycle.
// The latest workflow or owner decision is tracked separately: a manual
// start allows normal reports but does not authorize resuming returned work.
func (data *storeData) executionCursor(item *Item) (sequence uint64, manual bool, decision TaskRecord) {
	// Pre-start edits, moves, or owner reassignments happen before the current
	// execution session is first bound onto the card. When Desktop recorded an
	// active RecordStartIntent for item.WorkID, that record already bounds the
	// scan (preserving manual decisions made while PendingStart was in flight
	// across rev 1, 2, ...). For Bot-dispatched executions without an active
	// RecordStartIntent, bound the scan at the first binding record for
	// item.Assignment so pre-start backlog grooming never fences reports.
	boundStart := -1
	if item.Assignment != (protocol.SessionID{}) && !data.hasActiveStartIntent(item.ID, item.WorkID) {
		for i, record := range data.Records {
			if record.ItemID == item.ID && (record.Kind == RecordNodeWork || record.Kind == RecordExecutionLinked) && record.Assignment == item.Assignment {
				boundStart = i
				break
			}
		}
	}
	failedStart := false
	for i := len(data.Records) - 1; i >= 0; i-- {
		if boundStart >= 0 && i < boundStart {
			break
		}
		record := data.Records[i]
		if record.ItemID != item.ID {
			continue
		}
		switch record.Kind {
		case RecordStartFailed:
			if record.WorkID == item.WorkID {
				failedStart = true
			}
		case RecordStartIntent:
			if record.WorkID != (protocol.RequestID{}) && record.WorkID == item.WorkID {
				if !failedStart {
					return sequence, manual, decision
				}
				failedStart = false
			}
		case RecordExecutionLinked, RecordHandoff:
			if record.Assignment == item.Assignment {
				return sequence, manual, decision
			}
		case RecordExecutionEvent:
			if record.Assignment == item.Assignment && sequence == 0 {
				sequence = record.Sequence
			}
		case RecordDelivered, RecordReturned, RecordAccepted:
			if decision.Kind == "" {
				decision = record
			}
			manual = true
		case RecordMoved, RecordEdited, RecordReassigned:
			statusChanged := record.Kind == RecordMoved && record.Status != record.PreviousStatus
			ownerChanged := record.PreviousOwner != record.Owner
			if decision.Kind == "" && (statusChanged || ownerChanged) {
				decision = record
			}
			if statusChanged && (record.PreviousStatus != Todo || record.Status != InProgress) || ownerChanged && record.PreviousOwner != "" {
				manual = true
			}
		}
	}
	return sequence, manual, decision
}

// enteredDoneManually reports whether the latest transition that moved this
// card into Done was a manual column move (RecordMoved) rather than an explicit
// formal acceptance (RecordAccepted), regardless of subsequent owner/title edits.
func (data *storeData) enteredDoneManually(id uint64) bool {
	for i := len(data.Records) - 1; i >= 0; i-- {
		record := data.Records[i]
		if record.ItemID != id || record.Status != Done {
			continue
		}
		switch record.Kind {
		case RecordAccepted:
			return false
		case RecordMoved:
			if record.PreviousStatus != Done {
				return true
			}
		}
	}
	return false
}

func (data *storeData) hasActiveStartIntent(id uint64, workID protocol.RequestID) bool {
	if workID == (protocol.RequestID{}) {
		return false
	}
	failed := false
	for i := len(data.Records) - 1; i >= 0; i-- {
		record := data.Records[i]
		if record.ItemID != id || record.WorkID != workID {
			continue
		}
		switch record.Kind {
		case RecordStartFailed:
			failed = true
		case RecordStartIntent:
			if !failed {
				return true
			}
			failed = false
		}
	}
	return false
}
