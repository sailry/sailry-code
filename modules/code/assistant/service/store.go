// Package assistant stores profile-local work items and group definitions independently of session activity.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Status is a work item's explicit workflow state.
type Status string

const (
	Todo       Status = "todo"
	InProgress Status = "in_progress"
	InReview   Status = "in_review"
	Done       Status = "done"
)

func (s Status) valid() bool {
	return s == Todo || s == InProgress || s == InReview || s == Done
}

// Item is a work item and its optional session reference within Node.
// For dispatched project work, Session is the originating discussion, if any,
// and Assignment is the independent work session. Old cards can identify a real
// delegated child in Assignment; they are retained without reimporting it.
// WorkExecutor records the confirmed Node dispatch target, independent of Owner.
// CreatedAt and UpdatedAt are Unix milliseconds, or zero when unknown.
type Item struct {
	ID                 uint64             `json:"id"`
	Revision           uint64             `json:"revision"`
	CreatedAt          int64              `json:"created_at,omitempty"`
	UpdatedAt          int64              `json:"updated_at,omitempty"`
	Title              string             `json:"title"`
	Status             Status             `json:"status"`
	Node               protocol.NodeID    `json:"node,omitzero"`
	Project            protocol.ProjectID `json:"project,omitzero"`
	Session            protocol.SessionID `json:"session,omitzero"`
	Assignment         protocol.SessionID `json:"assignment,omitzero"`
	Target             string             `json:"target"`
	Description        string             `json:"description,omitempty"`
	AcceptanceCriteria string             `json:"acceptance_criteria,omitempty"`
	Owner              string             `json:"owner,omitempty"`
	ExecutionState     ExecutionState     `json:"execution_state,omitempty"`
	Progress           string             `json:"progress,omitempty"`
	Delivery           string             `json:"delivery,omitempty"`
	ReviewNote         string             `json:"review_note,omitempty"`
	WorkID             protocol.RequestID `json:"work_id,omitzero"`
	WorkRevision       uint64             `json:"work_revision,omitempty"`
	WorkExecutor       string             `json:"work_executor,omitempty"`
	WorkTurn           protocol.TurnID    `json:"work_turn,omitzero"`          // Original dispatch turn, not a follow-up report.
	WorkDeliveryTurn   protocol.TurnID    `json:"work_delivery_turn,omitzero"` // Last applied Node delivery, if known.
	NeedsInput         string             `json:"needs_input,omitempty"`
	PendingStart       string             `json:"pending_start,omitempty"` // Original prepared request, for inspection.
}

// Draft supplies the initial fields of a new work item. If Session is set,
// the caller must have resolved it under Node.
type Draft struct {
	Title              string
	Node               protocol.NodeID
	Project            protocol.ProjectID
	Session            protocol.SessionID
	Target             string
	Description        string
	AcceptanceCriteria string
	Owner              string
}

const (
	storeFilename = "assistant-work-items.json"
	storeVersion  = 1
)

// ErrRevisionConflict indicates that an item has changed since it was read.
var ErrRevisionConflict = errors.New("work item revision conflict")

// Serialize read-modify-write across Store handles in this process, even when
// more than one handle opens the same profile.
var storeMu sync.Mutex

type storeData struct {
	Version  int          `json:"version"`
	Items    []Item       `json:"items"`
	Bindings []Binding    `json:"conversations,omitempty"`
	Groups   []Group      `json:"groups,omitempty"`
	Records  []TaskRecord `json:"task_history,omitempty"`

	assignments map[assignmentKey]uint64 // Current and historical assignment owners, rebuilt on load.
	workIDs     map[nodeWorkKey]uint64   // Node work IDs and pending start reservations, rebuilt on load.
}

// Store reads and writes the Assistant data owned by a single profile.
type Store struct {
	path    string
	pathErr error
}

// NewStore uses the supplied profile directory. Store operations reject an
// empty argument instead of defaulting to the working directory.
func NewStore(profileDir string) *Store {
	if strings.TrimSpace(profileDir) == "" {
		return &Store{}
	}
	path, err := filepath.Abs(filepath.Join(profileDir, storeFilename))
	return &Store{path: path, pathErr: err}
}

// List returns work items in creation order.
func (s *Store) List() ([]Item, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	return data.Items, err
}

// Create appends a work item in Todo, even if the draft includes a session.
func (s *Store) Create(draft Draft) (Item, error) {
	return s.create(context.Background(), draft, protocol.RequestID{})
}

func (s *Store) create(ctx context.Context, draft Draft, workID protocol.RequestID) (Item, error) {
	draft, err := normalizeTaskDraft(draft)
	if err != nil {
		return Item{}, err
	}
	if err := checkWorkOwner(Item{}, Todo, draft.Owner); err != nil {
		return Item{}, err
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	now := time.Now().UnixMilli()
	item := Item{
		ID: uint64(len(data.Items)) + 1, Revision: 1, Title: draft.Title, Status: Todo,
		Node: draft.Node, Project: draft.Project, Session: draft.Session, Target: draft.Target,
		Description: draft.Description, AcceptanceCriteria: draft.AcceptanceCriteria, Owner: draft.Owner,
		CreatedAt: now, UpdatedAt: now, WorkID: workID,
	}
	if err := data.indexNodeWork(item); err != nil {
		return Item{}, err
	}
	data.Items = append(data.Items, item)
	data.appendRecord(item, TaskRecord{Kind: RecordCreated, Owner: item.Owner, Session: item.Session, Status: Todo, WorkID: workID})
	if err := ctx.Err(); err != nil {
		return Item{}, err
	}
	if err := s.save(data); err != nil {
		return Item{}, err
	}
	return item, nil
}

// Link sets the session reference without changing the work item's status.
// The caller must resolve the session under the item's Node before linking it.
// An item with an execution keeps the parent recorded for that execution.
func (s *Store) Link(id, revision uint64, session protocol.SessionID) (Item, error) {
	if session == (protocol.SessionID{}) {
		return Item{}, errors.New("session ID is required")
	}
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if (item.Assignment != (protocol.SessionID{}) || item.WorkRevision != 0) && item.Session != session {
			return TaskRecord{}, errors.New("cannot change the parent session of an assigned work item")
		}
		previous := item.Session
		item.Session = session
		return TaskRecord{Kind: RecordSessionLinked, Session: session, PreviousSession: previous}, nil
	})
}

