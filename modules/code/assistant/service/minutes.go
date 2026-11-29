package assistant

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	MeetingMinutesPending   = "pending"
	MeetingMinutesConfirmed = "confirmed"
	MeetingMinutesDismissed = "dismissed"

	maxClosedMeetingMinutes     = 200
	maxMeetingTitleBytes        = 200
	maxMeetingSummaryBytes      = 4096
	maxMeetingDecisions         = 20
	maxMeetingDecisionBytes     = 512
	maxMeetingProposedTodos     = 20
	maxMeetingTodoTitleBytes    = 200
	maxMeetingTodoDescBytes     = 2048
	maxMeetingTodoCriteriaBytes = 1024
)

// ErrMeetingMinutesNotFound indicates that a meeting minutes record does not exist.
var ErrMeetingMinutesNotFound = errors.New("meeting minutes not found")

// ProposedTodo is a structured action item proposed at the end of a group-chat
// meeting. It is never added to the Kanban board automatically; the owner must
// explicitly confirm which proposals to create.
type ProposedTodo struct {
	ID                 uint64             `json:"id"`
	Title              string             `json:"title"`
	Description        string             `json:"description,omitempty"`
	AcceptanceCriteria string             `json:"acceptance_criteria,omitempty"`
	Project            protocol.ProjectID `json:"project,omitzero"`
	Owner              string             `json:"owner,omitempty"`
	CreatedItemID      uint64             `json:"created_item_id,omitempty"`
}

// MeetingMinutes stores concise minutes and proposed todos for a group chat session.
type MeetingMinutes struct {
	ID         uint64             `json:"id"`
	Session    protocol.SessionID `json:"session"`
	GroupKey   string             `json:"group_key,omitempty"`
	Title      string             `json:"title"`
	Summary    string             `json:"summary"`
	Decisions  []string           `json:"decisions,omitempty"`
	Todos      []ProposedTodo     `json:"todos,omitempty"`
	State      string             `json:"state"` // "pending" | "confirmed" | "dismissed"
	CreatedAt  int64              `json:"created_at"`
	ResolvedAt int64              `json:"resolved_at,omitempty"`
}

func validMeetingMinutesState(state string) bool {
	return state == MeetingMinutesPending || state == MeetingMinutesConfirmed || state == MeetingMinutesDismissed
}

func cloneMeetingMinutes(m MeetingMinutes) MeetingMinutes {
	m.Decisions = slices.Clone(m.Decisions)
	m.Todos = slices.Clone(m.Todos)
	return m
}

func validMinutesGroupKey(key string) bool {
	if key == "" || key == "sailry" {
		return true
	}
	return IsGroupKey(key)
}

func sanitizeMultilineText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ' '
		}
		return r
	}, s)
	return strings.TrimSpace(clean)
}

