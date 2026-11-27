package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type nodeWorkKey struct {
	node protocol.NodeID
	id   protocol.RequestID
}

func (data *storeData) indexNodeWork(item Item) error {
	if item.WorkID == (protocol.RequestID{}) {
		if item.WorkRevision != 0 || item.PendingStart != "" {
			return errors.New("missing stable task ID")
		}
		return nil
	}
	key := nodeWorkKey{item.Node, item.WorkID}
	if key.node == (protocol.NodeID{}) || data.workIDs[key] != 0 {
		return ErrAssignmentConflict
	}
	if item.PendingStart != "" {
		if item.Assignment != (protocol.SessionID{}) {
			return errors.New("task has both a pending start and an execution")
		}
		if _, _, err := decodeTaskStart(item.PendingStart, key, item.Project); err != nil {
			return err
		}
	}
	data.workIDs[key] = item.ID
	return nil
}

// BeginStart persists the original prepared request before sending it. An
// unconfirmed start must be inspected using that request, never a new ID.
func (s *Store) BeginStart(id, revision uint64, draft Draft, key protocol.RequestID, req protocol.Request) (Item, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return Item{}, err
	}
	identity := nodeWorkKey{draft.Node, key}
	_, owner, err := decodeTaskStart(string(raw), identity, draft.Project)
	if err != nil {
		return Item{}, err
	}
	if owner != strings.TrimSpace(draft.Owner) {
		return Item{}, errors.New("task start must match the primary execution owner")
	}
	return s.update(id, revision, func(data *storeData, item *Item) (TaskRecord, error) {
		if item.Node != draft.Node || item.PendingStart != "" || item.Assignment != (protocol.SessionID{}) ||
			(item.Status != Todo && item.Status != InProgress) {
			return TaskRecord{}, errors.New("task cannot start this execution")
		}
		if bound := data.workIDs[identity]; bound != 0 && bound != id || item.WorkID != (protocol.RequestID{}) && item.WorkID != key {
			return TaskRecord{}, ErrAssignmentConflict
		}
		if item.executionProjectLocked() && item.Project != draft.Project {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		record := TaskRecord{Kind: RecordStartIntent, Owner: owner, PreviousOwner: item.Owner, Status: item.Status, WorkID: key}
		item.Project, item.Owner, item.WorkID, item.PendingStart = draft.Project, owner, key, string(raw)
		return record, nil
	})
}

func decodeTaskStart(raw string, key nodeWorkKey, project protocol.ProjectID) (*protocol.StartProjectTaskInput, string, error) {
	var req protocol.Request
	if err := json.Unmarshal([]byte(raw), &req); err != nil {
		return nil, "", fmt.Errorf("invalid prepared task start: %w", err)
	}
	input, ok := req.Command.Data.(*protocol.StartProjectTaskInput)
	if key.node == (protocol.NodeID{}) || key.id == (protocol.RequestID{}) || project == (protocol.ProjectID{}) ||
		req.ID == (protocol.RequestID{}) || req.Version == 0 || req.Target != key.node || req.Plugin != nil || req.Command.Kind != "start_project_task" ||
		!ok || input == nil || input.Task == nil || *input.Task != key.id || input.Project != project || strings.TrimSpace(input.Message) == "" {
		return nil, "", errors.New("prepared task start does not match the work item")
	}
	owner, err := nodeWorkOwner(input.Team, input.Role)
	if err != nil || owner == "" || input.Team != nil && (input.Team.Revision == nil || *input.Team.Revision == 0) ||
		input.Role != nil && input.Role.Revision == 0 {
		return nil, "", errors.New("prepared task start requires a revision-bound team or role")
	}
	return input, owner, nil
}

