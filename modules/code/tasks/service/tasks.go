package tasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// ErrOwnerRequired indicates that work in progress needs a primary owner.
var ErrOwnerRequired = errors.New("work in progress requires a primary owner")

// ErrExecutionProjectLocked indicates that an execution has already fixed the
// work item's project.
var ErrExecutionProjectLocked = errors.New("cannot change the project of an assigned work item")

// OwnerModel identifies a model-led execution explicitly captured by Node.
// It is not a selectable owner for manually created work.
const OwnerModel = "model"

func validOwner(owner string) bool {
	if owner == "" || owner == "self" || owner == OwnerModel {
		return true
	}
	kind, id, _ := strings.Cut(owner, ":")
	return (kind == "team" || kind == "role") && id != "" && !strings.Contains(id, ":") && strings.IndexFunc(id, unicode.IsSpace) < 0
}

func normalizeTaskDraft(draft Draft) (Draft, error) {
	draft.Title = strings.TrimSpace(draft.Title)
	if draft.Title == "" {
		return Draft{}, errors.New("work item title is required")
	}
	draft.Description = strings.TrimSpace(draft.Description)
	var err error
	if draft.AcceptanceCriteria, err = NormalizeCriteria(draft.AcceptanceCriteria); err != nil {
		return Draft{}, err
	}
	draft.CreatedBy = strings.TrimSpace(draft.CreatedBy)
	draft.Acceptor = strings.TrimSpace(draft.Acceptor)
	if !validPrincipalToken(draft.CreatedBy) || !validPrincipalToken(draft.Acceptor) {
		return Draft{}, errors.New("invalid work item principal identifier")
	}
	draft.Owner, err = normalizeOwner(draft.Owner)
	if err != nil {
		return Draft{}, err
	}
	draft.SourceGroup = strings.TrimSpace(draft.SourceGroup)
	if draft.SourceGroup != "" {
		if !strings.HasPrefix(draft.SourceGroup, "team:") || !validOwner(draft.SourceGroup) {
			return Draft{}, fmt.Errorf("invalid work item source group %q", draft.SourceGroup)
		}
	}
	return draft, nil
}

func normalizeOwner(owner string) (string, error) {
	owner = strings.TrimSpace(owner)
	if !validOwner(owner) {
		return "", fmt.Errorf("invalid work item owner %q", owner)
	}
	return owner, nil
}

func checkWorkOwner(item Item, status Status, owner string) error {
	if owner == OwnerModel && item.Owner != OwnerModel {
		return errors.New("a model owner must be recorded by the Node")
	}
	// Do not require legacy ownerless work to be reassigned just to edit
	// unrelated fields or leave the in-progress column.
	if status == InProgress && owner == "" && (item.Status != InProgress || item.Owner != "") {
		return ErrOwnerRequired
	}
	return nil
}

// TaskRecordKind identifies the action that produced a persisted revision.
type TaskRecordKind string

const (
	RecordCreated         TaskRecordKind = "created"
	RecordEdited          TaskRecordKind = "edited"
	RecordMoved           TaskRecordKind = "moved"
	RecordSessionLinked   TaskRecordKind = "session_linked"
	RecordReassigned      TaskRecordKind = "reassigned"
	RecordExecutionLinked TaskRecordKind = "execution_linked"
	RecordExecutionEvent  TaskRecordKind = "execution_event"
	RecordNodeWork        TaskRecordKind = "node_work"
	RecordStartIntent     TaskRecordKind = "start_intent"
	RecordStartFailed     TaskRecordKind = "start_failed"
	RecordProgress        TaskRecordKind = "progress"
	RecordNeedsInput      TaskRecordKind = "needs_input"
	RecordInputAnswered   TaskRecordKind = "input_answered"
	RecordDelivered       TaskRecordKind = "delivered"
	RecordReturned        TaskRecordKind = "returned"
	RecordAccepted        TaskRecordKind = "accepted"
	RecordHandoff         TaskRecordKind = "handoff"
)

// TaskRecord records a work item change. At is Unix milliseconds, or zero
// when unknown. Session is the discussion, and Assignment is the work session.
// Sequence is present only for independent execution observations.
type TaskRecord struct {
	ItemID              uint64                        `json:"item_id"`
	Revision            uint64                        `json:"revision"`
	At                  int64                         `json:"at,omitempty"`
	Kind                TaskRecordKind                `json:"kind"`
	Status              Status                        `json:"status,omitempty"`
	PreviousStatus      Status                        `json:"previous_status,omitempty"`
	Owner               string                        `json:"owner,omitempty"`
	PreviousOwner       string                        `json:"previous_owner,omitempty"`
	Session             protocol.SessionID            `json:"session,omitzero"`
	Assignment          protocol.SessionID            `json:"assignment,omitzero"`
	PreviousSession     protocol.SessionID            `json:"previous_session,omitzero"`
	PreviousAssignment  protocol.SessionID            `json:"previous_assignment,omitzero"`
	State               ExecutionState                `json:"state,omitempty"`
	Sequence            uint64                        `json:"sequence,omitempty"`
	WorkID              protocol.RequestID            `json:"work_id,omitzero"`
	WorkRevision        uint64                        `json:"work_revision,omitempty"`
	WorkState           protocol.ProjectTaskWorkState `json:"work_state,omitempty"`
	ReportTurn          protocol.TurnID               `json:"report_turn,omitzero"`
	ReportTurnStartedAt int64                         `json:"report_turn_started_at,omitempty"`
	Text                string                        `json:"text,omitempty"`
}

func (data *storeData) appendRecord(item Item, record TaskRecord) {
	record.ItemID, record.Revision = item.ID, item.Revision
	if record.At == 0 {
		record.At = item.UpdatedAt
	}
	data.Records = append(data.Records, record)
	switch record.Kind {
	case RecordMoved:
		if record.PreviousStatus != Done && record.Status == Done {
			data.recordSourceFeedback(item, protocol.TaskFeedbackAccepted, item.ReviewNote)
		}
	case RecordAccepted:
		data.recordSourceFeedback(item, protocol.TaskFeedbackAccepted, record.Text)
	case RecordDelivered:
		data.recordSourceFeedback(item, protocol.TaskFeedbackDelivered, record.Text)
	}
}

