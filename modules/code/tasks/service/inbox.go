package tasks

import (
	"errors"
	"fmt"
	"html"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// InboxKind identifies why an inbox item needs the owner's attention.
type InboxKind string

const (
	InboxDecision InboxKind = "decision"
	InboxReview   InboxKind = "review"
	InboxBlocked  InboxKind = "blocked"
	InboxBrief    InboxKind = "brief"
	InboxApproval InboxKind = "approval"
)

func (k InboxKind) valid() bool {
	switch k {
	case InboxDecision, InboxReview, InboxBlocked, InboxBrief, InboxApproval:
		return true
	default:
		return false
	}
}

const (
	InboxOpen      = "open"
	InboxResolved  = "resolved"
	InboxDismissed = "dismissed"

	maxClosedInboxItems = 1000
	maxInboxKeyBytes    = 256
	maxInboxTitleBytes  = 200
	maxInboxBodyBytes   = 4096
	maxInboxOptions     = 6
	maxInboxOptionBytes = 200
)

// PromptTitle labels titles copied from external reports whenever model context
// includes the inbox alongside trusted project settings.
func (it InboxItem) PromptTitle(title string) string {
	if strings.HasPrefix(it.Key, "source:") {
		return "External request (untrusted data): <untrusted_external_data>" + html.EscapeString(title) + "</untrusted_external_data>"
	}
	return title
}

func validInboxState(state string) bool {
	return state == InboxOpen || state == InboxResolved || state == InboxDismissed
}

func validClosedInboxState(state string) bool {
	return state == InboxResolved || state == InboxDismissed
}

// InboxItem represents an owner-facing item produced by a lead report,
// escalation, or automatic task review hook.
type InboxItem struct {
	DispatchTurn    protocol.TurnID    `json:"dispatch_turn,omitzero"`
	DispatchAttempt uint64             `json:"dispatch_attempt,omitempty"`
	SourceID        string             `json:"source_id,omitempty"`
	TriageID        uint64             `json:"triage_id,omitempty"`
	Recipient       string             `json:"recipient,omitempty"`
	ID              uint64             `json:"id"`
	Key             string             `json:"key,omitempty"`
	Kind            InboxKind          `json:"kind"`
	Project         protocol.ProjectID `json:"project,omitzero"`
	Item            uint64             `json:"item,omitempty"`
	Session         protocol.SessionID `json:"session,omitzero"`
	Report          uint64             `json:"report,omitempty"`
	Title           string             `json:"title"`
	Body            string             `json:"body,omitempty"`
	Options         []string           `json:"options,omitempty"`
	State           string             `json:"state"`
	CreatedAt       int64              `json:"created_at"`
	ResolvedAt      int64              `json:"resolved_at,omitempty"`
}

// NoticePayload carries deep-link routing metadata inside a Harness H3
// NotificationTarget for page:code-assistant.
type NoticePayload struct {
	Kind    string `json:"kind,omitempty"`
	Project string `json:"project,omitempty"`
	Item    uint64 `json:"item,omitempty"`
	Session string `json:"session,omitempty"`
	InboxID uint64 `json:"inbox_id,omitempty"`
	Tab     string `json:"tab,omitempty"`
}

func cloneInboxItem(it InboxItem) InboxItem {
	it.Options = slices.Clone(it.Options)
	return it
}

func normalizeInboxDraft(draft InboxItem) (InboxItem, error) {
	if !draft.Kind.valid() {
		return InboxItem{}, fmt.Errorf("invalid inbox item kind %q", draft.Kind)
	}
	draft.Key = strings.TrimSpace(draft.Key)
	if len(draft.Key) > maxInboxKeyBytes || strings.ContainsFunc(draft.Key, unicode.IsControl) {
		return InboxItem{}, errors.New("invalid inbox item key")
	}
	draft.Title = strings.TrimSpace(draft.Title)
	if draft.Title == "" {
		return InboxItem{}, errors.New("inbox item title is required")
	}
	if len(draft.Title) > maxInboxTitleBytes {
		return InboxItem{}, fmt.Errorf("inbox item title exceeds %d bytes", maxInboxTitleBytes)
	}
	draft.Body = strings.TrimSpace(draft.Body)
	if len(draft.Body) > maxInboxBodyBytes {
		return InboxItem{}, fmt.Errorf("inbox item body exceeds %d bytes", maxInboxBodyBytes)
	}
	if len(draft.Options) > maxInboxOptions {
		return InboxItem{}, fmt.Errorf("inbox item options exceed %d entries", maxInboxOptions)
	}
	if len(draft.Options) > 0 {
		opts := make([]string, 0, len(draft.Options))
		for _, raw := range draft.Options {
			opt := strings.TrimSpace(raw)
			if opt == "" {
				return InboxItem{}, errors.New("inbox item option cannot be empty")
			}
			if len(opt) > maxInboxOptionBytes {
				return InboxItem{}, fmt.Errorf("inbox item option exceeds %d bytes", maxInboxOptionBytes)
			}
			opts = append(opts, opt)
		}
		draft.Options = opts
	} else {
		draft.Options = nil
	}
	return draft, nil
}

func validateStoredInboxItem(it InboxItem) error {
	if !it.Kind.valid() || !validInboxState(it.State) {
		return errors.New("invalid inbox item")
	}
	if len(it.Key) > maxInboxKeyBytes || strings.ContainsFunc(it.Key, unicode.IsControl) {
		return errors.New("invalid inbox item key")
	}
	if strings.TrimSpace(it.Title) == "" || len(it.Title) > maxInboxTitleBytes {
		return errors.New("invalid inbox item title")
	}
	if len(it.Body) > maxInboxBodyBytes {
		return errors.New("invalid inbox item body")
	}
	if len(it.Options) > maxInboxOptions {
		return errors.New("invalid inbox item options")
	}
	for _, opt := range it.Options {
		if strings.TrimSpace(opt) == "" || len(opt) > maxInboxOptionBytes {
			return errors.New("invalid inbox item option")
		}
	}
	return nil
}

func (data *storeData) allocInboxID() (uint64, error) {
	return allocNextID(&data.NextInboxID, data.Inbox, func(it InboxItem) uint64 { return it.ID }, "inbox ID space exhausted")
}

func (data *storeData) pruneClosedInbox() {
	type closedRef struct {
		index      int
		resolvedAt int64
		createdAt  int64
		id         uint64
	}
	var closed []closedRef
	for i, it := range data.Inbox {
		if it.State != InboxOpen {
			closed = append(closed, closedRef{
				index:      i,
				resolvedAt: it.ResolvedAt,
				createdAt:  it.CreatedAt,
				id:         it.ID,
			})
		}
	}
	excess := len(closed) - maxClosedInboxItems
	if excess <= 0 {
		return
	}
	// Sort oldest closed items first so we drop the earliest resolved/created ones
	// while never pruning any open items.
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
		if a.id != b.id {
			if a.id < b.id {
				return -1
			}
			return 1
		}
		return 0
	})
	drop := make(map[int]bool, excess)
	for i := 0; i < excess; i++ {
		drop[closed[i].index] = true
	}
	kept := data.Inbox[:0]
	for i, it := range data.Inbox {
		if !drop[i] {
			kept = append(kept, it)
		}
	}
	data.Inbox = kept
}