// ClearStart releases the exact pending request after the Node confirms a
// failure. A transport error or an unknown result does not authorize clearing.
func (s *Store) ClearStart(id uint64, pending string) error {
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	item, err := data.item(id)
	if err != nil {
		return err
	}
	if pending == "" || item.PendingStart != pending {
		return nil
	}
	record := TaskRecord{Kind: RecordStartFailed, Status: item.Status, WorkID: item.WorkID}
	item.PendingStart = ""
	// Keep confirmed Node work (for example, an existing Bot todo), not a
	// project lock reserved only for a start that definitively had no effect.
	if item.WorkRevision == 0 {
		item.WorkID = protocol.RequestID{}
	}
	_, err = s.commitItem(data, item, record)
	return err
}

// ImportNodeWork merges a batch by stable Node work ID, or by the exact active
// child of a legacy card. Neither titles nor a conversation reference identify
// a task. The batch is saved once; a conflicting row leaves all cards intact.
func (s *Store) ImportNodeWork(node protocol.NodeID, rows []protocol.ProjectTaskWork) error {
	if len(rows) == 0 {
		return nil
	}
	if node == (protocol.NodeID{}) {
		return errors.New("task Node is required")
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	changed := false
	for n, work := range rows {
		merged, err := data.mergeNodeWork(node, work)
		if err != nil {
			return fmt.Errorf("task work at position %d: %w", n+1, err)
		}
		changed = changed || merged
	}
	if !changed {
		return nil
	}
	return s.save(data)
}

func (data *storeData) mergeNodeWork(node protocol.NodeID, work protocol.ProjectTaskWork) (bool, error) {
	key := nodeWorkKey{node, work.ID}
	parent, child, owner, err := readNodeWork(work)
	if err != nil {
		return false, err
	}
	id := data.workIDs[key]
	if assigned := data.assignments[assignmentKey{node, child}]; assigned != 0 {
		item := &data.Items[assigned-1]
		if (id != 0 && id != assigned) || item.Assignment != child || (item.WorkID != (protocol.RequestID{}) && item.WorkID != work.ID) {
			return false, ErrAssignmentConflict
		}
		id = assigned
	}
	if id == 0 {
		id = uint64(len(data.Items)) + 1
		data.Items = append(data.Items, Item{
			ID: id, Node: node, Project: work.Project, Title: strings.TrimSpace(work.Title),
			Description: work.Message, Status: Todo, CreatedAt: work.CreatedAt,
		})
	}
	item := &data.Items[id-1]
	if err := checkNodeWorkIdentity(*item, work, parent, child); err != nil {
		return false, err
	}
	if work.Revision <= item.WorkRevision {
		// Backfill metadata for the exact bound execution without replaying
		// the observation or adding a task history entry.
		if work.Revision == item.WorkRevision && child != (protocol.SessionID{}) &&
			item.Assignment == child && item.WorkExecutor == "" && owner != "" {
			item.WorkExecutor = owner
			return true, nil
		}
		return false, nil
	}
	if item.PendingStart != "" {
		input, _, err := decodeTaskStart(item.PendingStart, key, item.Project)
		if err != nil {
			return false, err
		}
		if child == (protocol.SessionID{}) || !matchesTaskStart(input, work) {
			return false, ErrAssignmentConflict
		}
		item.PendingStart = ""
	}

	old := *item
	manual := false
	var decision TaskRecord
	if old.Revision != 0 {
		_, manual, decision = data.executionCursor(id)
	}
	item.WorkID, item.WorkRevision = work.ID, work.Revision
	// A projectless Node todo can lag behind a user's local selection.
	if work.Project != (protocol.ProjectID{}) {
		item.Project = work.Project
	}
	item.Session, item.Assignment = parent, child
	if child != (protocol.SessionID{}) && (old.Assignment != child || old.WorkExecutor == "") {
		item.WorkExecutor = owner
	}
	if work.Turn != nil {
		item.WorkTurn = *work.Turn
	}
	if child != (protocol.SessionID{}) && item.ExecutionState == "" {
		item.ExecutionState = ExecutionLinked
	}
	if manual && newReportAfterReturn(old, decision, work) {
		manual = false
		if item.ExecutionState == ExecutionDelivered {
			item.ExecutionState = ExecutionLinked
		}
	}
	if !manual && item.Status != Done && item.Status != InReview {
		applyNodeWork(item, work, owner)
	}
	if child != (protocol.SessionID{}) && !data.indexAssignment(*item, child, parent) {
		return false, ErrAssignmentConflict
	}
	data.workIDs[key] = id
	record := TaskRecord{
		Kind: RecordNodeWork, Status: item.Status, PreviousStatus: old.Status, Owner: item.Owner, PreviousOwner: old.Owner,
		Session: parent, Assignment: child, WorkID: work.ID, WorkRevision: work.Revision, WorkState: work.State,
		Text: strings.TrimSpace(work.Detail), At: work.UpdatedAt, State: item.ExecutionState,
	}
	if work.ReportTurn != nil {
		record.ReportTurn, record.ReportTurnStartedAt = *work.ReportTurn, work.ReportTurnStartedAt
	}
	if old.Session != parent {
		record.PreviousSession = old.Session
	}
	if err := data.recordChange(item, record); err != nil {
		return false, err
	}
	return true, nil
}

func readNodeWork(work protocol.ProjectTaskWork) (parent, child protocol.SessionID, owner string, err error) {
	if work.ID == (protocol.RequestID{}) || work.Revision == 0 || strings.TrimSpace(work.Title) == "" {
		return parent, child, "", errors.New("stable task ID, revision and title are required")
	}
	if work.Source != nil {
		parent = *work.Source
		if parent == (protocol.SessionID{}) {
			return parent, child, "", errors.New("work source is invalid")
		}
	}
	if work.Session != nil {
		child = *work.Session
		if child == (protocol.SessionID{}) || child == parent {
			return parent, child, "", errors.New("work session is invalid")
		}
	}
	switch work.State {
	case protocol.ProjectTaskWorkTodo:
		if child != (protocol.SessionID{}) {
			return parent, child, "", errors.New("a Node todo cannot have an execution session")
		}
	case protocol.ProjectTaskWorkQueued, protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkSubmitted:
		if work.Project == (protocol.ProjectID{}) || child == (protocol.SessionID{}) {
			return parent, child, "", errors.New("executing work requires a project and work session")
		}
		if (work.State == protocol.ProjectTaskWorkNeedsInput || work.State == protocol.ProjectTaskWorkSubmitted) && strings.TrimSpace(work.Detail) == "" {
			return parent, child, "", errors.New("a blocker or delivery requires report text")
		}
	default:
		return parent, child, "", errors.New("unknown task work state")
	}
	if work.Turn != nil && (*work.Turn == (protocol.TurnID{}) || child == (protocol.SessionID{})) {
		return parent, child, "", errors.New("original dispatch turn is invalid")
	}
	if work.ModelExecutor {
		if work.Team != nil || work.Role != nil || child == (protocol.SessionID{}) {
			return parent, child, "", errors.New("invalid model executor for task work")
		}
		return parent, child, OwnerModel, nil
	}
	owner, err = nodeWorkOwner(work.Team, work.Role)
	return parent, child, owner, err
}

func nodeWorkOwner(team *protocol.TeamSelection, role *protocol.RoleReference) (string, error) {
	switch {
	case team != nil && role != nil:
		return "", errors.New("task work has more than one primary recipient")
	case team != nil:
		if team.ID != (protocol.TeamID{}) {
			return "team:" + team.ID.String(), nil
		}
	case role != nil:
		if role.ID != (protocol.RoleReference{}).ID {
			return "role:" + role.ID.String(), nil
		}
	default:
		return "", nil
	}
	return "", errors.New("invalid task work owner")
}

func checkNodeWorkIdentity(item Item, work protocol.ProjectTaskWork, parent, child protocol.SessionID) error {
	if work.Project != (protocol.ProjectID{}) && item.Project != work.Project &&
		(item.Project != (protocol.ProjectID{}) || item.executionProjectLocked()) {
		return ErrExecutionProjectLocked
	}
	switch {
	case item.WorkRevision != 0:
		if item.Session != parent {
			return ErrAssignmentConflict
		}
	case item.Assignment != (protocol.SessionID{}):
		if item.Session != (protocol.SessionID{}) && item.Session != parent {
			return ErrAssignmentConflict
		}
	case item.PendingStart != "":
		// A fresh Desktop request has no originating discussion. A Bot todo
		// started from Desktop already has a confirmed source, handled above.
		if parent != (protocol.SessionID{}) {
			return ErrAssignmentConflict
		}
	}
	if item.WorkTurn != (protocol.TurnID{}) && work.Turn != nil && item.WorkTurn != *work.Turn {
		return ErrAssignmentConflict
	}
	if item.Assignment != (protocol.SessionID{}) && item.Assignment != child {
		// An older snapshot of a Bot todo predates its now-bound execution.
		if child != (protocol.SessionID{}) || work.Revision >= item.WorkRevision {
			return ErrAssignmentConflict
		}
	}
	return nil
}

func matchesTaskStart(input *protocol.StartProjectTaskInput, work protocol.ProjectTaskWork) bool {
	if work.Message != input.Message || input.Worktree != nil && work.Worktree != *input.Worktree ||
		strings.TrimSpace(input.Title) != "" && work.Title != strings.TrimSpace(input.Title) {
		return false
	}
	if input.Role != nil {
		return work.Team == nil && work.Role != nil && *input.Role == *work.Role
	}
	return input.Team != nil && work.Role == nil && work.Team != nil && input.Team.ID == work.Team.ID &&
		input.Team.Revision != nil && work.Team.Revision != nil && *input.Team.Revision == *work.Team.Revision
}

// Only an explicit report from a new turn in the bound execution can resume
// returned work. A later report timestamp or revision alone is not evidence
// that a user started a new turn after returning the task.
func newReportAfterReturn(item Item, decision TaskRecord, work protocol.ProjectTaskWork) bool {
	if decision.Kind != RecordReturned || decision.At <= 0 || item.Status != InProgress || item.Delivery == "" ||
		item.Assignment == (protocol.SessionID{}) || work.Session == nil || item.Assignment != *work.Session ||
		work.ReportTurn == nil || work.ReportTurnStartedAt <= decision.At {
		return false
	}
	turn := *work.ReportTurn
	if turn == (protocol.TurnID{}) || turn == item.WorkTurn || turn == item.WorkDeliveryTurn || work.Turn != nil && turn == *work.Turn {
		return false
	}
	switch work.State {
	case protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkSubmitted:
		return true
	default:
		return false
	}
}

func applyNodeWork(item *Item, work protocol.ProjectTaskWork, owner string) {
	if item.Owner == "" {
		item.Owner = owner
	}
	if item.ExecutionState == ExecutionDelivered {
		return
	}
	detail := strings.TrimSpace(work.Detail)
	switch work.State {
	case protocol.ProjectTaskWorkQueued:
		if item.ExecutionState == ExecutionLinked {
			item.ExecutionState = ExecutionQueued
		}
	case protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput:
		if item.Owner == "" {
			return
		}
		item.Status, item.ExecutionState, item.NeedsInput = InProgress, ExecutionStarted, ""
		if work.State == protocol.ProjectTaskWorkNeedsInput {
			item.NeedsInput = detail
		} else if detail != "" {
			item.Progress = detail
		}
	case protocol.ProjectTaskWorkSubmitted:
		item.Status, item.ExecutionState, item.Delivery, item.NeedsInput, item.ReviewNote = InReview, ExecutionDelivered, detail, "", ""
		item.WorkDeliveryTurn = item.WorkTurn
		if work.ReportTurn != nil && *work.ReportTurn != (protocol.TurnID{}) {
			item.WorkDeliveryTurn = *work.ReportTurn
		}
	}
}