func (data *storeData) indexHistory() error {
	latest := make(map[uint64]uint64)
	for i, record := range data.Records {
		if err := data.indexRecord(record, latest); err != nil {
			return fmt.Errorf("invalid work item history at position %d: %w", i+1, err)
		}
	}
	return nil
}

func (data *storeData) indexRecord(record TaskRecord, latest map[uint64]uint64) error {
	if record.Revision <= latest[record.ItemID] {
		return errors.New("invalid revision")
	}
	latest[record.ItemID] = record.Revision
	if deleted, ok := data.DeletedItems[record.ItemID]; ok {
		data.indexDeletedIdentity(record.ItemID, deleted.Node, record.WorkID, record.Assignment, record.PreviousAssignment)
		return nil
	}
	item, err := data.item(record.ItemID)
	if err != nil {
		return err
	}
	if record.Revision > item.Revision {
		return errors.New("invalid revision")
	}
	switch record.Kind {
	case RecordExecutionLinked, RecordExecutionEvent, RecordNodeWork:
		if (record.Kind != RecordNodeWork || record.Assignment != (protocol.SessionID{})) &&
			!data.indexAssignment(*item, record.Assignment, record.Session) {
			return errors.New("invalid execution reference")
		}
		if record.PreviousAssignment != (protocol.SessionID{}) && !data.indexAssignment(*item, record.PreviousAssignment, record.PreviousSession) {
			return errors.New("invalid previous execution reference")
		}
		if record.Kind == RecordExecutionEvent && (!record.State.observed() || record.Sequence == 0) {
			return errors.New("invalid execution event")
		}
		data.indexRetiredWork(*item, record)
	case RecordCreated, RecordEdited, RecordMoved, RecordSessionLinked, RecordReassigned, RecordStartIntent, RecordStartFailed, RecordProgress, RecordNeedsInput, RecordInputAnswered, RecordDelivered, RecordReturned, RecordAccepted, RecordHandoff:
	default:
		return errors.New("unknown action")
	}
	return nil
}

// History returns changes in revision order. Legacy revisions without recorded
// actions are not synthesized.
func (s *Store) History(id uint64) ([]TaskRecord, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	if _, err := data.item(id); err != nil {
		return nil, err
	}
	var history []TaskRecord
	for _, record := range data.Records {
		if record.ItemID == id {
			history = append(history, record)
		}
	}
	return history, nil
}

// HistoryBatch returns recent task history records across the specified item IDs,
// ordered newest first, capped at limit (default 20 when limit <= 0).
func (s *Store) HistoryBatch(ids []uint64, limit int) ([]TaskRecord, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	want := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		if id != 0 {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var history []TaskRecord
	for _, record := range data.Records {
		if want[record.ItemID] {
			history = append(history, record)
		}
	}
	slices.SortStableFunc(history, func(a, b TaskRecord) int {
		if a.At != b.At {
			if a.At > b.At {
				return -1
			}
			return 1
		}
		if a.Revision != b.Revision {
			if a.Revision > b.Revision {
				return -1
			}
			return 1
		}
		if a.ItemID != b.ItemID {
			if a.ItemID > b.ItemID {
				return -1
			}
			return 1
		}
		return 0
	})
	if len(history) > limit {
		history = history[:limit]
	}
	return history, nil
}

func (item Item) executionProjectLocked() bool {
	return item.Assignment != (protocol.SessionID{}) || item.PendingStart != "" ||
		item.WorkID != (protocol.RequestID{}) && item.Project != (protocol.ProjectID{})
}

// Edit replaces the title, description, acceptance criteria, primary owner,
// and project in one revision. Node, session, target, workflow and execution
// fields are unchanged. An attached or reserved execution locks the project;
// an unstarted Node task may select its project once.
func (s *Store) Edit(id, revision uint64, draft Draft) (Item, error) {
	item, _, err := s.EditWithDelta(id, revision, draft)
	return item, err
}

// EditWithDelta edits a work item and returns exact inbox delta transitions.
func (s *Store) EditWithDelta(id, revision uint64, draft Draft) (Item, InboxTransition, error) {
	draft, err := normalizeTaskDraft(draft)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		if (draft.Project != item.Project || draft.ExecutionNode != item.ExecutionNode) && item.executionProjectLocked() {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		if err := checkWorkOwner(*item, item.Status, draft.Owner); err != nil {
			return TaskRecord{}, err
		}
		record := TaskRecord{Kind: RecordEdited, PreviousOwner: item.Owner, Owner: draft.Owner}
		item.Title, item.Description, item.AcceptanceCriteria = draft.Title, draft.Description, criteriaOf(draft.AcceptanceCriteria)
		item.Owner, item.Project = draft.Owner, draft.Project
		item.ExecutionNode, item.ExecutionName = draft.ExecutionNode, draft.ExecutionName
		return record, nil
	})
}

// Claim records the human owner and the project selected in the start form
// together, without dispatching or changing an existing execution.
func (s *Store) Claim(id, revision uint64, project protocol.ProjectID) (Item, error) {
	item, _, err := s.ClaimWithDelta(id, revision, project)
	return item, err
}

// ClaimWithDelta claims a task for manual execution and returns exact inbox delta transitions.
func (s *Store) ClaimWithDelta(id, revision uint64, project protocol.ProjectID) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != Todo && item.Status != InProgress || item.PendingStart != "" || item.Assignment != (protocol.SessionID{}) {
			return TaskRecord{}, errors.New("task cannot be claimed for manual execution")
		}
		if item.Project != project && item.executionProjectLocked() {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		record := TaskRecord{Kind: RecordMoved, PreviousStatus: item.Status, Status: InProgress, PreviousOwner: item.Owner, Owner: "self"}
		item.Owner, item.Project, item.Status, item.NeedsInput = "self", project, InProgress, ""
		item.NeedsInputOptions = InputOptions{}
		return record, nil
	})
}

