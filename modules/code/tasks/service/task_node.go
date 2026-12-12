package tasks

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
		if item.executionProjectLocked() && (item.Project != draft.Project || item.ExecutionNode != draft.ExecutionNode) {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		record := TaskRecord{Kind: RecordStartIntent, Owner: owner, PreviousOwner: item.Owner, Status: item.Status, WorkID: key}
		item.ExecutionNode, item.ExecutionName = draft.ExecutionNode, draft.ExecutionName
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
	if err != nil || input.Team != nil && (input.Team.Revision == nil || *input.Team.Revision == 0) ||
		input.Role != nil && input.Role.Revision == 0 {
		return nil, "", errors.New("prepared task start requires a revision-bound team or role")
	}
	if owner == "" {
		owner = OwnerModel
	}
	return input, owner, nil
}

// ClearStart releases the exact pending request after the Node confirms a
// failure. A transport error or an unknown result does not authorize clearing.
func (s *Store) ClearStart(id uint64, pending string) error {
	s.lock()
	defer s.unlock()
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
	previous := *item
	record := TaskRecord{Kind: RecordStartFailed, Status: item.Status, WorkID: item.WorkID}
	item.PendingStart = ""
	// Keep an existing work ID, not one reserved solely for the failed start.
	if item.WorkRevision == 0 && !data.hasCreatedWorkID(*item) {
		item.WorkID = protocol.RequestID{}
	}
	_, err = s.commitItem(data, previous, item, record)
	return err
}

// NodeWorkEffect describes the exact board transition applied while importing a
// Node ProjectTaskWork snapshot so callers emit feedback only for transitions
// that actually took effect.
type NodeWorkEffect struct {
	Changed             bool
	Started             bool
	AppliedProgress     bool
	AppliedNeedsInput   bool
	AppliedDelivery     bool
	AppliedLateDelivery bool
	InboxDelta          InboxTransition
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
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	changed := false
	for n, work := range rows {
		_, _, effect, err := data.mergeNodeWork(node, work)
		if err != nil {
			return fmt.Errorf("task work at position %d: %w", n+1, err)
		}
		changed = changed || effect.Changed
	}
	if !changed {
		return nil
	}
	return s.save(data)
}

// ImportNodeWorkDetailed merges a single Node ProjectTaskWork snapshot and
// returns the before/after Item snapshots and exact applied transition effect.
func (s *Store) ImportNodeWorkDetailed(node protocol.NodeID, work protocol.ProjectTaskWork) (before, after Item, effect NodeWorkEffect, err error) {
	return s.ImportNodeWorkDetailedWithOwner(node, work, "")
}

// ImportNodeWorkDetailedWithOwner merges a Node ProjectTaskWork snapshot and,
// when initialOwner is non-empty on a fresh or ownerless item, pins Item.Owner
// to initialOwner while still recording the execution session's target in
// Item.WorkExecutor.
func (s *Store) ImportNodeWorkDetailedWithOwner(node protocol.NodeID, work protocol.ProjectTaskWork, initialOwner string) (before, after Item, effect NodeWorkEffect, err error) {
	return s.ImportDeskWork(node, work, initialOwner, "")
}