func normalizeMeetingMinutesDraft(draft MeetingMinutes) (MeetingMinutes, error) {
	if draft.Session == (protocol.SessionID{}) {
		return MeetingMinutes{}, errors.New("meeting minutes session is required")
	}
	draft.GroupKey = strings.TrimSpace(draft.GroupKey)
	if !validMinutesGroupKey(draft.GroupKey) {
		return MeetingMinutes{}, fmt.Errorf("invalid meeting group key %q", draft.GroupKey)
	}
	draft.Title = sanitizeSingleLine(draft.Title)
	if draft.Title == "" {
		return MeetingMinutes{}, errors.New("meeting minutes title is required")
	}
	if len(draft.Title) > maxMeetingTitleBytes {
		return MeetingMinutes{}, fmt.Errorf("meeting minutes title exceeds %d bytes", maxMeetingTitleBytes)
	}
	draft.Summary = sanitizeMultilineText(draft.Summary)
	if draft.Summary == "" {
		return MeetingMinutes{}, errors.New("meeting minutes summary is required")
	}
	if len(draft.Summary) > maxMeetingSummaryBytes {
		return MeetingMinutes{}, fmt.Errorf("meeting minutes summary exceeds %d bytes", maxMeetingSummaryBytes)
	}
	if len(draft.Decisions) > maxMeetingDecisions {
		return MeetingMinutes{}, fmt.Errorf("meeting decisions exceed %d entries", maxMeetingDecisions)
	}
	if len(draft.Decisions) > 0 {
		decisions := make([]string, 0, len(draft.Decisions))
		for _, raw := range draft.Decisions {
			clean := sanitizeMultilineText(raw)
			if clean == "" {
				continue
			}
			if len(clean) > maxMeetingDecisionBytes {
				return MeetingMinutes{}, fmt.Errorf("meeting decision exceeds %d bytes", maxMeetingDecisionBytes)
			}
			decisions = append(decisions, clean)
		}
		draft.Decisions = decisions
	} else {
		draft.Decisions = nil
	}
	if len(draft.Todos) > maxMeetingProposedTodos {
		return MeetingMinutes{}, fmt.Errorf("proposed todos exceed %d entries", maxMeetingProposedTodos)
	}
	if len(draft.Todos) > 0 {
		todos := make([]ProposedTodo, 0, len(draft.Todos))
		for i, raw := range draft.Todos {
			title := sanitizeSingleLine(raw.Title)
			if title == "" {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d title is required", i+1)
			}
			if len(title) > maxMeetingTodoTitleBytes {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d title exceeds %d bytes", i+1, maxMeetingTodoTitleBytes)
			}
			desc := sanitizeMultilineText(raw.Description)
			if len(desc) > maxMeetingTodoDescBytes {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d description exceeds %d bytes", i+1, maxMeetingTodoDescBytes)
			}
			criteria := sanitizeMultilineText(raw.AcceptanceCriteria)
			if len(criteria) > maxMeetingTodoCriteriaBytes {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d acceptance criteria exceeds %d bytes", i+1, maxMeetingTodoCriteriaBytes)
			}
			owner, err := normalizeOwner(raw.Owner)
			if err != nil {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d: %w", i+1, err)
			}
			if owner == OwnerModel {
				return MeetingMinutes{}, fmt.Errorf("proposed todo %d cannot assign model owner", i+1)
			}
			todos = append(todos, ProposedTodo{
				ID:                 uint64(i + 1),
				Title:              title,
				Description:        desc,
				AcceptanceCriteria: criteria,
				Project:            raw.Project,
				Owner:              owner,
			})
		}
		draft.Todos = todos
	} else {
		draft.Todos = nil
	}
	return draft, nil
}

func validateStoredMeetingMinutes(m MeetingMinutes) error {
	if m.ID == 0 || m.Session == (protocol.SessionID{}) || !validMeetingMinutesState(m.State) || !validMinutesGroupKey(m.GroupKey) {
		return errors.New("invalid meeting minutes")
	}
	if strings.TrimSpace(m.Title) == "" || len(m.Title) > maxMeetingTitleBytes ||
		strings.TrimSpace(m.Summary) == "" || len(m.Summary) > maxMeetingSummaryBytes {
		return errors.New("invalid meeting minutes content")
	}
	if len(m.Decisions) > maxMeetingDecisions {
		return errors.New("invalid meeting minutes decisions")
	}
	for _, d := range m.Decisions {
		if len(d) > maxMeetingDecisionBytes || strings.ContainsFunc(d, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
			return errors.New("invalid meeting minutes decision")
		}
	}
	if len(m.Todos) > maxMeetingProposedTodos {
		return errors.New("invalid meeting minutes todos")
	}
	seenTodos := make(map[uint64]bool, len(m.Todos))
	for _, td := range m.Todos {
		if td.ID == 0 || seenTodos[td.ID] || strings.TrimSpace(td.Title) == "" || len(td.Title) > maxMeetingTodoTitleBytes ||
			len(td.Description) > maxMeetingTodoDescBytes || len(td.AcceptanceCriteria) > maxMeetingTodoCriteriaBytes || !validOwner(td.Owner) {
			return errors.New("invalid meeting minutes proposed todo")
		}
		seenTodos[td.ID] = true
	}
	return nil
}