// Move sets the status without changing the primary owner or execution.
// Entering InProgress manually requires an owner, but legacy work already
// there can still be read and moved out without reassigning it first.
func (s *Store) Move(id, revision uint64, status Status) (Item, error) {
	item, _, err := s.moveWithDelta(id, revision, status, nil, "")
	return item, err
}

// MoveWithDelta moves the work item and returns exact inbox delta transitions.
func (s *Store) MoveWithDelta(id, revision uint64, status Status) (Item, InboxTransition, error) {
	return s.moveWithDelta(id, revision, status, nil, "")
}

// CancelWithDelta cancels the work item with an optional audit reason and
// returns exact inbox delta transitions.
func (s *Store) CancelWithDelta(id, revision uint64, reason string) (Item, InboxTransition, error) {
	return s.moveWithDelta(id, revision, Cancelled, nil, reason)
}

// MoveOwned updates status and primary owner together at the given revision.
// An empty owner clears the field only when the resulting status allows it.
func (s *Store) MoveOwned(id, revision uint64, status Status, owner string) (Item, error) {
	item, _, err := s.MoveOwnedWithDelta(id, revision, status, owner)
	return item, err
}

// MoveOwnedWithDelta updates status and primary owner together and returns inbox delta transitions.
func (s *Store) MoveOwnedWithDelta(id, revision uint64, status Status, owner string) (Item, InboxTransition, error) {
	owner, err := normalizeOwner(owner)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	return s.moveWithDelta(id, revision, status, &owner, "")
}

func (s *Store) moveWithDelta(id, revision uint64, status Status, owner *string, note string) (Item, InboxTransition, error) {
	if !status.valid() {
		return Item{}, InboxTransition{}, fmt.Errorf("invalid work item status %q", status)
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if status == Cancelled && item.PendingStart != "" {
			return TaskRecord{}, errors.New("task has a pending start; wait for it to finish before cancelling")
		}
		nextOwner := item.Owner
		if owner != nil {
			nextOwner = *owner
		}
		if err := checkWorkOwner(*item, status, nextOwner); err != nil {
			return TaskRecord{}, err
		}
		record := TaskRecord{
			Kind:           RecordMoved,
			PreviousStatus: item.Status,
			Status:         status,
			PreviousOwner:  item.Owner,
			Owner:          nextOwner,
			Text:           strings.TrimSpace(note),
		}
		if item.Status != status {
			item.NeedsInput = ""
			item.NeedsInputOptions = InputOptions{}
			item.ReviewCommit = ""
			item.PendingDelivery = ""
			item.PendingDeliveryTurn = protocol.TurnID{}
			item.PreReviewTurn = protocol.TurnID{}
			if status == Done || status == Cancelled {
				item.OwnerAsk = ""
				item.PreReviewStatus = ""
				item.RoutedReworkRevision = 0
				item.LocalReworkRevision = 0
			}
		}
		item.Status, item.Owner = status, nextOwner
		return record, nil
	})
}

// Reassign changes the primary owner without changing workflow or execution.
// An empty key clears the owner only outside InProgress.
func (s *Store) Reassign(id, revision uint64, owner string) (Item, error) {
	return s.reassign(context.Background(), id, revision, owner, nil)
}

func (s *Store) reassign(ctx context.Context, id, revision uint64, owner string, scope *projectTaskScope) (Item, error) {
	owner, err := normalizeOwner(owner)
	if err != nil {
		return Item{}, err
	}
	return s.updateScoped(ctx, id, revision, scope, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		if err := checkWorkOwner(*item, item.Status, owner); err != nil {
			return TaskRecord{}, err
		}
		previous := item.Owner
		item.Owner = owner
		return TaskRecord{Kind: RecordReassigned, Owner: owner, PreviousOwner: previous}, nil
	})
}

// SetProgress saves the user's progress note without changing workflow status.
// An empty note clears it.
func (s *Store) SetProgress(id, revision uint64, text string) (Item, error) {
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		item.Progress = strings.TrimSpace(text)
		return TaskRecord{Kind: RecordProgress, Text: item.Progress}, nil
	})
}

// Deliver explicitly submits work for review. A turn ending is not delivery.
func (s *Store) Deliver(id, revision uint64, text string) (Item, error) {
	item, _, err := s.DeliverWithDelta(id, revision, text)
	return item, err
}

// DeliverWithDelta explicitly submits work for review and returns exact inbox delta transitions.
func (s *Store) DeliverWithDelta(id, revision uint64, text string) (Item, InboxTransition, error) {
	return s.DeliverAtCommitWithDelta(id, revision, text, "")
}

// DeliverAtCommitWithDelta saves the owner's delivery and its inspected source
// commit together, so the first reader sees the same version as the submitter.
func (s *Store) DeliverAtCommitWithDelta(id, revision uint64, text, commit string) (Item, InboxTransition, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Item{}, InboxTransition{}, errors.New("work item delivery is required")
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InProgress && item.Status != InReview {
			return TaskRecord{}, errors.New("work item is not ready for delivery")
		}
		item.Status, item.Delivery, item.PendingDelivery, item.PendingDeliveryTurn, item.ReviewNote, item.NeedsInput = InReview, text, "", protocol.TurnID{}, "", ""
		item.NeedsInputOptions = InputOptions{}
		item.PreReviewStatus, item.PreReviewNote, item.PreReviewTurn, item.OwnerAsk, item.OwnerAction = "", "", protocol.TurnID{}, "", ""
		item.ReviewCommit = commit
		item.DeliveryVersion++
		return TaskRecord{Kind: RecordDelivered, Status: InReview, Text: text}, nil
	})
}

// Return sends work under review (or a late unaccepted delivery received after
// manual Done) back for work, retaining its last delivery.
func (s *Store) Return(id, revision uint64, note string) (Item, error) {
	item, _, err := s.ReturnWithDelta(id, revision, note)
	return item, err
}