// ImportDeskWork retains the dispatching group even for built-in groups
// that have no UUID in the execution protocol. Later reports cannot reassign it.
func (s *Store) ImportDeskWork(node protocol.NodeID, work protocol.ProjectTaskWork, initialOwner, group string) (before, after Item, effect NodeWorkEffect, err error) {
	if group != "" && (!strings.HasPrefix(group, "team:") || !validOwner(group)) {
		return Item{}, Item{}, NodeWorkEffect{}, ErrAssignmentConflict
	}
	if node == (protocol.NodeID{}) {
		return Item{}, Item{}, NodeWorkEffect{}, errors.New("task Node is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, Item{}, NodeWorkEffect{}, err
	}
	before, after, effect, err = data.mergeNodeWorkForDesk(node, work, strings.TrimSpace(initialOwner), group)
	if err != nil || !effect.Changed {
		return before, after, effect, err
	}
	if err := s.save(data); err != nil {
		return Item{}, Item{}, NodeWorkEffect{}, err
	}
	return before, after, effect, nil
}

func (data *storeData) mergeNodeWork(node protocol.NodeID, work protocol.ProjectTaskWork) (before, after Item, effect NodeWorkEffect, err error) {
	return data.mergeNodeWorkForDesk(node, work, "", "")
}

func (data *storeData) mergeNodeWorkForDesk(node protocol.NodeID, work protocol.ProjectTaskWork, initialOwner, group string) (before, after Item, effect NodeWorkEffect, err error) {
	key := nodeWorkKey{node, work.ID}
	parent, child, owner, err := readNodeWork(work)
	if err != nil {
		return Item{}, Item{}, NodeWorkEffect{}, err
	}
	if retired, ok := data.retiredWork[key]; ok {
		if retired.child != (protocol.SessionID{}) && child != (protocol.SessionID{}) && retired.child != child {
			return Item{}, Item{}, NodeWorkEffect{}, ErrAssignmentConflict
		}
		if item, err := data.item(retired.itemID); err == nil {
			before = *item
		}
		return before, before, NodeWorkEffect{}, nil
	}
	if work.BoardItem != 0 && work.BoardRevision != 0 && (work.ExecutionNode == nil || *work.ExecutionNode == node) {
		target, err := data.item(work.BoardItem)
		if err != nil {
			if _, removed := data.DeletedItems[work.BoardItem]; removed {
				return Item{}, Item{}, NodeWorkEffect{}, nil
			}
			return Item{}, Item{}, NodeWorkEffect{}, errProjectTaskUnavailable
		}
		if target.Node != node || target.Project != work.Project {
			return Item{}, Item{}, NodeWorkEffect{}, errProjectTaskUnavailable
		}
		if target.WorkID != work.ID || target.Assignment == (protocol.SessionID{}) {
			if target.Revision != work.BoardRevision {
				return *target, *target, NodeWorkEffect{}, nil
			}
			if _, err := data.prepareCardBinding(projectTaskScope{node, work.Project}, target.ID, work.BoardRevision, work); err != nil {
				return Item{}, Item{}, NodeWorkEffect{}, err
			}
		}
	}
	id := data.workIDs[key]
	assigned := data.assignments[assignmentKey{node, child}]
	if _, deleted := data.DeletedItems[id]; deleted {
		return Item{}, Item{}, NodeWorkEffect{}, nil
	}
	if _, deleted := data.DeletedItems[assigned]; deleted || data.workIDs[nodeWorkKey{id: work.ID}] != 0 || data.assignments[assignmentKey{child: child}] != 0 {
		return Item{}, Item{}, NodeWorkEffect{}, nil
	}
	if assigned != 0 {
		item, err := data.item(assigned)
		if err != nil {
			return Item{}, Item{}, NodeWorkEffect{}, err
		}
		if (id != 0 && id != assigned) || item.Assignment != child || (item.WorkID != (protocol.RequestID{}) && item.WorkID != work.ID) {
			return Item{}, Item{}, NodeWorkEffect{}, ErrAssignmentConflict
		}
		id = assigned
	}
	if group != "" && work.SourceGroup != nil && *work.SourceGroup != (protocol.TeamID{}) && group != "team:"+work.SourceGroup.String() {
		return Item{}, Item{}, NodeWorkEffect{}, ErrAssignmentConflict
	}
	if id == 0 {
		id = data.nextItemID()
		data.Items = append(data.Items, Item{
			ID: id, Node: node, Project: work.Project, Title: strings.TrimSpace(work.Title),
			Description: work.Message, Status: Todo, CreatedAt: work.CreatedAt, SourceGroup: group,
		})
	}
	item, err := data.item(id)
	if err != nil {
		return Item{}, Item{}, NodeWorkEffect{}, err
	}
	if item.Revision != 0 {
		before = *item
	}
	if item.Status == Cancelled {
		return before, before, NodeWorkEffect{}, nil
	}
	// Heal a reopened card whose WorkID already switched to work.ID while
	// retaining the retired work's higher WorkRevision and empty Assignment.
	if item.WorkID == work.ID && item.Assignment == (protocol.SessionID{}) && child != (protocol.SessionID{}) &&
		item.WorkRevision != 0 && !data.hasNodeWorkRecord(item.ID, work.ID) {
		item.WorkRevision = 0
		item.ExecutionState = ""
		item.WorkTurn = protocol.TurnID{}
		item.WorkDeliveryTurn = protocol.TurnID{}
		item.ReviewCommit = ""
	}
	if err := checkNodeWorkIdentity(*item, work, parent, child); err != nil {
		return before, before, NodeWorkEffect{}, err
	}
	if work.Revision < item.WorkRevision {
		return before, *item, NodeWorkEffect{}, nil
	}
	if work.Revision == item.WorkRevision {
		// Backfill metadata for the exact bound execution without replaying
		// the observation or adding a task history entry.
		changed := false
		if child != (protocol.SessionID{}) &&
			item.Assignment == child && item.WorkExecutor == "" && owner != "" {
			item.WorkExecutor = owner
			changed = true
		}
		if item.SourceTurn == (protocol.TurnID{}) && work.SourceTurn != nil && *work.SourceTurn != (protocol.TurnID{}) {
			item.SourceTurn = *work.SourceTurn
			changed = true
		}
		if item.SourceGroup == "" && work.SourceGroup != nil && *work.SourceGroup != (protocol.TeamID{}) {
			item.SourceGroup = "team:" + work.SourceGroup.String()
			changed = true
		}
		if item.ParentTask == (protocol.RequestID{}) && work.ParentTask != nil && *work.ParentTask != (protocol.RequestID{}) {
			item.ParentTask = *work.ParentTask
			changed = true
		}
		if changed {
			return before, *item, NodeWorkEffect{Changed: true}, nil
		}
		return before, *item, NodeWorkEffect{}, nil
	}
	hadPendingStart := item.PendingStart != ""
	if hadPendingStart {
		input, _, err := decodeTaskStart(item.PendingStart, key, item.Project)
		if err != nil {
			return before, before, NodeWorkEffect{}, err
		}
		if child == (protocol.SessionID{}) || !matchesTaskStart(input, work) {
			return before, before, NodeWorkEffect{}, ErrAssignmentConflict
		}
		item.PendingStart = ""
	}

	old := *item
	freshStart := old.Assignment == (protocol.SessionID{}) && child != (protocol.SessionID{})
	manual := false
	var decision TaskRecord
	if old.Revision != 0 && (!freshStart || hadPendingStart) {
		_, manual, decision = data.executionCursor(item)
	}
	if work.ExecutionNode != nil {
		if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != *work.ExecutionNode {
			return before, before, NodeWorkEffect{}, ErrAssignmentConflict
		}
		item.ExecutionNode = *work.ExecutionNode
		if work.ExecutionName != "" {
			item.ExecutionName = work.ExecutionName
		}
	}
	item.WorkID, item.WorkRevision = work.ID, work.Revision
	// A projectless Node todo can lag behind a user's local selection.
	if work.Project != (protocol.ProjectID{}) {
		item.Project = work.Project
	}
	if child != (protocol.SessionID{}) && item.Status != Done && item.Status != Cancelled &&
		(freshStart || work.Worktree != (protocol.WorktreeID{}) && item.Worktree == (protocol.WorktreeID{})) {
		item.Worktree = work.Worktree
		item.Branch = strings.TrimSpace(work.Branch)
		item.ManagedWorktree = work.ManagedWorktree
	}
	item.Session, item.Assignment = parent, child
	if child != (protocol.SessionID{}) && (old.Assignment != child || old.WorkExecutor == "") {
		item.WorkExecutor = owner
	}
	if item.SourceTurn == (protocol.TurnID{}) && work.SourceTurn != nil && *work.SourceTurn != (protocol.TurnID{}) {
		item.SourceTurn = *work.SourceTurn
	}
	if item.SourceGroup == "" {
		if work.SourceGroup != nil && *work.SourceGroup != (protocol.TeamID{}) {
			item.SourceGroup = "team:" + work.SourceGroup.String()
		} else if freshStart && strings.HasPrefix(old.Owner, "team:") {
			item.SourceGroup = old.Owner
		}
	}
	if item.ParentTask == (protocol.RequestID{}) && work.ParentTask != nil && *work.ParentTask != (protocol.RequestID{}) {
		item.ParentTask = *work.ParentTask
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
	effect.Changed = true
	effect.Started = freshStart
	if !manual && item.Status != Done && item.Status != InReview && item.Status != Cancelled {
		if item.Owner == "" && initialOwner != "" {
			item.Owner = initialOwner
		}
		applyNodeWork(item, work, owner)
		switch work.State {
		case protocol.ProjectTaskWorkInProgress:
			if strings.TrimSpace(work.Detail) != "" && item.Progress != old.Progress {
				effect.AppliedProgress = true
			}
		case protocol.ProjectTaskWorkNeedsInput:
			if item.NeedsInput != "" {
				effect.AppliedNeedsInput = true
			}
		case protocol.ProjectTaskWorkSubmitted:
			if item.Status == InReview && item.Delivery != "" {
				effect.AppliedDelivery = true
			}
		}
	} else if item.Status == Done && work.State == protocol.ProjectTaskWorkSubmitted && data.enteredDoneManually(id) {
		// Preserve the user's manual Done column while retaining a formal
		// delivery that arrived without an explicit acceptance decision.
		if data.recordLateDeliveryAfterDone(item, work) {
			effect.AppliedLateDelivery = true
		}
	}
	if child != (protocol.SessionID{}) && !data.indexAssignment(*item, child, parent) {
		return before, before, NodeWorkEffect{}, ErrAssignmentConflict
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
	if item.DeliveryVersion != old.DeliveryVersion || effect.Started || item.Status == Failed {
		data.resetDeliveryCheck(item)
	}
	if err := data.recordChange(item, record); err != nil {
		return before, before, NodeWorkEffect{}, err
	}
	if effect.AppliedDelivery {
		data.recordSourceFeedback(*item, protocol.TaskFeedbackDelivered, item.Delivery)
	}
	if effect.AppliedDelivery || effect.AppliedLateDelivery {
		effect.InboxDelta.OpenedReviews, effect.InboxDelta.ClosedReviews, _ = data.syncTaskReviewInboxDelta(*item, item.UpdatedAt)
	}
	switch {
	case effect.AppliedDelivery || effect.AppliedLateDelivery ||
		(old.Status != Done && item.Status == Done) ||
		(old.Status != InReview && item.Status == InReview) ||
		(old.NeedsInput != "" && item.NeedsInput == ""):
		effect.InboxDelta.ClosedBlocked = data.resolveTaskBlockedInboxDelta(item.ID, "", item.UpdatedAt)
	case item.WorkRevision != old.WorkRevision:
		keepKey := ""
		if item.NeedsInput != "" && item.WorkRevision != 0 {
			keepKey = TaskBlockedInboxKey(item.Project, item.ID, item.WorkRevision)
		}
		effect.InboxDelta.ClosedBlocked = data.resolveStaleTaskBlockedInboxDelta(item.ID, item.Project, keepKey, item.UpdatedAt)
	}
	if effect.AppliedDelivery || effect.AppliedLateDelivery ||
		(old.Status != Done && item.Status == Done) ||
		(old.Status != InReview && item.Status == InReview) {
		effect.InboxDelta.ClosedApprovals = data.resolveTaskApprovalInboxDelta(item.ID, item.UpdatedAt)
	}
	return before, *item, effect, nil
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
	case protocol.ProjectTaskWorkQueued, protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkSubmitted, protocol.ProjectTaskWorkFailed:
		if work.Project == (protocol.ProjectID{}) || child == (protocol.SessionID{}) {
			return parent, child, "", errors.New("executing work requires a project and work session")
		}
		if (work.State == protocol.ProjectTaskWorkNeedsInput || work.State == protocol.ProjectTaskWorkSubmitted || work.State == protocol.ProjectTaskWorkFailed) && strings.TrimSpace(work.Detail) == "" {
			return parent, child, "", errors.New("a blocker, failure or delivery requires report text")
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
	if work.Message != input.Message || strings.TrimSpace(input.Title) != "" && work.Title != strings.TrimSpace(input.Title) {
		return false
	}
	if input.RequestsIsolatedWorktree() {
		if !work.ManagedWorktree || work.Worktree == (protocol.WorktreeID{}) || strings.TrimSpace(work.Branch) == "" ||
			input.Worktree != nil && *input.Worktree == work.Worktree {
			return false
		}
	} else if input.Worktree != nil && work.Worktree != *input.Worktree {
		return false
	}
	if input.Role != nil {
		return work.Team == nil && work.Role != nil && *input.Role == *work.Role
	}
	if input.Team == nil {
		return work.ModelExecutor && work.Team == nil && work.Role == nil
	}
	return work.Role == nil && work.Team != nil && input.Team.ID == work.Team.ID &&
		input.Team.Revision != nil && work.Team.Revision != nil && *input.Team.Revision == *work.Team.Revision
}

// Only an explicit report from a new turn in the bound execution can resume
// returned work. A later report timestamp or revision alone is not evidence
// that a user started a new turn after returning the task.
func newReportAfterReturn(item Item, decision TaskRecord, work protocol.ProjectTaskWork) bool {
	if decision.Kind != RecordReturned || decision.At <= 0 || item.Status != InProgress ||
		item.Assignment == (protocol.SessionID{}) || work.Session == nil || item.Assignment != *work.Session ||
		work.ReportTurn == nil {
		return false
	}
	if item.RoutedReworkRevision != 0 {
		if work.FollowUpRevision != item.RoutedReworkRevision {
			return false
		}
	} else if work.ReportTurnStartedAt <= decision.At {
		return false
	}
	turn := *work.ReportTurn
	if turn == (protocol.TurnID{}) || turn == item.WorkTurn || turn == item.WorkDeliveryTurn || work.Turn != nil && turn == *work.Turn {
		return false
	}
	switch work.State {
	case protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkSubmitted, protocol.ProjectTaskWorkFailed:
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
	case protocol.ProjectTaskWorkFailed:
		item.markFailed(detail)
		item.ExecutionState, item.RoutedReworkRevision = ExecutionTurnEnded, 0
	case protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput:
		if item.Owner == "" {
			return
		}
		item.Status, item.ExecutionState, item.NeedsInput, item.FailureReason, item.RoutedReworkRevision = InProgress, ExecutionStarted, "", "", 0
		item.NeedsInputOptions = InputOptions{}
		if work.State == protocol.ProjectTaskWorkNeedsInput {
			item.NeedsInput = detail
		} else if detail != "" {
			item.Progress = detail
		}
	case protocol.ProjectTaskWorkSubmitted:
		item.Status, item.ExecutionState, item.Delivery, item.PendingDelivery, item.PendingDeliveryTurn, item.NeedsInput, item.ReviewNote = InReview, ExecutionDelivered, detail, "", protocol.TurnID{}, "", ""
		item.NeedsInputOptions = InputOptions{}
		item.PreReviewStatus, item.PreReviewNote, item.PreReviewTurn, item.OwnerAsk, item.OwnerAction, item.RoutedReworkRevision = "", "", protocol.TurnID{}, "", "", 0
		item.ReviewCommit = item.deliveryCommit(work)
		if _, hasDesk := item.HasDeskOwner(); hasDesk {
			item.PreReviewStatus = PreReviewPending
		}
		item.WorkDeliveryTurn = item.WorkTurn
		if work.ReportTurn != nil && *work.ReportTurn != (protocol.TurnID{}) {
			item.WorkDeliveryTurn = *work.ReportTurn
		}
		item.DeliveryVersion++
	}
}

func (data *storeData) recordLateDeliveryAfterDone(item *Item, work protocol.ProjectTaskWork) bool {
	detail := strings.TrimSpace(work.Detail)
	if detail == "" {
		return false
	}
	reportTurn := item.WorkTurn
	if work.ReportTurn != nil && *work.ReportTurn != (protocol.TurnID{}) {
		reportTurn = *work.ReportTurn
	}
	// A transport may publish the same submission at a higher work revision.
	// Check stored provenance even after the owner dismissed the pending card.
	for i := len(data.Records) - 1; i >= 0; i-- {
		r := data.Records[i]
		if r.ItemID != item.ID || r.WorkID != work.ID || r.Assignment != item.Assignment || r.WorkState != protocol.ProjectTaskWorkSubmitted {
			continue
		}
		turn := r.ReportTurn
		if turn == (protocol.TurnID{}) {
			turn = item.WorkTurn
		}
		if turn == reportTurn && r.Text == detail || work.ReportTurnStartedAt > 0 && r.ReportTurnStartedAt > work.ReportTurnStartedAt {
			return false
		}
	}
	// Do not re-flag a delivery that was already explicitly accepted.
	if item.Delivery == detail && item.WorkDeliveryTurn != (protocol.TurnID{}) && item.WorkDeliveryTurn == reportTurn {
		return false
	}
	changed := item.PendingDelivery != detail || item.PendingDeliveryTurn != reportTurn
	item.PendingDelivery = detail
	item.PendingDeliveryTurn = reportTurn
	item.ExecutionState = ExecutionDelivered
	item.NeedsInput = ""
	item.NeedsInputOptions = InputOptions{}
	if changed {
		if item.Delivery == "" {
			item.ReviewCommit = item.deliveryCommit(work)
		} else if item.DeliveryVersion == 0 {
			// Older reviews used work/card revisions before delivery sequences.
			item.DeliveryVersion = max(item.WorkRevision, item.Revision)
		}
		// Every distinct submission has its own inbox identity, even when the
		// owner's existing delivery and reviewed commit are retained.
		item.DeliveryVersion++
	}
	return changed
}

func (i Item) deliveryCommit(work protocol.ProjectTaskWork) string {
	if !i.ManagedWorktree || !work.ManagedWorktree || i.Worktree == (protocol.WorktreeID{}) || i.Worktree != work.Worktree || i.Branch == "" || i.Branch != work.Branch {
		return ""
	}
	return work.DeliveryCommit
}