func (data *storeData) validateP2() (bool, error) {
	dropped := false
	if err := validateStoredOwnerDigestConfig(data.DigestConfig); err != nil {
		slog.Warn("assistant store: resetting invalid owner digest config", "err", err)
		data.DigestConfig = nil
		dropped = true
	}
	type wakeKey struct {
		project protocol.ProjectID
		day     string
	}
	seenWake := make(map[wakeKey]bool, len(data.WakeUsage))
	keptWake := data.WakeUsage[:0]
	for _, u := range data.WakeUsage {
		if err := validateStoredWakeUsage(u); err != nil {
			slog.Warn("assistant store: dropping invalid project wake usage entry", "project", u.Project.String(), "day", u.Day, "err", err)
			dropped = true
			continue
		}
		k := wakeKey{u.Project, u.Day}
		if seenWake[k] {
			slog.Warn("assistant store: dropping duplicate project wake usage entry", "project", u.Project.String(), "day", u.Day)
			dropped = true
			continue
		}
		seenWake[k] = true
		keptWake = append(keptWake, u)
	}
	data.WakeUsage = keptWake

	var maxMinutesID uint64
	seenMinutes := make(map[uint64]bool, len(data.Minutes))
	keptMinutes := data.Minutes[:0]
	for _, m := range data.Minutes {
		if m.ID == 0 || seenMinutes[m.ID] {
			slog.Warn("assistant store: dropping invalid or duplicate meeting minutes", "id", m.ID)
			dropped = true
			continue
		}
		if err := validateStoredMeetingMinutes(m); err != nil {
			slog.Warn("assistant store: dropping invalid meeting minutes", "id", m.ID, "err", err)
			dropped = true
			continue
		}
		seenMinutes[m.ID] = true
		if m.ID > maxMinutesID {
			maxMinutesID = m.ID
		}
		keptMinutes = append(keptMinutes, m)
	}
	data.Minutes = keptMinutes
	if data.NextMinutesID != 0 && data.NextMinutesID <= maxMinutesID {
		slog.Warn("assistant store: repairing minutes ID counter", "next", data.NextMinutesID, "max", maxMinutesID)
		data.NextMinutesID = maxMinutesID + 1
	}
	if len(data.WakeHandled) > 0 {
		type handledKey struct {
			eventID string
			kind    string
		}
		seenHandled := make(map[handledKey]bool, len(data.WakeHandled))
		kept := data.WakeHandled[:0]
		for _, w := range data.WakeHandled {
			if err := validateStoredWakeHandled(w); err != nil {
				slog.Warn("assistant store: dropping invalid wake_handled entry", "event_id", w.EventID, "kind", w.Kind, "err", err)
				dropped = true
				continue
			}
			k := handledKey{w.EventID, w.Kind}
			if seenHandled[k] {
				dropped = true
				continue
			}
			seenHandled[k] = true
			kept = append(kept, w)
		}
		data.WakeHandled = kept
	}
	if len(data.PendingBriefWakes) > 0 {
		type pendingKey struct {
			project protocol.ProjectID
			eventID string
		}
		seenPending := make(map[pendingKey]bool, len(data.PendingBriefWakes))
		keptPending := data.PendingBriefWakes[:0]
		for _, p := range data.PendingBriefWakes {
			if err := validateStoredPendingBriefWake(p); err != nil {
				slog.Warn("assistant store: dropping invalid pending_brief_wake entry", "project", p.Project.String(), "event_id", p.EventID, "err", err)
				dropped = true
				continue
			}
			k := pendingKey{p.Project, p.EventID}
			if seenPending[k] {
				dropped = true
				continue
			}
			seenPending[k] = true
			keptPending = append(keptPending, p)
		}
		data.PendingBriefWakes = keptPending
	}
	droppedP3, err := data.validateP3()
	return dropped || droppedP3, err
}

func (data *storeData) allocMinutesID() (uint64, error) {
	return allocNextID(&data.NextMinutesID, data.Minutes, func(m MeetingMinutes) uint64 { return m.ID }, "meeting minutes ID space exhausted")
}