// ReturnWithDelta sends work back for revision and returns exact inbox delta transitions.
func (s *Store) ReturnWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	return s.reviewWithDelta(context.Background(), id, revision, InProgress, RecordReturned, note)
}

// ContinueTaskWithDelta continues an existing task card in-place (optionally
// replacing its owner/executor, execution session, and/or worktree) and returns
// exact inbox delta transitions. Unlike manual Reassign, this starts a new
// execution cycle so subsequent deliveries transition InProgress -> InReview.
func (s *Store) ContinueTaskWithDelta(id, revision uint64, owner, workExecutor string, session protocol.SessionID, worktree protocol.WorktreeID, branch, note string) (Item, InboxTransition, error) {
	return s.continueTaskWithDelta(context.Background(), id, revision, owner, workExecutor, session, worktree, branch, note)
}

// GuardTaskContinuation keeps the checked card stable through session setup
// and turn admission. An idle executor can still have a pending owner review.
func (s *Store) GuardTaskContinuation(ctx context.Context, before Item) (context.Context, func(), error) {
	locked, release, err := s.GuardTask(ctx, before.ID)
	if err != nil {
		return ctx, nil, err
	}
	item := guardFromContext(locked).item
	if !sameItem(item, before) || item.Status == Cancelled || item.PendingStart != "" || item.awaitingReworkAdmission() {
		release()
		return ctx, nil, ErrRevisionConflict
	}
	merge, err := s.TaskMerge(item.ID)
	if err != nil {
		release()
		return ctx, nil, err
	}
	if merge.Pending() {
		release()
		return ctx, nil, &protocol.Fault{Code: protocol.ErrorCodeBusy, Message: "task worktree merge is awaiting confirmation"}
	}
	return locked, release, nil
}

// ContinueTaskWithSwitch fences a session handoff against a late pre-review.
func (s *Store) ContinueTaskWithSwitch(ctx context.Context, before Item, owner, executor, note string, switchBot func() (protocol.WorktreeID, error)) (Item, InboxTransition, error) {
	locked, release, err := s.GuardTaskContinuation(ctx, before)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	defer release()
	tree, err := switchBot()
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	return s.ContinueGuardedTask(locked, before, owner, executor, before.Assignment, tree, note)
}

// ContinueGuardedTask records a successful session change even if the caller
// disconnected. The guard stays held until the caller finishes turn admission.
func (s *Store) ContinueGuardedTask(ctx context.Context, before Item, owner, executor string, session protocol.SessionID, tree protocol.WorktreeID, note string) (Item, InboxTransition, error) {
	if guard := guardFromContext(ctx); guard == nil || !sameItem(guard.item, before) {
		return Item{}, InboxTransition{}, ErrRevisionConflict
	}
	return s.continueTaskWithDelta(context.WithoutCancel(ctx), before.ID, before.Revision, owner, executor, session, tree, "", note)
}

func (s *Store) continueTaskWithDelta(ctx context.Context, id, revision uint64, owner, workExecutor string, session protocol.SessionID, worktree protocol.WorktreeID, branch, note string) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(ctx, id, revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled || item.PendingStart != "" {
			return TaskRecord{}, ErrRevisionConflict
		}
		prevOwner := item.Owner
		prevAssignment := item.Assignment
		nextOwner := item.Owner
		if trimmed := strings.TrimSpace(owner); trimmed != "" {
			norm, err := normalizeOwner(trimmed)
			if err != nil {
				return TaskRecord{}, err
			}
			nextOwner = norm
		}
		if err := checkWorkOwner(*item, InProgress, nextOwner); err != nil {
			return TaskRecord{}, err
		}
		item.Status = InProgress
		item.Owner = nextOwner
		if trimmedExec := strings.TrimSpace(workExecutor); trimmedExec != "" {
			item.WorkExecutor = trimmedExec
		}
		item.ReviewNote = strings.TrimSpace(note)
		item.ReviewCommit = ""
		item.ReportSections = ""
		item.NeedsInput = ""
		item.NeedsInputOptions = InputOptions{}
		item.OwnerAsk = ""
		item.OwnerAction = ""
		item.FailureReason = ""
		item.PreReviewTurn = protocol.TurnID{}
		item.PreReviewStatus = ""
		item.PreReviewNote = ""
		item.PreReviewRound = 0
		item.RoutedReworkRevision = 0
		item.LocalReworkRevision = 0
		if item.WorkID != (protocol.RequestID{}) {
			item.WorkRevision++
		}
		execNode := item.ExecutionNode
		if execNode == (protocol.NodeID{}) {
			execNode = item.Node
		}
		if session != (protocol.SessionID{}) && session != item.Assignment {
			if item.Assignment != (protocol.SessionID{}) {
				oldKey := assignmentKey{execNode, item.Assignment}
				if data.assignments[oldKey] == item.ID {
					delete(data.assignments, oldKey)
				}
			}
			item.Assignment = session
			item.ExecutionState = ExecutionLinked
			if execNode != (protocol.NodeID{}) {
				data.assignments[assignmentKey{execNode, session}] = item.ID
			}
		} else if item.ExecutionState == ExecutionDelivered {
			item.ExecutionState = ExecutionLinked
		}
		if worktree != (protocol.WorktreeID{}) && worktree != item.Worktree {
			item.Worktree = worktree
			item.Branch = strings.TrimSpace(branch)
			item.ManagedWorktree = false
		}
		return TaskRecord{
			Kind:               RecordHandoff,
			Status:             InProgress,
			Owner:              item.Owner,
			PreviousOwner:      prevOwner,
			Assignment:         item.Assignment,
			PreviousAssignment: prevAssignment,
			Text:               item.ReviewNote,
		}, nil
	})
}

// Accept completes work under review (or formally accepts a late unaccepted
// delivery received after manual Done), retaining its accepted delivery.
func (s *Store) Accept(id, revision uint64, note string) (Item, error) {
	item, _, err := s.AcceptWithDelta(id, revision, note)
	return item, err
}

