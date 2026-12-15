package tasks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	ReportKindBrief      = "brief"
	ReportKindUpdate     = "update"
	NoChangeBriefSummary = "No changes since the last brief."

	maxReportsPerProject  = 200
	maxReportSummaryBytes = 2048
	maxReportListItems    = 20
	maxReportEntryBytes   = 512
	maxPendingBriefWakes  = 256
)

// BriefCursorSnapshot captures the exact board record and non-brief inbox
// cursors observed when a scheduled brief digest was built.
type BriefCursorSnapshot struct {
	RecordCursor uint64
	InboxCursor  uint64
}

// PendingBriefWake durably associates an in-flight scheduled brief wake event
// (and its queued turn ID, once known) with the digest snapshot cursors
// captured when the wake ran.
type PendingBriefWake struct {
	Project      protocol.ProjectID `json:"project,omitzero"`
	EventID      string             `json:"event_id"`
	Turn         protocol.TurnID    `json:"turn,omitzero"`
	RecordCursor uint64             `json:"record_cursor"`
	InboxCursor  uint64             `json:"inbox_cursor"`
	CreatedAt    int64              `json:"created_at"`
}

func validateStoredPendingBriefWake(p PendingBriefWake) error {
	if p.Project == (protocol.ProjectID{}) {
		return errors.New("invalid pending brief wake project")
	}
	if p.EventID == "" || len(p.EventID) > maxWakeEventKeyBytes || strings.TrimSpace(p.EventID) != p.EventID || strings.ContainsFunc(p.EventID, unicode.IsControl) {
		return errors.New("invalid pending brief wake event ID")
	}
	if p.CreatedAt < 0 {
		return errors.New("invalid pending brief wake timestamp")
	}
	return nil
}