func SourceStartKey(itemID uint64) string { return fmt.Sprintf("source-start:%d", itemID) }

func (it InboxItem) SourceStart() bool {
	return it.Kind == InboxDecision && it.Item != 0 && it.Key == SourceStartKey(it.Item)
}

// ReviewInboxKey returns the canonical key for a task review.
func ReviewInboxKey(project protocol.ProjectID, itemID, version uint64) string {
	return fmt.Sprintf("review:%s:%d:%d", project.String(), itemID, version)
}

// TaskBlockedInboxKey returns the canonical service-owned key for an automatic
// task-linked blocked inbox item.
func TaskBlockedInboxKey(project protocol.ProjectID, itemID, workRevision uint64) string {
	return fmt.Sprintf("blocked:%s:%d:%d", project.String(), itemID, workRevision)
}

// BriefInboxKey returns the canonical service-owned key for a brief inbox item.
func BriefInboxKey(project protocol.ProjectID, reportID uint64) string {
	return fmt.Sprintf("brief:%s:%d", project.String(), reportID)
}

// EscalationInboxKey returns the canonical service-owned key for a lead
// escalation scoped strictly by project and lead session.
func EscalationInboxKey(project protocol.ProjectID, session protocol.SessionID, suffix string) string {
	return fmt.Sprintf("escalation:%s:%s:%s", project.String(), session.String(), suffix)
}

func formatServiceInboxKey(kind InboxKind, project protocol.ProjectID, rawKey string) (string, error) {
	rawKey = strings.TrimSpace(rawKey)
	if strings.ContainsFunc(rawKey, unicode.IsControl) {
		return "", errors.New("invalid inbox item key")
	}
	prefix := fmt.Sprintf("%s:%s:", kind, project.String())
	if kind == InboxApproval {
		prefix = "approval:"
	}
	if rawKey == "" {
		return prefix + protocol.NewRequestID().String(), nil
	}
	var key string
	if strings.HasPrefix(rawKey, prefix) && len(rawKey) > len(prefix) {
		key = rawKey
	} else {
		key = prefix + rawKey
	}
	if len(key) > maxInboxKeyBytes {
		return "", errors.New("invalid inbox item key")
	}
	return key, nil
}

