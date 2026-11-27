// Package assistant stores profile-local work items and group definitions independently of session activity.
package assistant

import (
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
// For dispatched project work, Session is the originating discussion and
// Assignment is the independent work session. Old cards can identify a real
// delegated child in Assignment; they are retained without reimporting it.
// CreatedAt and UpdatedAt are Unix milliseconds, or zero when unknown.
type Item struct {
	ID         uint64             `json:"id"`
	Revision   uint64             `json:"revision"`
	CreatedAt  int64              `json:"created_at,omitempty"`
	UpdatedAt  int64              `json:"updated_at,omitempty"`
	Title      string             `json:"title"`
	Status     Status             `json:"status"`
	Node       protocol.NodeID    `json:"node,omitzero"`
	Project    protocol.ProjectID `json:"project,omitzero"`
	Session    protocol.SessionID `json:"session,omitzero"`
	Assignment protocol.SessionID `json:"assignment,omitzero"`
	Target     string             `json:"target"`
}

// Draft supplies the initial fields of a new work item. If Session is set,
// the caller must have resolved it under Node.
type Draft struct {
	Title   string
	Node    protocol.NodeID
	Project protocol.ProjectID
	Session protocol.SessionID
	Target  string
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
	Version  int       `json:"version"`
	Items    []Item    `json:"items"`
	Bindings []Binding `json:"conversations,omitempty"`
	Groups   []Group   `json:"groups,omitempty"`

	assignments map[assignmentKey]bool // Rebuilt from Items on load.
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
	if strings.TrimSpace(draft.Title) == "" {
		return Item{}, errors.New("work item title is required")
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	now := time.Now().UnixMilli()
	item := Item{
		ID: uint64(len(data.Items)) + 1, Revision: 1, Title: strings.TrimSpace(draft.Title), Status: Todo,
		Node: draft.Node, Project: draft.Project, Session: draft.Session, Target: draft.Target,
		CreatedAt: now, UpdatedAt: now,
	}
	data.Items = append(data.Items, item)
	if err := s.save(data); err != nil {
		return Item{}, err
	}
	return item, nil
}

// Move sets the work item's status without changing its session reference.
func (s *Store) Move(id, revision uint64, status Status) (Item, error) {
	if !status.valid() {
		return Item{}, fmt.Errorf("invalid work item status %q", status)
	}
	return s.update(id, revision, func(item *Item) { item.Status = status })
}

// Link sets the session reference without changing the work item's status.
// The caller must resolve the session under the item's Node before linking it.
// A delegated item keeps its dispatching parent.
func (s *Store) Link(id, revision uint64, session protocol.SessionID) (Item, error) {
	if session == (protocol.SessionID{}) {
		return Item{}, errors.New("session ID is required")
	}
	return s.update(id, revision, func(item *Item) { item.Session = session })
}

func (s *Store) update(id, revision uint64, edit func(*Item)) (Item, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	if id == 0 || id > uint64(len(data.Items)) {
		return Item{}, fmt.Errorf("work item %d not found", id)
	}
	item := &data.Items[id-1]
	if item.Revision != revision {
		return Item{}, ErrRevisionConflict
	}
	previous := *item
	edit(item)
	if item.Assignment != (protocol.SessionID{}) && item.Session != previous.Session {
		return Item{}, errors.New("cannot change the parent session of a delegated work item")
	}
	if *item == previous {
		return *item, nil
	}
	if revision == math.MaxUint64 {
		return Item{}, errors.New("work item revision exhausted")
	}
	item.Revision++
	item.UpdatedAt = time.Now().UnixMilli()
	if err := s.save(data); err != nil {
		return Item{}, err
	}
	return *item, nil
}

func (s *Store) load() (storeData, error) {
	if s.pathErr != nil {
		return storeData{}, s.pathErr
	}
	if s.path == "" {
		return storeData{}, errors.New("assistant profile directory is required")
	}
	data := storeData{assignments: make(map[assignmentKey]bool)}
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
		if item.ID != uint64(i)+1 || item.Revision == 0 || strings.TrimSpace(item.Title) == "" || !item.Status.valid() {
			return storeData{}, fmt.Errorf("invalid work item at position %d", i+1)
		}
		if item.Assignment != (protocol.SessionID{}) {
			key := assignmentKey{item.Node, item.Assignment}
			if !key.validFor(item.Session) || data.assignments[key] {
				return storeData{}, fmt.Errorf("invalid assignment at work item %d", item.ID)
			}
			data.assignments[key] = true
		}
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
	return os.Rename(name, s.path)
}