// AcceptWithDelta completes work under review and returns exact inbox delta transitions.
func (s *Store) AcceptWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	return s.reviewWithDelta(context.Background(), id, revision, Done, RecordAccepted, note)
}

// ResolveWithDelta closes an eligible task without bypassing owner or worktree
// actions. The legacy cleanup flag no longer authorizes detaching a checkout.
func (s *Store) ResolveWithDelta(ctx context.Context, id, revision uint64, note string, _ bool) (Item, InboxTransition, error) {
	return s.resolveWithDelta(ctx, id, revision, note, nil)
}

// ResolveLinkedWithDelta rechecks the completed card, its explicit link and
// both cards' current authorization scope at the point of mutation.
func (s *Store) ResolveLinkedWithDelta(ctx context.Context, completed Item, id, revision uint64, note string, _ bool) (Item, InboxTransition, error) {
	return s.resolveWithDelta(ctx, id, revision, note, &completed)
}

func (s *Store) resolveWithDelta(ctx context.Context, id, revision uint64, note string, completed *Item) (Item, InboxTransition, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.updateScopedWithDelta(ctx, id, revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if completed != nil {
			current, err := data.item(completed.ID)
			if err != nil || !sameItem(*current, *completed) || current.Status != Done || !slices.Contains(current.Resolves.Slice(), id) || !current.canResolve(*item) {
				return TaskRecord{}, ErrRevisionConflict
			}
		}
		// Follow-up completion is not an owner review, a reply to an open
		// question, or authorization to clean a checkout or merge receipt.
		if item.Finished() || item.Status == InReview || item.NeedsOwnerAction() || item.PendingStart != "" ||
			item.ManagedWorktree || data.WorktreeMerges[id] != (TaskMerge{}) {
			return TaskRecord{}, ErrRevisionConflict
		}
		cleanNote := strings.TrimSpace(note)
		item.Status = Done
		item.ReviewNote = cleanNote
		item.NeedsInput = ""
		item.NeedsInputOptions = InputOptions{}
		item.OwnerAsk = ""
		item.OwnerAction = ""
		item.FailureReason = ""
		item.PreReviewTurn = protocol.TurnID{}
		item.PreReviewStatus = ""
		item.PreReviewNote = ""
		item.PreReviewRound = 0
		item.RoutedReworkRevision = 0
		item.ReviewCommit = ""

		return TaskRecord{Kind: RecordAccepted, Status: Done, Text: cleanNote}, nil
	})
}

// DismissLateDeliveryWithDelta acknowledges the pending report without changing
// the manual Done decision or promoting it to the accepted delivery. The
// execution receipt remains in task history.
func (s *Store) DismissLateDeliveryWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != Done || item.PendingDelivery == "" {
			return TaskRecord{}, ErrRevisionConflict
		}
		return item.finishLateDelivery(false, note), nil
	})
}

func (item *Item) finishLateDelivery(accepted bool, note string) TaskRecord {
	action := "Dismissed late delivery"
	if accepted {
		action = "Accepted late delivery"
		if item.Delivery == "" {
			item.Delivery, item.WorkDeliveryTurn = item.PendingDelivery, item.PendingDeliveryTurn
		}
	}
	if note = strings.TrimSpace(note); note != "" {
		action += ": " + note
	}
	record := TaskRecord{Kind: RecordEdited, Status: Done, Text: action, ReportTurn: item.PendingDeliveryTurn}
	item.PendingDelivery = ""
	item.PendingDeliveryTurn = protocol.TurnID{}
	return record
}

// AcceptTaskMerge commits the card transition and the receipt for the same
// reviewed revision in a single write, before its checkout can be removed.
func (s *Store) AcceptTaskMerge(ctx context.Context, id, revision uint64, note string) (Item, InboxTransition, error) {
	if guard := guardFromContext(ctx); guard == nil || guard.id != id {
		return Item{}, InboxTransition{}, errors.New("task merge requires its task guard")
	}
	return s.reviewWithDelta(ctx, id, revision, Done, RecordAccepted, note)
}

func (s *Store) reviewWithDelta(ctx context.Context, id, revision uint64, status Status, kind TaskRecordKind, note string) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(ctx, id, revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if status == Done && item.RequestedReviewAction() == OwnerActionMerge && data.guard == nil {
			return TaskRecord{}, errors.New("the reviewed task requires a worktree merge")
		}
		autoMergeFromPreReview := data.guard != nil && status == Done && kind == RecordAccepted && item.PendingMergeDelivery()
		if data.guard != nil {
			receipt := data.WorktreeMerges[id]
			if data.guard != s.lockEntry().taskGuards[id] || receipt.Revision != revision || receipt.Source != item.Worktree ||
				receipt.Branch != item.Branch || receipt.Accepted || receipt.NeedsReview || !item.ManagedWorktree || (item.Status != InReview && !autoMergeFromPreReview) {
				return TaskRecord{}, ErrRevisionConflict
			}
			receipt.Accepted = true
			data.WorktreeMerges[id] = receipt
		}
		latePending := item.Status == Done && item.PendingDelivery != ""
		if latePending {
			// Only the late submission is under review, not the completed card.
			return item.finishLateDelivery(kind == RecordAccepted, note), nil
		}
		resumeActive := status == InProgress && kind == RecordReturned && (item.Status == Failed || item.Status == InProgress || item.Status == Cancelled)
		if item.Status != InReview && !resumeActive && !autoMergeFromPreReview {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if err := checkWorkOwner(*item, status, item.Owner); err != nil {
			return TaskRecord{}, err
		}
		if item.awaitingReworkAdmission() {
			// Keep the instruction pinned until the executor admits that revision.
			if item.ReviewNote == strings.TrimSpace(note) && item.PreReviewStatus != PreReviewReturned {
				return TaskRecord{}, nil
			}
			return TaskRecord{}, ErrRevisionConflict
		}
		item.Status, item.ReviewNote, item.NeedsInput, item.OwnerAsk, item.OwnerAction, item.FailureReason, item.PreReviewTurn = status, strings.TrimSpace(note), "", "", "", "", protocol.TurnID{}
		if status == InProgress {
			item.ReviewCommit = ""
			item.ReportSections = ""
			item.PreReviewStatus, item.PreReviewNote = "", ""
			if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node && item.WorkRevision != 0 {
				item.RoutedReworkRevision = item.WorkRevision
			}
		}
		if status == Done {
			item.PreReviewStatus, item.PreReviewNote, item.PreReviewRound, item.RoutedReworkRevision = "", "", 0, 0
		}
		return TaskRecord{Kind: kind, Status: status, Text: item.ReviewNote}, nil
	})
}