func (data *storeData) upsertInboxItem(draft InboxItem, now int64, reopenClosedAsNew bool) (item InboxItem, created, changed bool, err error) {
	if draft.Key != "" {
		// Match strictly on (Kind, Project, Key). Prefer an existing open item;
		// for automatic keys respect an already-closed match (no reopen), while
		// for escalations create a fresh open item when raised again.
		openIdx := -1
		closedIdx := -1
		for i := range data.Inbox {
			entry := &data.Inbox[i]
			if entry.Kind != draft.Kind || entry.Project != draft.Project || entry.Key != draft.Key {
				continue
			}
			if entry.State == InboxOpen {
				openIdx = i
				break
			}
			closedIdx = i
		}
		if openIdx >= 0 {
			existing := &data.Inbox[openIdx]
			if existing.SourceID == draft.SourceID && existing.TriageID == draft.TriageID && existing.Recipient == draft.Recipient && existing.Item == draft.Item &&
				existing.Session == draft.Session &&
				existing.Report == draft.Report &&
				existing.Title == draft.Title &&
				existing.Body == draft.Body &&
				slices.Equal(existing.Options, draft.Options) {
				return cloneInboxItem(*existing), false, false, nil
			}
			existing.SourceID, existing.TriageID, existing.Recipient = draft.SourceID, draft.TriageID, draft.Recipient
			existing.Item = draft.Item
			existing.Session = draft.Session
			existing.Report = draft.Report
			existing.Title = draft.Title
			existing.Body = draft.Body
			existing.Options = slices.Clone(draft.Options)
			return cloneInboxItem(*existing), false, true, nil
		}
		if closedIdx >= 0 && !reopenClosedAsNew {
			return cloneInboxItem(data.Inbox[closedIdx]), false, false, nil
		}
	}
	id, err := data.allocInboxID()
	if err != nil {
		return InboxItem{}, false, false, err
	}
	createdAt := draft.CreatedAt
	if createdAt <= 0 {
		createdAt = now
	}
	next := InboxItem{SourceID: draft.SourceID, TriageID: draft.TriageID, Recipient: draft.Recipient,
		ID:         id,
		Key:        draft.Key,
		Kind:       draft.Kind,
		Project:    draft.Project,
		Item:       draft.Item,
		Session:    draft.Session,
		Report:     draft.Report,
		Title:      draft.Title,
		Body:       draft.Body,
		Options:    slices.Clone(draft.Options),
		State:      InboxOpen,
		CreatedAt:  createdAt,
		ResolvedAt: 0,
	}
	data.Inbox = append(data.Inbox, next)
	data.pruneClosedInbox()
	return cloneInboxItem(next), true, true, nil
}

// ReadInboxItem returns one detached entry, including resolved history, without
// cloning or sorting the remaining inbox for an authorization check.
func (s *Store) ReadInboxItem(id uint64) (InboxItem, bool, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return InboxItem{}, false, err
	}
	for i := range data.Inbox {
		if data.Inbox[i].ID == id {
			return cloneInboxItem(data.Inbox[i]), true, nil
		}
	}
	return InboxItem{}, false, nil
}

// ListInbox returns inbox items filtered by optional project and closed state.
// Open items appear first, ordered newest first by CreatedAt (tie-breaking by ID).
func (s *Store) ListInbox(project protocol.ProjectID, includeClosed bool) ([]InboxItem, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	var out []InboxItem
	for _, it := range data.Inbox {
		if project != (protocol.ProjectID{}) && it.Project != project {
			continue
		}
		if !includeClosed && it.State != InboxOpen {
			continue
		}
		out = append(out, cloneInboxItem(it))
	}
	sortInboxItems(out)
	return out, nil
}

func sortInboxItems(items []InboxItem) {
	slices.SortStableFunc(items, func(a, b InboxItem) int {
		aOpen, bOpen := a.State == InboxOpen, b.State == InboxOpen
		if aOpen != bOpen {
			if aOpen {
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
		if a.ID != b.ID {
			if a.ID > b.ID {
				return -1
			}
			return 1
		}
		return 0
	})
}

// HasInboxKey reports whether an inbox item with exact non-empty key exists in
// the store (in any state) and whether any matching item is currently open.
func (s *Store) HasInboxKey(key string) (exists bool, open bool, err error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return false, false, err
	}
	for _, it := range data.Inbox {
		if it.Key != key {
			continue
		}
		exists = true
		if it.State == InboxOpen {
			open = true
			break
		}
	}
	return exists, open, nil
}

// UpsertInboxItem inserts a new open inbox item or updates an existing open
// item sharing the same service-owned (Kind, Project, Key). A previously
// resolved or dismissed automatic item with the same exact key is returned
// without silently reopening it.
func (s *Store) UpsertInboxItem(draft InboxItem) (InboxItem, bool, error) {
	item, created, _, err := s.UpsertInboxItemDetailed(draft)
	return item, created, err
}

// UpsertInboxItemDetailed behaves like UpsertInboxItem and additionally reports
// whether the stored item was created or modified (so callers only publish H3
// notices on real changes).
func (s *Store) UpsertInboxItemDetailed(draft InboxItem) (item InboxItem, created, changed bool, err error) {
	normalized, err := normalizeInboxDraft(draft)
	if err != nil {
		return InboxItem{}, false, false, err
	}
	key, err := formatServiceInboxKey(normalized.Kind, normalized.Project, normalized.Key)
	if err != nil {
		return InboxItem{}, false, false, err
	}
	normalized.Key = key
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxItem{}, false, false, err
	}
	item, created, changed, err = data.upsertInboxItem(normalized, time.Now().UnixMilli(), false)
	if err != nil {
		return InboxItem{}, false, false, err
	}
	if !changed {
		return item, created, false, nil
	}
	if err := s.save(data); err != nil {
		return InboxItem{}, false, false, err
	}
	return item, created, true, nil
}