func (data *storeData) prunePendingBriefWakes(nowMs int64) {
	if len(data.PendingBriefWakes) == 0 {
		return
	}
	var cutoff int64
	if nowMs > wakeHandledRetain.Milliseconds() {
		cutoff = nowMs - wakeHandledRetain.Milliseconds()
	}
	kept := data.PendingBriefWakes[:0]
	for _, entry := range data.PendingBriefWakes {
		if cutoff > 0 && entry.CreatedAt > 0 && entry.CreatedAt < cutoff {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) > maxPendingBriefWakes {
		kept = append([]PendingBriefWake(nil), kept[len(kept)-maxPendingBriefWakes:]...)
	}
	data.PendingBriefWakes = kept
}

func (data *storeData) deletePendingBriefWake(project protocol.ProjectID, eventID string) bool {
	eventID = strings.TrimSpace(eventID)
	if project == (protocol.ProjectID{}) || eventID == "" || len(data.PendingBriefWakes) == 0 {
		return false
	}
	kept := data.PendingBriefWakes[:0]
	removed := false
	for _, entry := range data.PendingBriefWakes {
		if entry.Project == project && entry.EventID == eventID {
			removed = true
			continue
		}
		kept = append(kept, entry)
	}
	data.PendingBriefWakes = kept
	return removed
}

// SavePendingBriefWake durably records an in-flight brief wake's event ID and
// digest cursor snapshot before queueing the model turn. Repeated calls for the
// same (Project, EventID) preserve the original cursor snapshot.
func (s *Store) SavePendingBriefWake(pending PendingBriefWake) error {
	pending.EventID = strings.TrimSpace(pending.EventID)
	if err := validateStoredPendingBriefWake(pending); err != nil {
		return err
	}
	if pending.CreatedAt <= 0 {
		pending.CreatedAt = time.Now().UnixMilli()
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	for i := range data.PendingBriefWakes {
		entry := &data.PendingBriefWakes[i]
		if entry.Project == pending.Project && entry.EventID == pending.EventID {
			if pending.Turn != (protocol.TurnID{}) && entry.Turn == (protocol.TurnID{}) {
				entry.Turn = pending.Turn
				return s.save(data)
			}
			return nil
		}
	}
	data.PendingBriefWakes = append(data.PendingBriefWakes, pending)
	data.prunePendingBriefWakes(pending.CreatedAt)
	return s.save(data)
}

// BindPendingBriefWakeTurn associates a queued TurnID with an existing pending
// brief wake entry if it has not already been completed.
func (s *Store) BindPendingBriefWakeTurn(project protocol.ProjectID, eventID string, turn protocol.TurnID) error {
	eventID = strings.TrimSpace(eventID)
	if project == (protocol.ProjectID{}) || eventID == "" || turn == (protocol.TurnID{}) {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	for i := range data.PendingBriefWakes {
		entry := &data.PendingBriefWakes[i]
		if entry.Project == project && entry.EventID == eventID {
			if entry.Turn == turn {
				return nil
			}
			entry.Turn = turn
			return s.save(data)
		}
	}
	return nil
}

// DeletePendingBriefWake removes a pending brief wake entry (for example when
// queueing the brief turn fails with a retryable error).
func (s *Store) DeletePendingBriefWake(project protocol.ProjectID, eventID string) error {
	eventID = strings.TrimSpace(eventID)
	if project == (protocol.ProjectID{}) || eventID == "" {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if !data.deletePendingBriefWake(project, eventID) {
		return nil
	}
	return s.save(data)
}

// LookupPendingBriefWake retrieves the persisted digest cursor snapshot and
// wake event ID for an active brief wake turn by exact eventID or turnID.
func (s *Store) LookupPendingBriefWake(project protocol.ProjectID, eventID string, turn protocol.TurnID) (PendingBriefWake, bool, error) {
	eventID = strings.TrimSpace(eventID)
	if project == (protocol.ProjectID{}) || (eventID == "" && turn == (protocol.TurnID{})) {
		return PendingBriefWake{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return PendingBriefWake{}, false, err
	}
	if eventID != "" {
		for _, entry := range data.PendingBriefWakes {
			if entry.Project == project && entry.EventID == eventID {
				return entry, true, nil
			}
		}
	}
	if turn != (protocol.TurnID{}) {
		for _, entry := range data.PendingBriefWakes {
			if entry.Project == project && entry.Turn == turn {
				return entry, true, nil
			}
		}
	}
	return PendingBriefWake{}, false, nil
}

// Report is a structured brief or status update posted by a project lead.
type Report struct {
	ID      uint64             `json:"id"`
	Project protocol.ProjectID `json:"project"`
	Kind    string             `json:"kind"`
	Health  Health             `json:"health,omitempty"`
	Summary string             `json:"summary"`
	Done    []string           `json:"done,omitempty"`
	Doing   []string           `json:"doing,omitempty"`
	Risks   []string           `json:"risks,omitempty"`
	Next    []string           `json:"next,omitempty"`
	Items   []uint64           `json:"items,omitempty"`
	Session protocol.SessionID `json:"session,omitzero"`
	At      int64              `json:"at"`
}

// IsUnchangedBrief recognizes the stored scheduler placeholder, including past
// reports. Never hide structured work or risks just because the summary matches.
func (r Report) IsUnchangedBrief() bool {
	return r.Kind == ReportKindBrief && r.Summary == NoChangeBriefSummary &&
		len(r.Done)+len(r.Doing)+len(r.Risks)+len(r.Next)+len(r.Items) == 0
}

func cloneReport(r Report) Report {
	r.Done = slices.Clone(r.Done)
	r.Doing = slices.Clone(r.Doing)
	r.Risks = slices.Clone(r.Risks)
	r.Next = slices.Clone(r.Next)
	r.Items = slices.Clone(r.Items)
	return r
}

func normalizeReportList(name string, entries []string) ([]string, error) {
	if len(entries) > maxReportListItems {
		return nil, fmt.Errorf("report %s exceeds %d entries", name, maxReportListItems)
	}
	var out []string
	for _, raw := range entries {
		entry := strings.TrimSpace(raw)
		if entry == "" {
			continue
		}
		if len(entry) > maxReportEntryBytes {
			return nil, fmt.Errorf("report %s entry exceeds %d bytes", name, maxReportEntryBytes)
		}
		out = append(out, entry)
	}
	return out, nil
}

func validateStoredReportList(entries []string) error {
	if len(entries) > maxReportListItems {
		return errors.New("report section exceeds maximum entries")
	}
	for _, entry := range entries {
		if len(entry) > maxReportEntryBytes {
			return errors.New("report entry exceeds maximum size")
		}
	}
	return nil
}

func normalizeReportDraft(draft Report) (Report, error) {
	if draft.Project == (protocol.ProjectID{}) {
		return Report{}, errors.New("report project is required")
	}
	if draft.Kind != ReportKindBrief && draft.Kind != ReportKindUpdate {
		return Report{}, fmt.Errorf("invalid report kind %q", draft.Kind)
	}
	if !draft.Health.valid() {
		return Report{}, fmt.Errorf("invalid report health %q", draft.Health)
	}
	draft.Summary = strings.TrimSpace(draft.Summary)
	if draft.Summary == "" || firstLineSummary(draft.Summary, maxReportSummaryBytes) == "" {
		return Report{}, errors.New("report summary is required")
	}
	if len(draft.Summary) > maxReportSummaryBytes {
		return Report{}, fmt.Errorf("report summary exceeds %d bytes", maxReportSummaryBytes)
	}
	var err error
	if draft.Done, err = normalizeReportList("done", draft.Done); err != nil {
		return Report{}, err
	}
	if draft.Doing, err = normalizeReportList("doing", draft.Doing); err != nil {
		return Report{}, err
	}
	if draft.Risks, err = normalizeReportList("risks", draft.Risks); err != nil {
		return Report{}, err
	}
	if draft.Next, err = normalizeReportList("next", draft.Next); err != nil {
		return Report{}, err
	}
	if len(draft.Items) > 0 {
		seen := make(map[uint64]bool, len(draft.Items))
		items := make([]uint64, 0, len(draft.Items))
		for _, id := range draft.Items {
			if id == 0 {
				return Report{}, errors.New("report referenced task ID must be positive")
			}
			if !seen[id] {
				seen[id] = true
				items = append(items, id)
			}
		}
		draft.Items = items
	} else {
		draft.Items = nil
	}
	return draft, nil
}

func validateStoredReport(r Report) error {
	if r.Project == (protocol.ProjectID{}) {
		return errors.New("invalid project report")
	}
	if r.Kind != ReportKindBrief && r.Kind != ReportKindUpdate {
		return errors.New("invalid project report kind")
	}
	if !r.Health.valid() {
		return errors.New("invalid project report health")
	}
	if strings.TrimSpace(r.Summary) == "" || len(r.Summary) > maxReportSummaryBytes {
		return errors.New("invalid project report summary")
	}
	if err := validateStoredReportList(r.Done); err != nil {
		return err
	}
	if err := validateStoredReportList(r.Doing); err != nil {
		return err
	}
	if err := validateStoredReportList(r.Risks); err != nil {
		return err
	}
	if err := validateStoredReportList(r.Next); err != nil {
		return err
	}
	for _, id := range r.Items {
		if id == 0 {
			return errors.New("invalid project report item reference")
		}
	}
	return nil
}

func (data *storeData) allocReportID() (uint64, error) {
	return allocNextID(&data.NextReportID, data.Reports, func(r Report) uint64 { return r.ID }, "report ID space exhausted")
}

func (data *storeData) pruneProjectReports(project protocol.ProjectID) {
	count := 0
	for _, r := range data.Reports {
		if r.Project == project {
			count++
		}
	}
	excess := count - maxReportsPerProject
	if excess <= 0 {
		return
	}
	kept := data.Reports[:0]
	for _, r := range data.Reports {
		if r.Project == project && excess > 0 {
			excess--
			continue
		}
		kept = append(kept, r)
	}
	data.Reports = kept
}

// PostReport appends a project report, prunes reports for that project to the
// latest 200 entries, updates the project's Charter status/health (without
// bumping owner-config Revision; advancing Cursor and InboxCursor when
// advanceCursor is true), closes any previous open brief item for the project,
// and creates a new InboxBrief item for briefs. Unchanged briefs only record
// history and advance the digest cursors, leaving the last update in place.
func (s *Store) PostReport(draft Report, advanceCursor bool) (Report, Charter, *InboxItem, error) {
	report, charter, briefInbox, _, _, err := s.PostReportDetailed(draft, advanceCursor, "", "")
	return report, charter, briefInbox, err
}

// PostReportDetailed behaves like PostReport and additionally supports atomic
// wake-event deduplication (via wakeEventID/wakeKind in the persisted
// WakeHandled ledger) and returns any superseded brief inbox items closed by a
// new brief so callers can resolve their H3 notifications.
func (s *Store) PostReportDetailed(
	draft Report,
	advanceCursor bool,
	wakeEventID, wakeKind string,
) (report Report, charter Charter, briefInbox *InboxItem, closedBriefs []InboxItem, skipped bool, err error) {
	return s.PostReportWithSnapshot(draft, advanceCursor, nil, wakeEventID, wakeKind)
}

// PostReportWithSnapshot behaves like PostReportDetailed and, when advanceCursor
// is true and snapshot is non-nil, advances Charter.Cursor and
// Charter.InboxCursor monotonically ONLY up to snapshot (never skipping board
// records or inbox items that arrived after the brief digest was captured).
func (s *Store) PostReportWithSnapshot(
	draft Report,
	advanceCursor bool,
	snapshot *BriefCursorSnapshot,
	wakeEventID, wakeKind string,
) (report Report, charter Charter, briefInbox *InboxItem, closedBriefs []InboxItem, skipped bool, err error) {
	report, err = normalizeReportDraft(draft)
	if err != nil {
		return Report{}, Charter{}, nil, nil, false, err
	}
	wakeEventID = strings.TrimSpace(wakeEventID)
	wakeKind = strings.TrimSpace(wakeKind)
	if wakeEventID != "" && wakeKind == "" {
		wakeKind = "brief"
	}

	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Report{}, Charter{}, nil, nil, false, err
	}
	if wakeEventID != "" && data.hasWakeHandled(wakeEventID, wakeKind) {
		if idx := data.charterIndex(report.Project); idx >= 0 {
			return Report{}, cloneCharter(data.Charters[idx]), nil, nil, true, nil
		}
		return Report{}, Charter{}, nil, nil, true, nil
	}
	charterIdx := data.charterIndex(report.Project)
	if charterIdx < 0 {
		return Report{}, Charter{}, nil, nil, false, ErrCharterNotFound
	}
	ch := &data.Charters[charterIdx]
	id, err := data.allocReportID()
	if err != nil {
		return Report{}, Charter{}, nil, nil, false, err
	}
	now := time.Now().UnixMilli()
	report.ID = id
	if report.At <= 0 {
		report.At = now
	}
	data.Reports = append(data.Reports, report)
	data.pruneProjectReports(report.Project)

	quiet := report.IsUnchangedBrief()
	if !quiet {
		if report.Health != HealthUnknown {
			ch.Health = report.Health
		}
		ch.Status = firstLineSummary(report.Summary, maxCharterStatusBytes)
		ch.StatusAt = report.At
	}
	ch.UpdatedAt = max(ch.UpdatedAt, report.At, now)
	if advanceCursor {
		if snapshot != nil {
			if snapshot.RecordCursor > ch.Cursor {
				ch.Cursor = snapshot.RecordCursor
			}
			if snapshot.InboxCursor > ch.InboxCursor {
				ch.InboxCursor = snapshot.InboxCursor
			}
		} else {
			if recPos := uint64(len(data.Records)); recPos > ch.Cursor {
				ch.Cursor = recPos
			}
			if maxInbox := data.maxProjectInboxID(report.Project); maxInbox > ch.InboxCursor {
				ch.InboxCursor = maxInbox
			}
		}
	}

	if report.Kind == ReportKindBrief && !quiet {
		closedBriefs = data.resolveProjectBriefInbox(report.Project, "", now)
		title := firstLineSummary(report.Summary, maxInboxTitleBytes)
		item, _, _, err := data.upsertInboxItem(InboxItem{
			Key:       BriefInboxKey(report.Project, report.ID),
			Kind:      InboxBrief,
			Project:   report.Project,
			Session:   report.Session,
			Report:    report.ID,
			Title:     title,
			Body:      report.Summary,
			CreatedAt: report.At,
		}, now, false)
		if err != nil {
			return Report{}, Charter{}, nil, nil, false, err
		}
		cloned := cloneInboxItem(item)
		briefInbox = &cloned
	}

	if wakeEventID != "" {
		data.recordWakeHandled(wakeEventID, wakeKind, report.At)
		data.deletePendingBriefWake(report.Project, wakeEventID)
	}

	if err := s.save(data); err != nil {
		return Report{}, Charter{}, nil, nil, false, err
	}
	return cloneReport(report), cloneCharter(*ch), briefInbox, closedBriefs, false, nil
}

// ListReports returns stored reports ordered newest first. When project is
// zero, reports across all projects are returned.
func (s *Store) ListReports(project protocol.ProjectID, limit int) ([]Report, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	var out []Report
	for _, r := range data.Reports {
		if project != (protocol.ProjectID{}) && r.Project != project {
			continue
		}
		out = append(out, cloneReport(r))
	}
	slices.SortStableFunc(out, func(a, b Report) int {
		if a.At != b.At {
			if a.At > b.At {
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
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