// FinishLocalRework records admission without advancing the card, or surfaces
// a definitive refusal on the task. A newer decision keeps its own instruction.
func (s *Store) FinishLocalRework(id, revision uint64, failure string) (InboxTransition, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxTransition{}, err
	}
	item, err := data.item(id)
	if err != nil || revision == 0 || item.LocalReworkRevision != revision {
		return InboxTransition{}, nil
	}
	previous := *item
	item.LocalReworkRevision = 0
	if failure == "" {
		return InboxTransition{}, s.save(data)
	}
	item.markFailed(failure)
	_, delta, err := s.commitItemDelta(data, previous, item, TaskRecord{Kind: RecordMoved, PreviousStatus: previous.Status, Status: Failed, Text: failure})
	return delta, err
}

// FinishRoutedRework settles only a definitive refusal for the still-pending
// remote work and follow-up version. Obsolete wakes are harmless.
func (s *Store) FinishRoutedRework(id uint64, work protocol.RequestID, workRevision uint64, failure string) (InboxTransition, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxTransition{}, err
	}
	item, err := data.item(id)
	if err != nil || work == (protocol.RequestID{}) || item.WorkID != work || workRevision == 0 ||
		item.RoutedReworkRevision != workRevision || item.WorkRevision != workRevision || item.Status != InProgress ||
		item.ExecutionNode == (protocol.NodeID{}) || item.ExecutionNode == item.Node {
		return InboxTransition{}, nil
	}
	if _, _, decision := data.executionCursor(item); decision.Kind != RecordReturned {
		return InboxTransition{}, nil
	}
	failure = strings.TrimSpace(failure)
	if failure == "" {
		return InboxTransition{}, errors.New("remote rework failure is required")
	}
	previous := *item
	item.RoutedReworkRevision = 0
	item.markFailed(failure)
	_, delta, err := s.commitItemDelta(data, previous, item, TaskRecord{Kind: RecordMoved, PreviousStatus: previous.Status, Status: Failed, Text: failure})
	return delta, err
}

// StartPreReview marks an in-review delivery as undergoing AI owner pre-review.
func (s *Store) StartPreReview(id, revision uint64) (Item, error) {
	return s.StartTurnReview(id, revision, "")
}

// StartTurnReview marks an active task as undergoing AI owner review after an
// execution turn ends (completed, failed, or interrupted).
func (s *Store) StartTurnReview(id, revision uint64, delivery string) (Item, error) {
	return s.StartTurnReviewAtCommit(id, revision, delivery, "")
}

// StartTurnReviewAtCommit binds a new post-turn review to its source tip.
// A formal delivery already carries the executor's snapshot, including an
// empty value if that checkout was dirty or the receipt predates snapshots.
func (s *Store) StartTurnReviewAtCommit(id, revision uint64, delivery, commit string) (Item, error) {
	clean := strings.TrimSpace(delivery)
	item, _, err := s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview && item.Status != InProgress && item.Status != Todo && item.Status != Failed {
			return TaskRecord{}, errors.New("work item is not active for review")
		}
		if item.Status != InReview {
			item.ReviewCommit = commit
			item.Acceptance = AcceptanceResult{}
		}
		if item.Status == Todo || item.Status == Failed {
			item.Status = InProgress
		}
		item.PreReviewStatus = PreReviewPending
		item.PreReviewNote = ""
		item.PreReviewTurn = protocol.TurnID{}
		item.FailureReason = ""
		if clean != "" {
			item.Delivery = clean
		}
		return TaskRecord{Kind: RecordEdited, Status: item.Status}, nil
	})
	return item, err
}

// MarkNeedsInputWithDelta pauses an active or in-review task as waiting for
// owner input, clearing pending pre-review state and closing any open review
// inbox item.
func (s *Store) MarkNeedsInputWithDelta(id, revision uint64, question string) (Item, InboxTransition, error) {
	return s.MarkNeedsInputWithOptionsDelta(id, revision, question, nil)
}

// MarkNeedsInputWithOptionsDelta pauses an active or in-review task as waiting
// for owner input with optional structured choice buttons.
func (s *Store) MarkNeedsInputWithOptionsDelta(id, revision uint64, question string, options []string) (Item, InboxTransition, error) {
	clean := strings.TrimSpace(question)
	if clean == "" {
		return Item{}, InboxTransition{}, errors.New("question is required")
	}
	opts, err := NormalizeInputOptions(options)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview && item.Status != InProgress {
			return TaskRecord{}, errors.New("work item is not active")
		}
		item.Status = InProgress
		if item.ExecutionState == ExecutionDelivered || item.ExecutionState == ExecutionTurnEnded {
			item.ExecutionState = ExecutionStarted
		}
		item.NeedsInput = clean
		item.NeedsInputOptions = opts
		item.ReviewCommit = ""
		item.OwnerAsk = ""
		item.OwnerAction = ""
		item.FailureReason = ""
		item.PreReviewStatus = ""
		item.PreReviewNote = ""
		item.PreReviewTurn = protocol.TurnID{}
		return TaskRecord{Kind: RecordNeedsInput, Status: InProgress, Text: clean}, nil
	})
}