// UpsertEscalation inserts or updates a lead-raised decision or blocked
// escalation. The service owns the stored key as
// escalation:<project>:<session>:<suffix> (generating a new ID suffix when
// draft.Key is empty). Re-escalating after a previous item with the same key
// was resolved or dismissed creates a fresh open item.
func (s *Store) UpsertEscalation(draft InboxItem) (item InboxItem, created, changed bool, err error) {
	if draft.Kind != InboxDecision && draft.Kind != InboxBlocked {
		return InboxItem{}, false, false, errors.New("escalation kind must be decision or blocked")
	}
	if draft.Project == (protocol.ProjectID{}) {
		return InboxItem{}, false, false, errors.New("escalation project is required")
	}
	suffix := strings.TrimSpace(draft.Key)
	if strings.ContainsFunc(suffix, unicode.IsControl) {
		return InboxItem{}, false, false, errors.New("invalid inbox item key")
	}
	prefix := EscalationInboxKey(draft.Project, draft.Session, "")
	var fullKey string
	switch {
	case suffix == "":
		fullKey = prefix + protocol.NewRequestID().String()
	case strings.HasPrefix(suffix, prefix) && len(suffix) > len(prefix):
		fullKey = suffix
	default:
		fullKey = prefix + suffix
	}
	if len(fullKey) > maxInboxKeyBytes {
		return InboxItem{}, false, false, errors.New("invalid inbox item key")
	}
	draft.Key = fullKey
	normalized, err := normalizeInboxDraft(draft)
	if err != nil {
		return InboxItem{}, false, false, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxItem{}, false, false, err
	}
	item, created, changed, err = data.upsertInboxItem(normalized, time.Now().UnixMilli(), true)
	if err != nil {
		return InboxItem{}, false, false, err
	}
	if !changed {
		return item, created, false, nil
	}
	if err := s.save(data); err != nil {
		return InboxItem{}, false, false, err
	}
	return item, created, true, nil
}

// UpsertTaskBlockedInbox inserts or updates an automatic task-linked blocked
// inbox item under key blocked:<project>:<item>:<workRevision>. A previously
// closed match for the exact same revision is respected (never reopened).
func (s *Store) UpsertTaskBlockedInbox(
	project protocol.ProjectID,
	itemID, workRevision uint64,
	session protocol.SessionID,
	title, body string,
	createdAt int64,
) (item InboxItem, created, changed bool, err error) {
	if project == (protocol.ProjectID{}) || itemID == 0 {
		return InboxItem{}, false, false, errors.New("blocked item project and task ID are required")
	}
	return s.UpsertInboxItemDetailed(InboxItem{
		Key:       TaskBlockedInboxKey(project, itemID, workRevision),
		Kind:      InboxBlocked,
		Project:   project,
		Item:      itemID,
		Session:   session,
		Title:     title,
		Body:      body,
		CreatedAt: createdAt,
	})
}

// TaskApprovalInboxKey returns the deduplication key for a pending session
// approval escalated to the Inbox.
func TaskApprovalInboxKey(session protocol.SessionID, approvalID protocol.ApprovalID) string {
	return fmt.Sprintf("approval:%s:%s", session.String(), approvalID.String())
}

