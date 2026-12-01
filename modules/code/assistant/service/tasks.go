package assistant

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
	draft.AcceptanceCriteria = strings.TrimSpace(draft.AcceptanceCriteria)
	draft.CreatedBy = strings.TrimSpace(draft.CreatedBy)
	draft.Acceptor = strings.TrimSpace(draft.Acceptor)
	if !validPrincipalToken(draft.CreatedBy) || !validPrincipalToken(draft.Acceptor) {
		return Draft{}, errors.New("invalid work item principal identifier")
	}
	var err error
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
	RecordDelivered       TaskRecordKind = "delivered"
	RecordReturned        TaskRecordKind = "returned"
	RecordAccepted        TaskRecordKind = "accepted"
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
	latest := make([]uint64, len(data.Items))
	for i, record := range data.Records {
		if err := data.indexRecord(record, latest); err != nil {
			return fmt.Errorf("invalid work item history at position %d: %w", i+1, err)
		}
	}
	return nil
}

func (data *storeData) indexRecord(record TaskRecord, latest []uint64) error {
	item, err := data.item(record.ItemID)
	if err != nil {
		return err
	}
	if record.Revision <= latest[item.ID-1] || record.Revision > item.Revision {
		return errors.New("invalid revision")
	}
	latest[item.ID-1] = record.Revision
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
	case RecordCreated, RecordEdited, RecordMoved, RecordSessionLinked, RecordReassigned, RecordStartIntent, RecordStartFailed, RecordProgress, RecordDelivered, RecordReturned, RecordAccepted:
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
	draft, err := normalizeTaskDraft(draft)
	if err != nil {
		return Item{}, err
	}
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		if draft.Project != item.Project && item.executionProjectLocked() {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		if err := checkWorkOwner(*item, item.Status, draft.Owner); err != nil {
			return TaskRecord{}, err
		}
		record := TaskRecord{Kind: RecordEdited, PreviousOwner: item.Owner, Owner: draft.Owner}
		item.Title, item.Description, item.AcceptanceCriteria = draft.Title, draft.Description, draft.AcceptanceCriteria
		item.Owner, item.Project = draft.Owner, draft.Project
		return record, nil
	})
}

// Claim records the human owner and the project selected in the start form
// together, without dispatching or changing an existing execution.
func (s *Store) Claim(id, revision uint64, project protocol.ProjectID) (Item, error) {
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != Todo && item.Status != InProgress || item.PendingStart != "" || item.Assignment != (protocol.SessionID{}) {
			return TaskRecord{}, errors.New("task cannot be claimed for manual execution")
		}
		if item.Project != project && item.executionProjectLocked() {
			return TaskRecord{}, ErrExecutionProjectLocked
		}
		record := TaskRecord{Kind: RecordMoved, PreviousStatus: item.Status, Status: InProgress, PreviousOwner: item.Owner, Owner: "self"}
		item.Owner, item.Project, item.Status, item.NeedsInput = "self", project, InProgress, ""
		return record, nil
	})
}

// Move sets the status without changing the primary owner or execution.
// Entering InProgress manually requires an owner, but legacy work already
// there can still be read and moved out without reassigning it first.
func (s *Store) Move(id, revision uint64, status Status) (Item, error) {
	item, _, err := s.moveWithDelta(id, revision, status, nil)
	return item, err
}

// MoveWithDelta moves the work item and returns exact inbox delta transitions.
func (s *Store) MoveWithDelta(id, revision uint64, status Status) (Item, InboxTransition, error) {
	return s.moveWithDelta(id, revision, status, nil)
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
	return s.moveWithDelta(id, revision, status, &owner)
}

func (s *Store) moveWithDelta(id, revision uint64, status Status, owner *string) (Item, InboxTransition, error) {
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
		record := TaskRecord{Kind: RecordMoved, PreviousStatus: item.Status, Status: status, PreviousOwner: item.Owner, Owner: nextOwner}
		if item.Status != status {
			item.NeedsInput = ""
			item.PendingDelivery = ""
			item.PendingDeliveryTurn = protocol.TurnID{}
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
	text = strings.TrimSpace(text)
	if text == "" {
		return Item{}, InboxTransition{}, errors.New("work item delivery is required")
	}
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InProgress && item.Status != InReview {
			return TaskRecord{}, errors.New("work item is not ready for delivery")
		}
		item.Status, item.Delivery, item.PendingDelivery, item.PendingDeliveryTurn, item.ReviewNote, item.NeedsInput = InReview, text, "", protocol.TurnID{}, "", ""
		item.PreReviewStatus, item.PreReviewNote = "", ""
		item.DeliveryVersion++
		return TaskRecord{Kind: RecordDelivered, Status: InReview, Text: text}, nil
	})
}