func (data *storeData) pruneClosedMinutes() {
	type closedRef struct {
		index      int
		resolvedAt int64
		createdAt  int64
		id         uint64
	}
	var closed []closedRef
	for i, m := range data.Minutes {
		if m.State != MeetingMinutesPending {
			closed = append(closed, closedRef{
				index:      i,
				resolvedAt: m.ResolvedAt,
				createdAt:  m.CreatedAt,
				id:         m.ID,
			})
		}
	}
	excess := len(closed) - maxClosedMeetingMinutes
	if excess <= 0 {
		return
	}
	slices.SortStableFunc(closed, func(a, b closedRef) int {
		if a.resolvedAt != b.resolvedAt {
			if a.resolvedAt < b.resolvedAt {
				return -1
			}
			return 1
		}
		if a.createdAt != b.createdAt {
			if a.createdAt < b.createdAt {
				return -1
			}
			return 1
		}
		if a.id < b.id {
			return -1
		}
		return 1
	})
	drop := make(map[int]bool, excess)
	for i := 0; i < excess; i++ {
		drop[closed[i].index] = true
	}
	kept := data.Minutes[:0]
	for i, m := range data.Minutes {
		if !drop[i] {
			kept = append(kept, m)
		}
	}
	data.Minutes = kept
}

func sortMeetingMinutes(list []MeetingMinutes) {
	slices.SortStableFunc(list, func(a, b MeetingMinutes) int {
		aPending, bPending := a.State == MeetingMinutesPending, b.State == MeetingMinutesPending
		if aPending != bPending {
			if aPending {
				return -1
			}
			return 1
		}
		if a.CreatedAt != b.CreatedAt {
			if a.CreatedAt > b.CreatedAt {
				return -1
			}
			return 1
		}
		if a.ID > b.ID {
			return -1
		}
		if a.ID < b.ID {
			return 1
		}
		return 0
	})
}