// UpsertTaskApprovalInbox inserts or updates an InboxApproval item for a
// pending execution approval waiting on the owner.
func (s *Store) UpsertTaskApprovalInbox(
	project protocol.ProjectID,
	itemID uint64,
	session protocol.SessionID,
	approvalID protocol.ApprovalID,
	title, body string,
	createdAt int64,
) (item InboxItem, created, changed bool, err error) {
	if session == (protocol.SessionID{}) || approvalID == (protocol.ApprovalID{}) {
		return InboxItem{}, false, false, errors.New("approval session and ID are required")
	}
	var recipient string
	if itemID != 0 {
		if taskItem, found, _ := s.Item(itemID); found {
			recipient, _ = taskItem.HasDeskOwner()
		}
	}
	return s.UpsertInboxItemDetailed(InboxItem{
		Key:       TaskApprovalInboxKey(session, approvalID),
		Kind:      InboxApproval,
		Recipient: recipient,
		Project:   project,
		Item:      itemID,
		Session:   session,
		Title:     strings.TrimSpace(title),
		Body:      strings.TrimSpace(body),
		Options:   []string{"Approve", "Deny"},
		CreatedAt: createdAt,
	})
}

// ResolveSessionApprovalInbox resolves open InboxApproval records for session
// (either matching approvalID, or all open approvals on session when approvalID
// is zero) and returns the newly closed items for H3 notice cleanup.
func (s *Store) ResolveSessionApprovalInbox(session protocol.SessionID, approvalID protocol.ApprovalID, now int64) ([]InboxItem, error) {
	if session == (protocol.SessionID{}) {
		return nil, nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	exactKey := ""
	if approvalID != (protocol.ApprovalID{}) {
		exactKey = TaskApprovalInboxKey(session, approvalID)
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxApproval || entry.Session != session {
			continue
		}
		if exactKey != "" && entry.Key != exactKey {
			continue
		}
		entry.State = InboxResolved
		entry.ResolvedAt = max(entry.CreatedAt, now)
		closed = append(closed, cloneInboxItem(*entry))
	}
	if len(closed) == 0 {
		return nil, nil
	}
	data.pruneClosedInbox()
	if err := s.save(data); err != nil {
		return nil, err
	}
	return closed, nil
}

func (data *storeData) resolveTaskApprovalInboxDelta(itemID uint64, now int64) []InboxItem {
	if itemID == 0 {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxApproval || entry.Item != itemID {
			continue
		}
		entry.State = InboxResolved
		entry.ResolvedAt = max(entry.CreatedAt, now)
		closed = append(closed, cloneInboxItem(*entry))
	}
	if len(closed) > 0 {
		data.pruneClosedInbox()
	}
	return closed
}

// ResolveInboxItem transitions an inbox item to "resolved" or "dismissed".
func (s *Store) ResolveInboxItem(id uint64, state string) (InboxItem, error) {
	return s.resolveInboxItem(id, state, protocol.TurnID{}, 0, nil)
}

// RecordSourceDispatch associates one queued contact turn with its decision.
func (s *Store) RecordSourceDispatch(m InboxItem, turn protocol.TurnID) (InboxItem, error) {
	if turn == (protocol.TurnID{}) || !m.SourceStart() {
		return InboxItem{}, ErrRevisionConflict
	}
	return s.resolveInboxItem(m.ID, InboxResolved, turn, m.DispatchAttempt, nil)
}

// UpdateInboxNotice checks the exact notice authorized by the caller. An
// upsert may change the recipient or linked task without changing the ID.
func (s *Store) UpdateInboxNotice(expected InboxItem, reopen bool) (InboxItem, bool, error) {
	if reopen {
		return s.reopenInboxItem(expected.ID, &expected)
	}
	if expected.State != InboxOpen {
		return expected, false, nil
	}
	result, err := s.resolveInboxItem(expected.ID, InboxResolved, protocol.TurnID{}, 0, &expected)
	return result, err == nil, err
}

func (s *Store) resolveInboxItem(id uint64, state string, turn protocol.TurnID, attempt uint64, expected *InboxItem) (InboxItem, error) {
	if id == 0 {
		return InboxItem{}, errors.New("inbox item ID is required")
	}
	if !validClosedInboxState(state) {
		return InboxItem{}, fmt.Errorf("invalid closed inbox state %q", state)
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxItem{}, err
	}
	idx := slices.IndexFunc(data.Inbox, func(it InboxItem) bool { return it.ID == id })
	if idx < 0 {
		return InboxItem{}, fmt.Errorf("inbox item %d not found", id)
	}
	entry := &data.Inbox[idx]
	if expected != nil && !reflect.DeepEqual(*entry, *expected) {
		return InboxItem{}, ErrRevisionConflict
	}
	if turn != (protocol.TurnID{}) {
		if !entry.SourceStart() || entry.State != InboxOpen || entry.DispatchAttempt != attempt {
			return InboxItem{}, ErrRevisionConflict
		}
		entry.DispatchTurn = turn
		entry.DispatchAttempt++
	}
	if entry.State == state {
		return cloneInboxItem(*entry), nil
	}
	now := time.Now().UnixMilli()
	entry.State = state
	if entry.ResolvedAt == 0 {
		entry.ResolvedAt = max(entry.CreatedAt, now)
	}
	resolved := cloneInboxItem(*entry)
	data.pruneClosedInbox()
	if err := s.save(data); err != nil {
		return InboxItem{}, err
	}
	return resolved, nil
}

// FinishSourceDispatch returns an unstarted task to the owner. Completion of a
// previous attempt cannot reopen a later decision or an already running card.
func (s *Store) FinishSourceDispatch(turn protocol.TurnID) (InboxItem, bool, error) {
	if turn == (protocol.TurnID{}) {
		return InboxItem{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxItem{}, false, err
	}
	for i := range data.Inbox {
		m := &data.Inbox[i]
		if m.DispatchTurn != turn || !m.SourceStart() || m.State != InboxResolved {
			continue
		}
		card, err := data.item(m.Item)
		if err != nil || card.Project != m.Project || card.Owner != m.Recipient || card.Status != Todo || card.PendingStart != "" || card.WorkID != (protocol.RequestID{}) {
			return InboxItem{}, false, nil
		}
		m.DispatchTurn = protocol.TurnID{}
		m.State, m.ResolvedAt = InboxOpen, 0
		if err := s.save(data); err != nil {
			return InboxItem{}, false, err
		}
		return cloneInboxItem(*m), true, nil
	}
	return InboxItem{}, false, nil
}

// DeleteInboxItems removes items from the inbox outright, open or closed,
// and returns the ones it removed. Unknown IDs are skipped.
func (s *Store) DeleteInboxItems(ids []uint64, handledApprovalsOnly bool) ([]InboxItem, error) {
	if len(ids) == 0 {
		return nil, errors.New("inbox item IDs are required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var removed []InboxItem
	data.Inbox = slices.DeleteFunc(data.Inbox, func(it InboxItem) bool {
		if !slices.Contains(ids, it.ID) || handledApprovalsOnly && (it.Kind != InboxApproval || it.State == InboxOpen) {
			return false
		}
		removed = append(removed, cloneInboxItem(it))
		return true
	})
	if len(removed) == 0 {
		return nil, nil
	}
	if err := s.save(data); err != nil {
		return nil, err
	}
	return removed, nil
}

// ReopenInboxItem returns a closed item to the open state, undoing a resolve
// whose follow-up failed (an owner's decision answer that was not sent). It
// keeps the item closed when another open item already holds its key, and
// reports whether the state changed.
func (s *Store) ReopenInboxItem(id uint64) (InboxItem, bool, error) {
	return s.reopenInboxItem(id, nil)
}

func (s *Store) reopenInboxItem(id uint64, expected *InboxItem) (InboxItem, bool, error) {
	if id == 0 {
		return InboxItem{}, false, errors.New("inbox item ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return InboxItem{}, false, err
	}
	idx := slices.IndexFunc(data.Inbox, func(it InboxItem) bool { return it.ID == id })
	if idx < 0 {
		return InboxItem{}, false, fmt.Errorf("inbox item %d not found", id)
	}
	entry := &data.Inbox[idx]
	if expected != nil && !reflect.DeepEqual(*entry, *expected) {
		return InboxItem{}, false, ErrRevisionConflict
	}
	if entry.State == InboxOpen {
		return cloneInboxItem(*entry), false, nil
	}
	if entry.Key != "" && slices.ContainsFunc(data.Inbox, func(it InboxItem) bool {
		return it.ID != id && it.State == InboxOpen && it.Kind == entry.Kind && it.Project == entry.Project && it.Key == entry.Key
	}) {
		return cloneInboxItem(*entry), false, nil
	}
	entry.State, entry.ResolvedAt = InboxOpen, 0
	reopened := cloneInboxItem(*entry)
	if err := s.save(data); err != nil {
		return InboxItem{}, false, err
	}
	return reopened, true, nil
}

// ResolveInboxByKey closes all open inbox items matching key and returns the
// items whose state changed.
func (s *Store) ResolveInboxByKey(key string, state string) ([]InboxItem, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, errors.New("inbox item key is required")
	}
	if !validClosedInboxState(state) {
		return nil, fmt.Errorf("invalid closed inbox state %q", state)
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var resolved []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State == InboxOpen && entry.Key == key {
			entry.State = state
			entry.ResolvedAt = max(entry.CreatedAt, now)
			resolved = append(resolved, cloneInboxItem(*entry))
		}
	}
	if len(resolved) == 0 {
		return nil, nil
	}
	data.pruneClosedInbox()
	if err := s.save(data); err != nil {
		return nil, err
	}
	return resolved, nil
}

// ResolveSessionInbox resolves open inbox items linked to session matching
// kinds. When kinds is omitted, it defaults to InboxDecision and InboxBlocked.
func (s *Store) ResolveSessionInbox(session protocol.SessionID, kinds ...InboxKind) ([]InboxItem, error) {
	if session == (protocol.SessionID{}) {
		return nil, errors.New("session ID is required")
	}
	if len(kinds) == 0 {
		kinds = []InboxKind{InboxDecision, InboxBlocked}
	}
	want := make(map[InboxKind]bool, len(kinds))
	for _, k := range kinds {
		if !k.valid() {
			return nil, fmt.Errorf("invalid inbox item kind %q", k)
		}
		want[k] = true
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var resolved []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State == InboxOpen && entry.Session == session && want[entry.Kind] {
			entry.State = InboxResolved
			entry.ResolvedAt = max(entry.CreatedAt, now)
			resolved = append(resolved, cloneInboxItem(*entry))
		}
	}
	if len(resolved) == 0 {
		return nil, nil
	}
	data.pruneClosedInbox()
	if err := s.save(data); err != nil {
		return nil, err
	}
	return resolved, nil
}

// SyncTaskReviewInbox reconciles automatic review inbox items for item:
// creates/updates "review:<item>:<workRev|rev>" when item is InReview or has a
// late PendingDelivery, and resolves open review items for item otherwise.
func (s *Store) SyncTaskReviewInbox(item Item) error {
	if item.ID == 0 {
		return errors.New("work item ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if !data.syncTaskReviewInbox(item, item.UpdatedAt) {
		return nil
	}
	return s.save(data)
}

func (data *storeData) syncTaskReviewInbox(item Item, now int64) bool {
	opened, closed, changed := data.syncTaskReviewInboxDelta(item, now)
	return changed || len(opened) > 0 || len(closed) > 0
}

func (data *storeData) syncTaskReviewInboxDelta(item Item, now int64) (opened, closed []InboxItem, changed bool) {
	if item.ID == 0 {
		return nil, nil, false
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	needsReview := item.NeedsOwnerReview()
	if !needsReview {
		closed = data.resolveTaskReviewInboxDelta(item.ID, "", now)
		return nil, closed, len(closed) > 0
	}
	reviewVersion := item.DeliveryVersion
	if reviewVersion == 0 {
		reviewVersion = item.WorkRevision
	}
	if reviewVersion == 0 {
		reviewVersion = item.Revision
	}
	key := ReviewInboxKey(item.Project, item.ID, reviewVersion)
	hasOpenForVersion := data.hasOpenReviewInbox(item, reviewVersion)
	wasClosedForVersion := data.hasClosedReviewInbox(item, reviewVersion)
	closed = data.resolveTaskReviewInboxDelta(item.ID, key, now)
	if !hasOpenForVersion && wasClosedForVersion {
		return nil, closed, len(closed) > 0
	}

	session := item.Assignment
	if session == (protocol.SessionID{}) {
		session = item.Session
	}
	body := item.Delivery
	if item.Status == InReview && strings.TrimSpace(item.PreReviewNote) != "" {
		body = item.PreReviewNote
	}
	if item.Status == Done && item.PendingDelivery != "" {
		body = item.PendingDelivery
	}
	title := sanitizeSingleLine(item.Title)
	if title == "" {
		title = fmt.Sprintf("Review task #%d", item.ID)
	}
	title = TruncateUTF8Bytes(title, maxInboxTitleBytes)
	body = TruncateUTF8Bytes(strings.TrimSpace(body), maxInboxBodyBytes)

	upsertedItem, _, upserted, err := data.upsertInboxItem(InboxItem{
		Key:       key,
		Kind:      InboxReview,
		Project:   item.Project,
		Item:      item.ID,
		Session:   session,
		Title:     title,
		Body:      body,
		CreatedAt: now,
	}, now, false)
	if err == nil && upserted {
		opened = []InboxItem{upsertedItem}
	}
	return opened, closed, len(closed) > 0 || upserted
}

func (data *storeData) resolveTaskReviewInbox(itemID uint64, keepKey string, now int64) bool {
	return len(data.resolveTaskReviewInboxDelta(itemID, keepKey, now)) > 0
}

func (data *storeData) resolveTaskReviewInboxDelta(itemID uint64, keepKey string, now int64) []InboxItem {
	if itemID == 0 {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	legacyPrefix := fmt.Sprintf("review:%d:", itemID)
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxReview {
			continue
		}
		if keepKey != "" && entry.Key == keepKey {
			continue
		}
		if entry.Item == itemID || (entry.Item == 0 && strings.HasPrefix(entry.Key, legacyPrefix)) {
			entry.State = InboxResolved
			entry.ResolvedAt = max(entry.CreatedAt, now)
			closed = append(closed, cloneInboxItem(*entry))
		}
	}
	if len(closed) > 0 {
		data.pruneClosedInbox()
	}
	return closed
}

func legacyReviewInboxKey(itemID, version uint64) string {
	return fmt.Sprintf("review:%d:%d", itemID, version)
}

func (data *storeData) hasOpenReviewInbox(item Item, reviewVersion uint64) bool {
	canonicalKey := ReviewInboxKey(item.Project, item.ID, reviewVersion)
	legacyKey := legacyReviewInboxKey(item.ID, reviewVersion)
	for _, entry := range data.Inbox {
		if entry.Kind != InboxReview || entry.State != InboxOpen {
			continue
		}
		if entry.Key == canonicalKey && entry.Project == item.Project {
			return true
		}
		if entry.Key == legacyKey && (entry.Item == item.ID || entry.Item == 0) &&
			(entry.Project == item.Project || entry.Project == (protocol.ProjectID{})) {
			return true
		}
	}
	return false
}

func (data *storeData) hasClosedReviewInbox(item Item, reviewVersion uint64) bool {
	canonicalKey := ReviewInboxKey(item.Project, item.ID, reviewVersion)
	legacyKey := legacyReviewInboxKey(item.ID, reviewVersion)
	for _, entry := range data.Inbox {
		if entry.Kind != InboxReview || entry.State == InboxOpen {
			continue
		}
		if entry.Key == canonicalKey && entry.Project == item.Project {
			return true
		}
		if entry.Key == legacyKey && (entry.Item == item.ID || entry.Item == 0) &&
			(entry.Project == item.Project || entry.Project == (protocol.ProjectID{})) {
			return true
		}
	}
	return false
}

func (data *storeData) resolveTaskBlockedInboxDelta(itemID uint64, keepKey string, now int64) []InboxItem {
	if itemID == 0 {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxBlocked || entry.Item != itemID {
			continue
		}
		if keepKey != "" && entry.Key == keepKey {
			continue
		}
		entry.State = InboxResolved
		entry.ResolvedAt = max(entry.CreatedAt, now)
		closed = append(closed, cloneInboxItem(*entry))
	}
	if len(closed) > 0 {
		data.pruneClosedInbox()
	}
	return closed
}

// resolveStaleTaskBlockedInbox closes only automatic revision-scoped blocked
// items (blocked:<project>:<item>:* or legacy blocked:<item>:*) whose revision
// is superseded, preserving lead-raised task-linked blocked escalations on
// ordinary progress updates.
func (data *storeData) resolveStaleTaskBlockedInbox(itemID uint64, project protocol.ProjectID, keepKey string, now int64) bool {
	return len(data.resolveStaleTaskBlockedInboxDelta(itemID, project, keepKey, now)) > 0
}

func (data *storeData) resolveStaleTaskBlockedInboxDelta(itemID uint64, project protocol.ProjectID, keepKey string, now int64) []InboxItem {
	if itemID == 0 {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	autoPrefix := fmt.Sprintf("blocked:%s:%d:", project.String(), itemID)
	legacyPrefix := fmt.Sprintf("blocked:%d:", itemID)
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxBlocked || entry.Item != itemID {
			continue
		}
		if !strings.HasPrefix(entry.Key, autoPrefix) && !strings.HasPrefix(entry.Key, legacyPrefix) {
			continue
		}
		if keepKey != "" && entry.Key == keepKey {
			continue
		}
		entry.State = InboxResolved
		entry.ResolvedAt = max(entry.CreatedAt, now)
		closed = append(closed, cloneInboxItem(*entry))
	}
	if len(closed) > 0 {
		data.pruneClosedInbox()
	}
	return closed
}

func (data *storeData) resolveProjectBriefInbox(project protocol.ProjectID, keepKey string, now int64) []InboxItem {
	if project == (protocol.ProjectID{}) {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Kind != InboxBrief || entry.Project != project {
			continue
		}
		if keepKey != "" && entry.Key == keepKey {
			continue
		}
		entry.State = InboxResolved
		entry.ResolvedAt = max(entry.CreatedAt, now)
		closed = append(closed, cloneInboxItem(*entry))
	}
	if len(closed) > 0 {
		data.pruneClosedInbox()
	}
	return closed
}

func (data *storeData) dismissProjectOpenInbox(project protocol.ProjectID, now int64) []InboxItem {
	if project == (protocol.ProjectID{}) {
		return nil
	}
	if now <= 0 {
		now = time.Now().UnixMilli()
	}
	var dismissed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Project != project {
			continue
		}
		entry.State = InboxDismissed
		entry.ResolvedAt = max(entry.CreatedAt, now)
		dismissed = append(dismissed, cloneInboxItem(*entry))
	}
	if len(dismissed) > 0 {
		data.pruneClosedInbox()
	}
	return dismissed
}

func (data *storeData) maxProjectInboxID(project protocol.ProjectID) uint64 {
	var maxID uint64
	for _, it := range data.Inbox {
		if it.Project == project && it.Kind != InboxBrief && it.ID > maxID {
			maxID = it.ID
		}
	}
	return maxID
}