// Return sends work under review (or a late unaccepted delivery received after
// manual Done) back for work, retaining its last delivery.
func (s *Store) Return(id, revision uint64, note string) (Item, error) {
	item, _, err := s.reviewWithDelta(id, revision, InProgress, RecordReturned, note)
	return item, err
}

// ReturnWithDelta sends work back for revision and returns exact inbox delta transitions.
func (s *Store) ReturnWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	return s.reviewWithDelta(id, revision, InProgress, RecordReturned, note)
}

// Accept completes work under review (or formally accepts a late unaccepted
// delivery received after manual Done), retaining its accepted delivery.
func (s *Store) Accept(id, revision uint64, note string) (Item, error) {
	item, _, err := s.reviewWithDelta(id, revision, Done, RecordAccepted, note)
	return item, err
}

// AcceptWithDelta completes work under review and returns exact inbox delta transitions.
func (s *Store) AcceptWithDelta(id, revision uint64, note string) (Item, InboxTransition, error) {
	return s.reviewWithDelta(id, revision, Done, RecordAccepted, note)
}

func (s *Store) reviewWithDelta(id, revision uint64, status Status, kind TaskRecordKind, note string) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		latePending := item.Status == Done && item.PendingDelivery != ""
		if item.Status != InReview && !latePending {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if err := checkWorkOwner(*item, status, item.Owner); err != nil {
			return TaskRecord{}, err
		}
		if latePending {
			item.Delivery = item.PendingDelivery
			if item.PendingDeliveryTurn != (protocol.TurnID{}) {
				item.WorkDeliveryTurn = item.PendingDeliveryTurn
			}
			item.PendingDelivery = ""
			item.PendingDeliveryTurn = protocol.TurnID{}
		}
		item.Status, item.ReviewNote, item.NeedsInput = status, strings.TrimSpace(note), ""
		if status == Done {
			item.PreReviewStatus, item.PreReviewNote, item.PreReviewRound = "", "", 0
		}
		return TaskRecord{Kind: kind, Status: status, Text: item.ReviewNote}, nil
	})
}

// StartPreReview marks an in-review delivery as undergoing AI owner pre-review.
func (s *Store) StartPreReview(id, revision uint64) (Item, error) {
	item, _, err := s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		item.PreReviewStatus = PreReviewPending
		item.PreReviewNote = ""
		return TaskRecord{Kind: RecordEdited, Status: item.Status}, nil
	})
	return item, err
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
		if item.Status != InReview {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if err := checkWorkOwner(*item, InProgress, item.Owner); err != nil {
			return TaskRecord{}, err
		}
		item.Status, item.ReviewNote, item.NeedsInput = InProgress, clean, ""
		item.PreReviewStatus = PreReviewReturned
		item.PreReviewNote = clean
		item.PreReviewRound++
		return TaskRecord{Kind: RecordReturned, Status: InProgress, Text: clean}, nil
	})
}

// CompletePreReview records that owner pre-review finished and leaves the task
// in InReview for human final acceptance. If an open InboxReview item exists,
// its body is updated with the owner's concise pre-review summary.
func (s *Store) CompletePreReview(id, revision uint64, summary string) (Item, error) {
	clean := strings.TrimSpace(summary)
	item, _, err := s.updateScopedWithDelta(context.Background(), id, revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		item.PreReviewStatus = PreReviewPassed
		item.PreReviewNote = clean
		if clean != "" {
			for i := range data.Inbox {
				entry := &data.Inbox[i]
				if entry.Kind == InboxReview && entry.State == InboxOpen && entry.Item == item.ID && entry.Project == item.Project {
					entry.Body = clean
				}
			}
		}
		return TaskRecord{Kind: RecordEdited, Status: InReview, Text: clean}, nil
	})
	return item, err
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