func (data *storeData) item(id uint64) (*Item, error) {
	if id == 0 || id > uint64(len(data.Items)) {
		return nil, fmt.Errorf("work item %d not found", id)
	}
	return &data.Items[id-1], nil
}

func (s *Store) update(id, revision uint64, edit func(*storeData, *Item) (TaskRecord, error)) (Item, error) {
	return s.updateScoped(context.Background(), id, revision, nil, edit)
}

func (s *Store) updateScoped(ctx context.Context, id, revision uint64, scope *projectTaskScope, edit func(*storeData, *Item) (TaskRecord, error)) (Item, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	item, err := data.item(id)
	if scope != nil && (err != nil || !scope.matches(*item)) {
		return Item{}, errProjectTaskUnavailable
	}
	if err != nil {
		return Item{}, err
	}
	if item.Revision != revision {
		return Item{}, ErrRevisionConflict
	}
	previous := *item
	record, err := edit(&data, item)
	if err != nil {
		return Item{}, err
	}
	if err := ctx.Err(); err != nil {
		return Item{}, err
	}
	if *item == previous {
		return *item, nil
	}
	return s.commitItem(data, item, record)
}

func (s *Store) commitItem(data storeData, item *Item, record TaskRecord) (Item, error) {
	if err := data.recordChange(item, record); err != nil {
		return Item{}, err
	}
	if err := s.save(data); err != nil {
		return Item{}, err
	}
	return *item, nil
}

func (data *storeData) recordChange(item *Item, record TaskRecord) error {
	if item.Revision == math.MaxUint64 {
		return errors.New("work item revision exhausted")
	}
	item.Revision++
	if record.At == 0 {
		record.At = time.Now().UnixMilli()
	}
	item.UpdatedAt = max(item.CreatedAt, item.UpdatedAt, record.At)
	data.appendRecord(*item, record)
	return nil
}

func (s *Store) load() (storeData, error) {
	if s.pathErr != nil {
		return storeData{}, s.pathErr
	}
	if s.path == "" {
		return storeData{}, errors.New("assistant profile directory is required")
	}
	data := storeData{assignments: make(map[assignmentKey]uint64), workIDs: make(map[nodeWorkKey]uint64)}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		data.Version = storeVersion
		data.Items = []Item{}
		return data, nil
	}
	if err != nil {
		return storeData{}, err
	}
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return storeData{}, fmt.Errorf("read work item store: %w", err)
	}
	if data.Version != storeVersion {
		return storeData{}, fmt.Errorf("unsupported work item store version %d", data.Version)
	}
	if err := decoder.Decode(new(any)); err != io.EOF || data.Items == nil {
		return storeData{}, errors.New("invalid work item store")
	}
	for i, item := range data.Items {
		if item.ID != uint64(i)+1 || item.Revision == 0 || strings.TrimSpace(item.Title) == "" || !item.Status.valid() || !validOwner(item.Owner) {
			return storeData{}, fmt.Errorf("invalid work item at position %d", i+1)
		}
		if item.ExecutionState != "" && (!item.ExecutionState.valid() || item.Assignment == (protocol.SessionID{})) {
			return storeData{}, fmt.Errorf("invalid execution state at work item %d", item.ID)
		}
		if item.Assignment != (protocol.SessionID{}) && !data.indexAssignment(item, item.Assignment, item.Session) {
			return storeData{}, fmt.Errorf("invalid assignment at work item %d", item.ID)
		}
		if err := data.indexNodeWork(item); err != nil {
			return storeData{}, fmt.Errorf("invalid Node work at item %d: %w", item.ID, err)
		}
	}
	if err := data.indexHistory(); err != nil {
		return storeData{}, err
	}
	seen := make(map[Scope]bool, len(data.Bindings))
	for _, binding := range data.Bindings {
		if seen[binding.Scope] || !binding.valid() {
			return storeData{}, errors.New("invalid assistant conversation binding")
		}
		seen[binding.Scope] = true
	}
	groups := make(map[GroupID]bool, len(data.Groups))
	for _, group := range data.Groups {
		if !group.ID.valid() || groups[group.ID] || group.Name == "" || strings.TrimSpace(group.Name) != group.Name || !validGroupMembers(group.Members) {
			return storeData{}, errors.New("invalid assistant group")
		}
		groups[group.ID] = true
	}
	return data, nil
}

func (s *Store) save(data storeData) error {
	file, err := os.CreateTemp(filepath.Dir(s.path), ".assistant-work-items-*.tmp")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	defer file.Close()

	if err := json.NewEncoder(file).Encode(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Do not touch the previous file until the replacement is complete.
	if err := os.Rename(name, s.path); err != nil {
		return err
	}
	s.notifySubscribers()
	return nil
}