// SaveMeetingMinutes stores a newly generated group-chat meeting minutes
// proposal in Pending state without creating any board work items.
func (s *Store) SaveMeetingMinutes(draft MeetingMinutes) (MeetingMinutes, error) {
	normalized, err := normalizeMeetingMinutesDraft(draft)
	if err != nil {
		return MeetingMinutes{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return MeetingMinutes{}, err
	}
	id, err := data.allocMinutesID()
	if err != nil {
		return MeetingMinutes{}, err
	}
	now := time.Now().UnixMilli()
	if normalized.CreatedAt <= 0 {
		normalized.CreatedAt = now
	}
	normalized.ID = id
	normalized.State = MeetingMinutesPending
	normalized.ResolvedAt = 0
	data.Minutes = append(data.Minutes, normalized)
	data.pruneClosedMinutes()
	if err := s.save(data); err != nil {
		return MeetingMinutes{}, err
	}
	return cloneMeetingMinutes(normalized), nil
}

// ReadMeetingMinutes returns a single stored meeting minutes entry by ID.
func (s *Store) ReadMeetingMinutes(id uint64) (MeetingMinutes, bool, error) {
	if id == 0 {
		return MeetingMinutes{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return MeetingMinutes{}, false, err
	}
	idx := slices.IndexFunc(data.Minutes, func(m MeetingMinutes) bool { return m.ID == id })
	if idx < 0 {
		return MeetingMinutes{}, false, nil
	}
	return cloneMeetingMinutes(data.Minutes[idx]), true, nil
}

// ListMeetingMinutes returns meeting minutes filtered by optional session and
// closed state, pending newest-first.
func (s *Store) ListMeetingMinutes(session protocol.SessionID, includeClosed bool) ([]MeetingMinutes, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var out []MeetingMinutes
	for _, m := range data.Minutes {
		if session != (protocol.SessionID{}) && m.Session != session {
			continue
		}
		if !includeClosed && m.State != MeetingMinutesPending {
			continue
		}
		out = append(out, cloneMeetingMinutes(m))
	}
	sortMeetingMinutes(out)
	return out, nil
}

// ConfirmMeetingMinutes atomically creates board Todo cards for the explicitly
// selected proposed todo IDs and marks the minutes entry Confirmed.
func (s *Store) ConfirmMeetingMinutes(id uint64, node protocol.NodeID, todoIDs []uint64, defaultProject protocol.ProjectID, createdBy string) (MeetingMinutes, []Item, error) {
	if id == 0 {
		return MeetingMinutes{}, nil, errors.New("meeting minutes ID is required")
	}
	createdBy = strings.TrimSpace(createdBy)
	if !validPrincipalToken(createdBy) {
		return MeetingMinutes{}, nil, errors.New("invalid creator identifier")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return MeetingMinutes{}, nil, err
	}
	idx := slices.IndexFunc(data.Minutes, func(m MeetingMinutes) bool { return m.ID == id })
	if idx < 0 {
		return MeetingMinutes{}, nil, ErrMeetingMinutesNotFound
	}
	entry := &data.Minutes[idx]
	if entry.State != MeetingMinutesPending {
		return MeetingMinutes{}, nil, fmt.Errorf("%w: meeting minutes already %s", ErrRevisionConflict, entry.State)
	}

	selected := make(map[uint64]bool, len(todoIDs))
	for _, tid := range todoIDs {
		if tid == 0 {
			return MeetingMinutes{}, nil, errors.New("invalid proposed todo ID")
		}
		if !slices.ContainsFunc(entry.Todos, func(td ProposedTodo) bool { return td.ID == tid }) {
			return MeetingMinutes{}, nil, fmt.Errorf("proposed todo %d not found in minutes %d", tid, id)
		}
		selected[tid] = true
	}

	now := time.Now().UnixMilli()
	var created []Item
	for i := range entry.Todos {
		td := &entry.Todos[i]
		if !selected[td.ID] {
			continue
		}
		project := td.Project
		if project == (protocol.ProjectID{}) {
			project = defaultProject
		}
		item := Item{
			ID:                 uint64(len(data.Items)) + 1,
			Revision:           1,
			Title:              td.Title,
			Status:             Todo,
			Node:               node,
			Project:            project,
			Session:            entry.Session,
			Description:        td.Description,
			AcceptanceCriteria: td.AcceptanceCriteria,
			Owner:              td.Owner,
			CreatedBy:          createdBy,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		data.Items = append(data.Items, item)
		data.appendRecord(item, TaskRecord{
			Kind:    RecordCreated,
			Owner:   item.Owner,
			Session: item.Session,
			Status:  Todo,
			At:      now,
		})
		td.Project = project
		td.CreatedItemID = item.ID
		created = append(created, item)
	}

	entry.State = MeetingMinutesConfirmed
	entry.ResolvedAt = max(entry.CreatedAt, now)
	confirmed := cloneMeetingMinutes(*entry)
	data.pruneClosedMinutes()
	if err := s.save(data); err != nil {
		return MeetingMinutes{}, nil, err
	}
	return confirmed, created, nil
}

// DismissMeetingMinutes marks a pending meeting minutes proposal Dismissed
// without creating any board work items.
func (s *Store) DismissMeetingMinutes(id uint64) (MeetingMinutes, error) {
	if id == 0 {
		return MeetingMinutes{}, errors.New("meeting minutes ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return MeetingMinutes{}, err
	}
	idx := slices.IndexFunc(data.Minutes, func(m MeetingMinutes) bool { return m.ID == id })
	if idx < 0 {
		return MeetingMinutes{}, ErrMeetingMinutesNotFound
	}
	entry := &data.Minutes[idx]
	if entry.State == MeetingMinutesDismissed {
		return cloneMeetingMinutes(*entry), nil
	}
	if entry.State != MeetingMinutesPending {
		return MeetingMinutes{}, fmt.Errorf("%w: meeting minutes already %s", ErrRevisionConflict, entry.State)
	}
	now := time.Now().UnixMilli()
	entry.State = MeetingMinutesDismissed
	entry.ResolvedAt = max(entry.CreatedAt, now)
	dismissed := cloneMeetingMinutes(*entry)
	data.pruneClosedMinutes()
	if err := s.save(data); err != nil {
		return MeetingMinutes{}, err
	}
	return dismissed, nil
}