// AnswerNeedsInputWithDelta clears a waiting NeedsInput prompt on an active
// task once the owner's reply has been queued to its execution session,
// resetting ExecutionState so subsequent execution updates are accepted and
// recording a timeline milestone.
func (s *Store) AnswerNeedsInputWithDelta(id, revision uint64, answer string) (Item, InboxTransition, error) {
	clean := strings.TrimSpace(answer)
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Done || item.Status == Cancelled || item.Status == InReview {
			return TaskRecord{}, errors.New("work item is not waiting for input")
		}
		if strings.TrimSpace(item.NeedsInput) == "" {
			return TaskRecord{}, nil
		}
		item.Status = InProgress
		if item.ExecutionState == ExecutionDelivered || item.ExecutionState == ExecutionTurnEnded {
			item.ExecutionState = ExecutionStarted
		}
		item.NeedsInput = ""
		item.NeedsInputOptions = InputOptions{}
		item.OwnerAsk = ""
		item.OwnerAction = ""
		item.FailureReason = ""
		item.PreReviewStatus = ""
		item.PreReviewNote = ""
		item.PreReviewTurn = protocol.TurnID{}
		return TaskRecord{Kind: RecordInputAnswered, Status: InProgress, Text: clean}, nil
	})
}

// MarkWorktreeCleaned records that the task's isolated managed worktree has
// been removed (after merge or cleanup) so the card no longer offers merge or
// worktree cleanup actions.
func (s *Store) MarkWorktreeCleaned(ctx context.Context, id uint64, tree protocol.WorktreeID) error {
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
	if !item.Finished() || !item.ManagedWorktree || tree == (protocol.WorktreeID{}) || item.Worktree != tree {
		return ErrRevisionConflict
	}
	data.guard = guardFromContext(ctx)
	previous := *item
	item.ManagedWorktree = false
	item.Worktree = protocol.WorktreeID{}
	_, err = s.commitItem(data, previous, item, TaskRecord{Kind: RecordEdited, Status: item.Status})
	return err
}

// MarkFailedWithDelta marks a task as abnormally stopped or failed so it does
// not linger in InProgress when its execution session fails or stops.
func (s *Store) MarkFailedWithDelta(id, revision uint64, reason string) (Item, InboxTransition, error) {
	return s.MarkFailedWithDeltaContext(context.Background(), id, revision, reason)
}

// MarkFailedWithDeltaContext lets an admission failure be recorded while the
// caller still holds the task guard.
func (s *Store) MarkFailedWithDeltaContext(ctx context.Context, id, revision uint64, reason string) (Item, InboxTransition, error) {
	clean := strings.TrimSpace(reason)
	return s.updateScopedWithDelta(ctx, id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Done || item.Status == Cancelled {
			return TaskRecord{}, errors.New("finished work item cannot be marked failed")
		}
		item.markFailed(clean)
		return TaskRecord{Kind: RecordMoved, Status: Failed, Text: clean}, nil
	})
}

func (item *Item) markFailed(reason string) {
	item.Status, item.FailureReason, item.NeedsInput = Failed, reason, ""
	item.NeedsInputOptions = InputOptions{}
	item.ReviewCommit = ""
	item.OwnerAsk, item.OwnerAction = "", ""
	item.PreReviewStatus, item.PreReviewTurn = "", protocol.TurnID{}
}

// RecordPreReviewTurn persists the queued pre-review turn ID without advancing
// the card's revision so concurrent tool calls do not hit a revision conflict.
func (s *Store) RecordPreReviewTurn(id, revision uint64, turn protocol.TurnID) error {
	if id == 0 || turn == (protocol.TurnID{}) {
		return errors.New("work item and pre-review turn are required")
	}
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
	if item.Revision != revision || (item.Status != InReview && item.Status != InProgress) || item.PreReviewStatus != PreReviewPending {
		return ErrRevisionConflict
	}
	if item.PreReviewTurn == turn {
		return nil
	}
	if item.PreReviewTurn != (protocol.TurnID{}) {
		return ErrRevisionConflict
	}
	item.PreReviewTurn = turn
	return s.save(data)
}

// ItemByPreReviewTurn looks up an item currently awaiting the given pre-review turn.
func (s *Store) ItemByPreReviewTurn(turn protocol.TurnID) (Item, bool, error) {
	if turn == (protocol.TurnID{}) {
		return Item{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, false, err
	}
	for _, it := range data.Items {
		if it.PreReviewTurn == turn {
			return it, true, nil
		}
	}
	return Item{}, false, nil
}

// ReturnPreReviewWithDelta sends an in-review task back to InProgress for
// automated rework during owner pre-review, incrementing PreReviewRound and
// returning exact inbox transitions (closing the open review item).
func (s *Store) ReturnPreReviewWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	clean := strings.TrimSpace(note)
	if clean == "" {
		return Item{}, InboxTransition{}, errors.New("rework feedback is required")
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview && !(item.Status == InProgress && item.PreReviewStatus == PreReviewPending) {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if err := checkWorkOwner(*item, InProgress, item.Owner); err != nil {
			return TaskRecord{}, err
		}
		item.Status, item.ReviewNote, item.NeedsInput, item.OwnerAsk, item.OwnerAction, item.FailureReason = InProgress, clean, "", "", "", ""
		item.PreReviewStatus = PreReviewReturned
		item.ReviewCommit = ""
		item.PreReviewNote = clean
		item.PreReviewTurn = protocol.TurnID{}
		item.PreReviewRound++
		if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != item.Node {
			item.RoutedReworkRevision = item.WorkRevision
		}
		return TaskRecord{Kind: RecordReturned, Status: InProgress, Text: clean}, nil
	})
}

// CompletePreReview records that owner pre-review finished. When ownerAsk is
// empty, the task is accepted directly to Done without interrupting the boss.
// When ownerAsk is non-empty, the task stays in InReview with OwnerAsk set for
// boss confirmation.
func (s *Store) CompletePreReview(id, revision uint64, summary string) (Item, error) {
	return s.CompletePreReviewWithAsk(id, revision, summary, "")
}

