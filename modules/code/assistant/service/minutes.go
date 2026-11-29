package assistant

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	MeetingMinutesPending   = "pending"
	MeetingMinutesConfirmed = "confirmed"
	MeetingMinutesDismissed = "dismissed"

	maxMeetingTitleBytes        = 200
	maxMeetingSummaryBytes      = 4096
	maxMeetingDecisions         = 20
	maxMeetingDecisionBytes     = 512
	maxMeetingProposedTodos     = 20
	maxMeetingTodoTitleBytes    = 200
	maxMeetingTodoDescBytes     = 2048
	maxMeetingTodoCriteriaBytes = 1024
)

var errHistoricalMinutes = errors.New("historical group minutes are read-only")

// ProposedTodo preserves an action item and its original board card, if one
// was created before Work group chats became read-only.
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

// SaveMeetingMinutes rejects new entries in the historical Work minutes.
func (*Store) SaveMeetingMinutes(MeetingMinutes) (MeetingMinutes, error) {
	return MeetingMinutes{}, errHistoricalMinutes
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

// ConfirmMeetingMinutes preserves historical proposals and their board links.
func (*Store) ConfirmMeetingMinutes(uint64, protocol.NodeID, []uint64, protocol.ProjectID, string) (MeetingMinutes, []Item, error) {
	return MeetingMinutes{}, nil, errHistoricalMinutes
}

// DismissMeetingMinutes preserves the recorded state of a historical meeting.
func (*Store) DismissMeetingMinutes(uint64) (MeetingMinutes, error) {
	return MeetingMinutes{}, errHistoricalMinutes
}
