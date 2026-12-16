package tasks

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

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
)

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
		if recPos := uint64(len(data.Records)); recPos > ch.Cursor {
			ch.Cursor = recPos
		}
		if maxInbox := data.maxProjectInboxID(report.Project); maxInbox > ch.InboxCursor {
			ch.InboxCursor = maxInbox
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