// CompletePreReviewWithAsk records owner pre-review completion with an optional
// ownerAsk describing what the boss needs to confirm or do.
func (s *Store) CompletePreReviewWithAsk(id, revision uint64, summary, ownerAsk string) (Item, error) {
	item, _, err := s.CompletePreReviewWithAskDelta(id, revision, summary, ownerAsk)
	return item, err
}

// CompletePreReviewWithAskDelta records owner pre-review completion and returns
// exact inbox delta transitions so H3 notifications stay synchronized.
func (s *Store) CompletePreReviewWithAskDelta(id, revision uint64, summary, ownerAsk string) (Item, InboxTransition, error) {
	return s.CompletePreReviewOutcomeWithDelta(id, revision, summary, "", ownerAsk)
}

// CompletePreReviewOutcomeWithDelta applies the coordinator's explicit post-run
// state decision: "done" (complete directly), "failed" (mark abnormal/failed),
// or "confirm"/"merge"/"reply" (wait on owner action with OwnerAction set).
func (s *Store) CompletePreReviewOutcomeWithDelta(id, revision uint64, summary, outcome, ownerAsk string) (Item, InboxTransition, error) {
	return s.CompletePreReviewStructuredWithDelta(id, revision, summary, outcome, ownerAsk, nil)
}

// ReviewOutcome resolves the final action for one member before checking its
// checkout. A shared batch can include both isolated and main worktrees.
func (item Item) ReviewOutcome(outcome, ask string) string {
	if outcome == "" || outcome == "done" || outcome == OwnerActionMerge && !item.ManagedWorktree {
		if ask != "" {
			return OwnerActionReply
		}
		if !item.ManagedWorktree {
			return "done"
		}
		return OwnerActionMerge
	}
	return outcome
}

// CompletePreReviewStructuredWithDelta applies the coordinator's explicit
// post-run outcome along with optional structured report sections.
func (s *Store) CompletePreReviewStructuredWithDelta(id, revision uint64, summary, outcome, ownerAsk string, sections []TaskSection) (Item, InboxTransition, error) {
	clean := strings.TrimSpace(summary)
	ask := strings.TrimSpace(ownerAsk)
	kind := strings.ToLower(strings.TrimSpace(outcome))
	switch kind {
	case "":
		if ask == "" {
			kind = "done"
		} else {
			kind = OwnerActionConfirm
		}
	case "done", "failed", OwnerActionConfirm, OwnerActionMerge, OwnerActionReply:
	default:
		return Item{}, InboxTransition{}, fmt.Errorf("invalid pre-review outcome %q", outcome)
	}
	normSections, err := NormalizeSections(sections)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview && !(item.Status == InProgress && item.PreReviewStatus == PreReviewPending) {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if item.awaitingReworkAdmission() {
			return TaskRecord{}, ErrRevisionConflict
		}
		item.PreReviewStatus = PreReviewPassed
		item.PreReviewNote = clean
		item.PreReviewTurn = protocol.TurnID{}
		if len(normSections) > 0 {
			item.ReportSections = SectionsOf(normSections)
		} else {
			item.ReportSections = ""
		}
		if clean != "" && strings.TrimSpace(item.Delivery) == "" {
			item.Delivery = clean
		}
		switch kind {
		case "done":
			item.Status = Done
			item.OwnerAsk = ""
			item.OwnerAction = ""
			item.FailureReason = ""
			item.ReviewNote = ""
			item.NeedsInput = ""
			item.NeedsInputOptions = InputOptions{}
			item.RoutedReworkRevision = 0
			return TaskRecord{Kind: RecordAccepted, Status: Done, Text: clean}, nil
		case "failed":
			reason := ask
			if reason == "" {
				reason = clean
			}
			item.PreReviewStatus = PreReviewFailed
			item.Status = Failed
			item.FailureReason = reason
			item.ReviewCommit = ""
			item.OwnerAsk = ""
			item.OwnerAction = ""
			item.NeedsInput = ""
			item.NeedsInputOptions = InputOptions{}
			item.RoutedReworkRevision = 0
			return TaskRecord{Kind: RecordMoved, Status: Failed, Text: reason}, nil
		default:
			item.Status = InReview
			item.OwnerAsk = ask
			item.OwnerAction = kind
			item.FailureReason = ""
			item.NeedsInput = ""
			item.NeedsInputOptions = InputOptions{}
			return TaskRecord{Kind: RecordEdited, Status: InReview, Text: clean}, nil
		}
	})
}

// RecordCompletedPreReviewReport attaches the coordinator's summary and
// structured report sections to an already-Done item after an automatic
// worktree merge accepted it.
func (s *Store) RecordCompletedPreReviewReport(id, revision uint64, summary string, sections []TaskSection) (Item, error) {
	clean := strings.TrimSpace(summary)
	normSections, err := NormalizeSections(sections)
	if err != nil {
		return Item{}, err
	}
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != Done {
			return TaskRecord{}, errors.New("work item is not done")
		}
		item.PreReviewNote = clean
		if len(normSections) > 0 {
			item.ReportSections = SectionsOf(normSections)
		}
		if clean != "" && strings.TrimSpace(item.Delivery) == "" {
			item.Delivery = clean
		}
		return TaskRecord{}, nil
	})
}

// AttachExternalRef upserts an external issue or channel reference by
// (Provider, Kind, ID) on an existing work item without overwriting distinct
// refs (so a card can retain both a Feishu thread and a GitHub/Linear issue).
func (s *Store) AttachExternalRef(id, revision uint64, ref protocol.ExternalRef) (Item, error) {
	if err := ref.Validate(); err != nil {
		return Item{}, err
	}
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		next, err := item.ExternalRefs.Upsert(ref)
		if err != nil {
			return TaskRecord{}, err
		}
		item.ExternalRefs = next
		return TaskRecord{Kind: RecordEdited}, nil
	})
}
