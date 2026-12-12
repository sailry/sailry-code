package tasks

import (
	"errors"
	"fmt"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// ErrCharterNotFound indicates that a project does not have a saved charter.
var ErrCharterNotFound = errors.New("project charter not found")

// Autonomy controls which actions a project lead is allowed to perform.
type Autonomy string

const (
	AutonomyObserve Autonomy = "observe"
	AutonomyPropose Autonomy = "propose"
	AutonomyAct     Autonomy = "act"
)

func (a Autonomy) valid() bool {
	return a == AutonomyObserve || a == AutonomyPropose || a == AutonomyAct
}

// Health summarizes a project's current condition from its lead's reports.
type Health string

const (
	HealthUnknown  Health = ""
	HealthOnTrack  Health = "on_track"
	HealthAtRisk   Health = "at_risk"
	HealthOffTrack Health = "off_track"
)

func (h Health) valid() bool {
	return h == HealthUnknown || h == HealthOnTrack || h == HealthAtRisk || h == HealthOffTrack
}

const (
	LeadBot = "bot"

	// LeadDefaultGroup is the built-in group backed by the live role catalog.
	LeadDefaultGroup = "team:default"

	// DefaultProjectDailyWakeLimit bounds how many wake-triggered lead turns a
	// single project may spend per UTC day when DailyWakeLimit is unset (0).
	DefaultProjectDailyWakeLimit = 12
	// MaxProjectDailyWakeLimit caps a project's daily wake budget at Harness's
	// default per-module daily limit (48).
	MaxProjectDailyWakeLimit = 48

	maxCharterGoalBytes     = 4096
	maxCharterStatusBytes   = 512
	maxCharterErrorBytes    = 512
	maxCharterHeartbeat     = 1440
	maxCharterTimezoneBytes = 128
	maxRetiredLeadSessions  = 64
)

func currentContactLead(lead string) bool {
	if lead == LeadDefaultGroup {
		return true
	}
	if raw, ok := strings.CutPrefix(lead, "role:"); ok {
		var id protocol.RoleID
		return id.UnmarshalText([]byte(raw)) == nil && id != (protocol.RoleID{}) && id.String() == raw
	}
	raw, ok := strings.CutPrefix(lead, "team:")
	if !ok {
		return false
	}
	var id protocol.TeamID
	return id.UnmarshalText([]byte(raw)) == nil && id != (protocol.TeamID{}) && id.String() == raw
}

// ValidLead also recognizes historical role and Bot identities in stored charters.
func ValidLead(lead string) bool {
	if _, ok := LeadBotID(lead); ok {
		return true
	}
	kind, id, ok := strings.Cut(lead, ":")
	return ok && (kind == "team" || kind == "role") && id != "" &&
		!strings.Contains(id, ":") &&
		strings.IndexFunc(id, unicode.IsSpace) < 0 &&
		!strings.ContainsFunc(id, unicode.IsControl)
}

// BriefSchedule defines a project's recurring brief schedule in a form
// compatible with protocol.DispatchTimingWeeklyPayload (weekdays 1=Mon..7=Sun).
type BriefSchedule struct {
	Enabled  bool   `json:"enabled,omitempty"`
	Weekdays []int  `json:"weekdays,omitempty"`
	Hour     int    `json:"hour,omitempty"`
	Minute   int    `json:"minute,omitempty"`
	Timezone string `json:"timezone,omitempty"`
}

// IsZero reports whether the schedule is completely unset.
func (b BriefSchedule) IsZero() bool {
	return !b.Enabled && len(b.Weekdays) == 0 && b.Hour == 0 && b.Minute == 0 && b.Timezone == ""
}

func normalizeBriefSchedule(b BriefSchedule) (BriefSchedule, error) {
	if b.Enabled && len(b.Weekdays) == 0 {
		return BriefSchedule{}, errors.New("enabled brief schedule requires at least one weekday")
	}
	tz, days, err := normalizeWeeklySchedule(b.Hour, b.Minute, b.Timezone, b.Weekdays, false, "brief schedule")
	if err != nil {
		return BriefSchedule{}, err
	}
	b.Timezone, b.Weekdays = tz, days
	return b, nil
}

func validateStoredBriefSchedule(b BriefSchedule) error {
	return validateWeeklySchedule(b.Enabled, b.Hour, b.Minute, b.Timezone, b.Weekdays, "brief schedule")
}

// Charter configures a project's lead, goal, autonomy, brief schedule,
// heartbeat interval, per-project daily wake budget, and last reported status.
// Revision covers owner-edited config fields only (Lead, Goal, Autonomy, Brief,
// Heartbeat, DailyWakeLimit). Status/runtime fields (Health, Status, StatusAt,
// cursors, Session, ScheduleError) update without bumping Revision.
// Changing Lead increments LeadGeneration, records LeadChangedAt and
// LeadMinCreationOrder, retires the previous Session, and clears Session so the
// new lead starts a fresh conversation while previous sessions remain history.
type Charter struct {
	AcceptanceCommands    string               `json:"acceptance_commands"`
	Project               protocol.ProjectID   `json:"project"`
	Revision              uint64               `json:"revision"`
	Lead                  string               `json:"lead"`
	LeadRevision          uint64               `json:"lead_revision,omitempty"`
	LeadGeneration        uint64               `json:"lead_generation,omitempty"`
	LeadChangedAt         int64                `json:"lead_changed_at,omitempty"`
	LeadMinCreationOrder  uint64               `json:"lead_min_creation_order,omitempty"`
	RetiredSessions       []protocol.SessionID `json:"retired_sessions,omitempty"`
	Session               protocol.SessionID   `json:"session,omitzero"`
	Goal                  string               `json:"goal,omitempty"`
	Autonomy              Autonomy             `json:"autonomy"`
	Brief                 BriefSchedule        `json:"brief,omitzero"`
	InspectionPaused      bool                 `json:"inspection_paused"`
	Heartbeat             int                  `json:"heartbeat,omitempty"`
	DailyWakeLimit        int                  `json:"daily_wake_limit,omitempty"`
	Health                Health               `json:"health,omitempty"`
	Status                string               `json:"status,omitempty"`
	StatusAt              int64                `json:"status_at,omitempty"`
	Cursor                uint64               `json:"cursor,omitempty"`
	InboxCursor           uint64               `json:"inbox_cursor,omitempty"`
	HeartbeatCursor       uint64               `json:"heartbeat_cursor,omitempty"`
	HeartbeatInboxCursor  uint64               `json:"heartbeat_inbox_cursor,omitempty"`
	HeartbeatTriageCursor uint64               `json:"heartbeat_triage_cursor,omitempty"`
	// FeedbackSummaryAt is when the lead last posted a feedback summary the
	// owner has not replied to yet; zero once the owner writes to the lead.
	FeedbackSummaryAt int64  `json:"feedback_summary_at,omitempty"`
	ScheduleError     string `json:"schedule_error,omitempty"`
	// ExecutorModel runs dispatched work whose team or role has no bound
	// model; nil falls back to the Node default.
	ExecutorModel *protocol.RoleModel `json:"executor_model,omitempty"`
	UpdatedAt     int64               `json:"updated_at,omitempty"`
}

// HeartbeatEnabled reports whether periodic heartbeat wakes are enabled.
func (c Charter) HeartbeatEnabled() bool {
	return !c.InspectionPaused && c.Heartbeat > 0
}

// EffectiveDailyWakeLimit returns the project's UTC daily wake-triggered turn
// cap, falling back to DefaultProjectDailyWakeLimit when unset (0).
func (c Charter) EffectiveDailyWakeLimit() int {
	if c.DailyWakeLimit <= 0 {
		return DefaultProjectDailyWakeLimit
	}
	if c.DailyWakeLimit > MaxProjectDailyWakeLimit {
		return MaxProjectDailyWakeLimit
	}
	return c.DailyWakeLimit
}

// forOwner presents legacy autonomy consistently while migration still has access
// to the saved value and its revision.
func (c Charter) forOwner() Charter {
	if c.Autonomy == AutonomyObserve {
		c.Autonomy = AutonomyPropose
	}
	return c
}

func cloneCharter(c Charter) Charter {
	c.Brief.Weekdays = slices.Clone(c.Brief.Weekdays)
	c.RetiredSessions = slices.Clone(c.RetiredSessions)
	c.ExecutorModel = cloneRoleModel(c.ExecutorModel)
	return c
}

func cloneRoleModel(m *protocol.RoleModel) *protocol.RoleModel {
	if m == nil {
		return nil
	}
	out := *m
	if m.Effort != nil {
		e := *m.Effort
		out.Effort = &e
	}
	if m.Features != nil {
		f := maps.Clone(*m.Features)
		out.Features = &f
	}
	return &out
}

// normalizeRoleModel drops a model selection without a provider or model.
func normalizeRoleModel(m *protocol.RoleModel) *protocol.RoleModel {
	if m == nil || m.Provider == (protocol.RoleModel{}).Provider || strings.TrimSpace(m.Model) == "" {
		return nil
	}
	out := cloneRoleModel(m)
	out.Model = strings.TrimSpace(out.Model)
	return out
}

func appendRetiredSession(list []protocol.SessionID, id protocol.SessionID) []protocol.SessionID {
	if id == (protocol.SessionID{}) || slices.Contains(list, id) {
		return list
	}
	out := append(slices.Clone(list), id)
	if len(out) > maxRetiredLeadSessions {
		out = out[len(out)-maxRetiredLeadSessions:]
	}
	return out
}

func normalizeCharterDraft(draft Charter) (Charter, error) {
	if draft.Project == (protocol.ProjectID{}) {
		return Charter{}, errors.New("charter project is required")
	}
	draft.Lead = strings.TrimSpace(draft.Lead)
	if draft.Lead == "" || draft.Lead == "bot:default" {
		draft.Lead = LeadBot
	}
	if draft.Lead != LeadBot && !currentContactLead(draft.Lead) {
		return Charter{}, fmt.Errorf("invalid project lead %q", draft.Lead)
	}
	draft.AcceptanceCommands = normalizeCommands(draft.AcceptanceCommands)
	if _, err := AcceptanceArgv(draft.AcceptanceCommands); err != nil {
		return Charter{}, err
	}
	draft.Goal = strings.TrimSpace(draft.Goal)
	if len(draft.Goal) > maxCharterGoalBytes {
		return Charter{}, fmt.Errorf("charter goal exceeds %d bytes", maxCharterGoalBytes)
	}
	if draft.Autonomy == "" {
		draft.Autonomy = AutonomyPropose
	}
	if !draft.Autonomy.valid() {
		return Charter{}, fmt.Errorf("invalid charter autonomy %q", draft.Autonomy)
	}
	var err error
	draft.Brief, err = normalizeBriefSchedule(draft.Brief)
	if err != nil {
		return Charter{}, err
	}
	if draft.Heartbeat < 0 || draft.Heartbeat > maxCharterHeartbeat {
		return Charter{}, fmt.Errorf("invalid charter heartbeat %d", draft.Heartbeat)
	}
	if draft.DailyWakeLimit < 0 || draft.DailyWakeLimit > MaxProjectDailyWakeLimit {
		return Charter{}, fmt.Errorf("invalid charter daily wake limit %d", draft.DailyWakeLimit)
	}
	if !draft.Health.valid() {
		return Charter{}, fmt.Errorf("invalid charter health %q", draft.Health)
	}
	draft.ExecutorModel = normalizeRoleModel(draft.ExecutorModel)
	draft.Status = sanitizeSingleLine(draft.Status)
	if len(draft.Status) > maxCharterStatusBytes {
		return Charter{}, fmt.Errorf("charter status exceeds %d bytes", maxCharterStatusBytes)
	}
	draft.ScheduleError = TruncateUTF8Bytes(sanitizeSingleLine(draft.ScheduleError), maxCharterErrorBytes)
	return draft, nil
}

func validateStoredCharter(c Charter) error {
	if c.Project == (protocol.ProjectID{}) || c.Revision == 0 || !ValidLead(c.Lead) {
		return errors.New("invalid project charter")
	}
	if len(c.Goal) > maxCharterGoalBytes || (!c.Autonomy.valid() && c.Autonomy != AutonomyObserve) || !c.Health.valid() || len(c.Status) > maxCharterStatusBytes {
		return errors.New("invalid project charter")
	}
	if c.Heartbeat < 0 || c.Heartbeat > maxCharterHeartbeat {
		return errors.New("invalid project charter")
	}
	if c.DailyWakeLimit < 0 || c.DailyWakeLimit > MaxProjectDailyWakeLimit {
		return errors.New("invalid project charter")
	}
	return validateStoredBriefSchedule(c.Brief)
}

func (data *storeData) charterIndex(project protocol.ProjectID) int {
	return slices.IndexFunc(data.Charters, func(c Charter) bool { return c.Project == project })
}

func (data *storeData) leadGenerationFor(project protocol.ProjectID) uint64 {
	if project == (protocol.ProjectID{}) || len(data.LeadGenerations) == 0 {
		return 0
	}
	return data.LeadGenerations[project.String()]
}

func (data *storeData) recordLeadGeneration(project protocol.ProjectID, gen uint64) {
	if project == (protocol.ProjectID{}) || gen == 0 {
		return
	}
	if data.LeadGenerations == nil {
		data.LeadGenerations = make(map[string]uint64)
	}
	key := project.String()
	if gen > data.LeadGenerations[key] {
		data.LeadGenerations[key] = gen
	}
}

func (data *storeData) validateCommandCenter() (bool, error) {
	dropped := false
	if len(data.LeadGenerations) > 0 {
		cleanGens := make(map[string]uint64, len(data.LeadGenerations))
		for rawKey, gen := range data.LeadGenerations {
			pid, err := protocol.ParseProjectID(rawKey)
			if err != nil || pid == (protocol.ProjectID{}) || gen == 0 {
				sdklogging.Warn("tasks", "drop_invalid_lead_generation", sdklogging.Reason("invalid_entry"))
				dropped = true
				continue
			}
			key := pid.String()
			if gen > cleanGens[key] {
				cleanGens[key] = gen
			}
		}
		if len(cleanGens) == 0 {
			data.LeadGenerations = nil
		} else {
			data.LeadGenerations = cleanGens
		}
	}

	seenCharters := make(map[protocol.ProjectID]bool, len(data.Charters))
	keptCharters := data.Charters[:0]
	for _, c := range data.Charters {
		if seenCharters[c.Project] {
			sdklogging.Warn("tasks", "drop_duplicate_charter", sdklogging.Reason("duplicate"))
			dropped = true
			continue
		}
		if err := validateStoredCharter(c); err != nil {
			sdklogging.Warn("tasks", "drop_invalid_charter", sdklogging.ErrorDetail(err))
			dropped = true
			continue
		}
		seenCharters[c.Project] = true
		keptCharters = append(keptCharters, c)
		data.recordLeadGeneration(c.Project, max(c.LeadGeneration, 1))
	}
	data.Charters = keptCharters
	var maxReportID uint64
	seenReports := make(map[uint64]bool, len(data.Reports))
	keptReports := data.Reports[:0]
	for _, r := range data.Reports {
		if r.ID == 0 || seenReports[r.ID] {
			sdklogging.Warn("tasks", "drop_invalid_report", sdklogging.Reason("invalid_or_duplicate"))
			dropped = true
			continue
		}
		if err := validateStoredReport(r); err != nil {
			sdklogging.Warn("tasks", "drop_invalid_report", sdklogging.ErrorDetail(err))
			dropped = true
			continue
		}
		seenReports[r.ID] = true
		if r.ID > maxReportID {
			maxReportID = r.ID
		}
		keptReports = append(keptReports, r)
	}
	data.Reports = keptReports
	if data.NextReportID != 0 && data.NextReportID <= maxReportID {
		sdklogging.Warn("tasks", "repair_report_counter", sdklogging.Reason("counter_below_max"))
		data.NextReportID = maxReportID + 1
	}

	var maxInboxID uint64
	seenInbox := make(map[uint64]bool, len(data.Inbox))
	keptInbox := data.Inbox[:0]
	for _, it := range data.Inbox {
		if it.ID == 0 || seenInbox[it.ID] {
			sdklogging.Warn("tasks", "drop_invalid_inbox_item", sdklogging.Reason("invalid_or_duplicate"))
			dropped = true
			continue
		}
		if err := validateStoredInboxItem(it); err != nil {
			sdklogging.Warn("tasks", "drop_invalid_inbox_item", sdklogging.ErrorDetail(err))
			dropped = true
			continue
		}
		seenInbox[it.ID] = true
		if it.ID > maxInboxID {
			maxInboxID = it.ID
		}
		keptInbox = append(keptInbox, it)
	}
	data.Inbox = keptInbox
	if data.NextInboxID != 0 && data.NextInboxID <= maxInboxID {
		sdklogging.Warn("tasks", "repair_inbox_counter", sdklogging.Reason("counter_below_max"))
		data.NextInboxID = maxInboxID + 1
	}
	droppedP2, err := data.validateP2()
	return dropped || droppedP2, err
}

// ListChartersMap returns saved project charters indexed by project ID.
func (s *Store) ListChartersMap() (map[protocol.ProjectID]Charter, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	out := make(map[protocol.ProjectID]Charter, len(data.Charters))
	for _, c := range data.Charters {
		out[c.Project] = cloneCharter(c.forOwner())
	}
	return out, nil
}

// ListCharters returns all saved project charters in stored order.
func (s *Store) ListCharters() ([]Charter, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	out := make([]Charter, len(data.Charters))
	for i, c := range data.Charters {
		out[i] = cloneCharter(c.forOwner())
	}
	return out, nil
}

// ReadCharter returns the charter for project, if one exists.
func (s *Store) ReadCharter(project protocol.ProjectID) (Charter, bool, error) {
	c, found, err := s.readStoredCharter(project)
	return c.forOwner(), found, err
}

func (s *Store) readStoredCharter(project protocol.ProjectID) (Charter, bool, error) {
	if project == (protocol.ProjectID{}) {
		return Charter{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return Charter{}, false, err
	}
	i := data.charterIndex(project)
	if i < 0 {
		return Charter{}, false, nil
	}
	return cloneCharter(data.Charters[i]), true, nil
}

// SaveCharter creates (expectedRevision == 0) or updates (expectedRevision > 0)
// a project charter atomically with optimistic concurrency control. Changing
// Lead clears Session so the new lead begins a fresh conversation while
// preserving runtime Health, Status, StatusAt, and cursors from existing state.
func (s *Store) SaveCharter(draft Charter, expectedRevision uint64) (Charter, error) {
	normalized, err := normalizeCharterDraft(draft)
	if err != nil {
		return Charter{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, err
	}
	now := time.Now().UnixMilli()
	idx := data.charterIndex(normalized.Project)
	if expectedRevision == 0 {
		if idx >= 0 {
			return Charter{}, ErrRevisionConflict
		}
		prevGen := data.leadGenerationFor(normalized.Project)
		if prevGen == math.MaxUint64 {
			return Charter{}, errors.New("charter lead generation exhausted")
		}
		normalized.Revision = 1
		normalized.Session = protocol.SessionID{}
		normalized.RetiredSessions = nil
		normalized.Health = HealthUnknown
		normalized.Status = ""
		normalized.StatusAt = 0
		normalized.Cursor = 0
		normalized.InboxCursor = 0
		normalized.HeartbeatCursor = 0
		normalized.HeartbeatInboxCursor = 0
		normalized.HeartbeatTriageCursor = 0
		normalized.FeedbackSummaryAt = 0
		normalized.ScheduleError = ""
		normalized.LeadGeneration = prevGen + 1
		if normalized.LeadChangedAt <= 0 {
			normalized.LeadChangedAt = now
		}
		normalized.UpdatedAt = now
		data.recordLeadGeneration(normalized.Project, normalized.LeadGeneration)
		data.Charters = append(data.Charters, normalized)
		if err := s.save(data); err != nil {
			return Charter{}, err
		}
		return cloneCharter(normalized), nil
	}
	if idx < 0 {
		return Charter{}, ErrCharterNotFound
	}
	existing := data.Charters[idx]
	if existing.Revision != expectedRevision {
		return Charter{}, ErrRevisionConflict
	}
	if existing.Revision == math.MaxUint64 {
		return Charter{}, errors.New("charter revision exhausted")
	}

	baseGen := max(existing.LeadGeneration, data.leadGenerationFor(existing.Project))
	if baseGen == 0 {
		baseGen = 1
	}

	next := normalized
	next.Revision = existing.Revision + 1
	next.UpdatedAt = max(existing.UpdatedAt, now)
	next.RetiredSessions = slices.Clone(existing.RetiredSessions)
	next.LeadGeneration = baseGen
	next.LeadChangedAt = existing.LeadChangedAt
	next.LeadMinCreationOrder = existing.LeadMinCreationOrder
	if next.Lead != existing.Lead {
		if baseGen == math.MaxUint64 {
			return Charter{}, errors.New("charter lead generation exhausted")
		}
		// Changing the lead starts a fresh lead conversation and retires the
		// previous bound session so it becomes read-only history.
		if bot, ok := LeadBotID(existing.Lead); ok && bot != DefaultBotID && existing.Session != (protocol.SessionID{}) {
			data.RetiredBotSessions = append(data.RetiredBotSessions, retiredBotSession{Project: existing.Project, Session: existing.Session, Bot: bot})
		}
		next.RetiredSessions = appendRetiredSession(next.RetiredSessions, existing.Session)
		next.Session = protocol.SessionID{}
		next.LeadGeneration = baseGen + 1
		next.LeadChangedAt = max(existing.LeadChangedAt+1, normalized.LeadChangedAt, now)
		if normalized.LeadMinCreationOrder > next.LeadMinCreationOrder {
			next.LeadMinCreationOrder = normalized.LeadMinCreationOrder
		}
	} else {
		next.Session = existing.Session
	}
	data.recordLeadGeneration(existing.Project, next.LeadGeneration)
	next.Health = existing.Health
	next.Status = existing.Status
	next.StatusAt = existing.StatusAt
	next.Cursor = existing.Cursor
	next.InboxCursor = existing.InboxCursor
	next.HeartbeatCursor = existing.HeartbeatCursor
	next.HeartbeatInboxCursor = existing.HeartbeatInboxCursor
	next.HeartbeatTriageCursor = existing.HeartbeatTriageCursor
	next.FeedbackSummaryAt = existing.FeedbackSummaryAt
	next.ScheduleError = existing.ScheduleError
	if existing.Lead != next.Lead || next.InspectionPaused || (existing.HeartbeatEnabled() && !next.HeartbeatEnabled()) {
		data.pinProjectSubscriptions(existing)
	}
	data.Charters[idx] = next
	if err := s.save(data); err != nil {
		return Charter{}, err
	}
	return cloneCharter(next), nil
}

// BindCharterSession binds session to a project's charter if no session is
// currently bound, or succeeds idempotently if already bound to the same ID.
// Binding updates runtime state only without bumping owner-config Revision.
func (s *Store) BindCharterSession(project protocol.ProjectID, session protocol.SessionID, expectedGeneration uint64) (Charter, error) {
	return s.RebindCharterSession(project, protocol.SessionID{}, session, expectedGeneration)
}

// RebindCharterSession atomically replaces a charter's bound session when it
// currently matches previous (for example after an earlier lead session was
// archived or deleted), or succeeds idempotently when already bound to next.
// Rebinding updates runtime state only without bumping owner-config Revision.
func (s *Store) RebindCharterSession(project protocol.ProjectID, previous, next protocol.SessionID, expectedGeneration uint64) (Charter, error) {
	if project == (protocol.ProjectID{}) {
		return Charter{}, errors.New("charter project is required")
	}
	if next == (protocol.SessionID{}) {
		return Charter{}, errors.New("charter session ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return Charter{}, ErrCharterNotFound
	}
	existing := &data.Charters[idx]
	if existing.LeadGeneration != expectedGeneration {
		return Charter{}, fmt.Errorf("%w: project lead changed", ErrRevisionConflict)
	}
	if existing.Session == next {
		return cloneCharter(*existing), nil
	}
	if slices.Contains(existing.RetiredSessions, next) {
		return Charter{}, fmt.Errorf("%w: session belongs to a retired project lead", ErrRevisionConflict)
	}
	if existing.Session != previous {
		return Charter{}, fmt.Errorf("%w: charter bound to a different session", ErrRevisionConflict)
	}
	existing.RetiredSessions = appendRetiredSession(existing.RetiredSessions, previous)
	existing.Session = next
	existing.UpdatedAt = max(existing.UpdatedAt, time.Now().UnixMilli())
	if err := s.save(data); err != nil {
		return Charter{}, err
	}
	return cloneCharter(*existing), nil
}

// BumpCharterLeadGeneration monotonically increments a charter's LeadGeneration,
// retires any mismatched bound or returned session, clears Session, and updates
// LeadChangedAt / LeadMinCreationOrder without bumping owner-config Revision.
func (s *Store) BumpCharterLeadGeneration(expected Charter, retireSession protocol.SessionID, minCreationOrder uint64) (Charter, error) {
	project := expected.Project
	if project == (protocol.ProjectID{}) {
		return Charter{}, errors.New("charter project is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return Charter{}, ErrCharterNotFound
	}
	existing := &data.Charters[idx]
	if existing.LeadGeneration != expected.LeadGeneration || existing.Session != expected.Session {
		return Charter{}, fmt.Errorf("%w: project lead changed", ErrRevisionConflict)
	}
	baseGen := max(existing.LeadGeneration, data.leadGenerationFor(project))
	if baseGen == math.MaxUint64 {
		return Charter{}, errors.New("charter lead generation exhausted")
	}
	now := time.Now().UnixMilli()
	if existing.Session != (protocol.SessionID{}) {
		existing.RetiredSessions = appendRetiredSession(existing.RetiredSessions, existing.Session)
	}
	if retireSession != (protocol.SessionID{}) {
		existing.RetiredSessions = appendRetiredSession(existing.RetiredSessions, retireSession)
	}
	existing.Session = protocol.SessionID{}
	existing.LeadGeneration = baseGen + 1
	existing.LeadChangedAt = max(existing.LeadChangedAt+1, now)
	if minCreationOrder > existing.LeadMinCreationOrder {
		existing.LeadMinCreationOrder = minCreationOrder
	}
	existing.UpdatedAt = max(existing.UpdatedAt, now)
	data.recordLeadGeneration(project, existing.LeadGeneration)
	if err := s.save(data); err != nil {
		return Charter{}, err
	}
	return cloneCharter(*existing), nil
}

// SetCharterScheduleError persists or clears the latest schedule reconciliation
// error for a project's charter without bumping owner-config Revision.
func (s *Store) SetCharterScheduleError(project protocol.ProjectID, scheduleErr string) (Charter, error) {
	if project == (protocol.ProjectID{}) {
		return Charter{}, errors.New("charter project is required")
	}
	clean := TruncateUTF8Bytes(sanitizeSingleLine(scheduleErr), maxCharterErrorBytes)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return Charter{}, ErrCharterNotFound
	}
	existing := &data.Charters[idx]
	if existing.ScheduleError == clean {
		return cloneCharter(*existing), nil
	}
	existing.ScheduleError = clean
	if err := s.save(data); err != nil {
		return Charter{}, err
	}
	return cloneCharter(*existing), nil
}

// AdvanceCharterHeartbeatCursor monotonically advances a charter's heartbeat
// record and non-brief inbox cursors without bumping owner-config Revision.
func (s *Store) AdvanceCharterHeartbeatCursor(project protocol.ProjectID, recordCursor, inboxCursor uint64) (Charter, error) {
	return s.AdvanceCharterHeartbeatCursors(project, recordCursor, inboxCursor, 0)
}

// AdvanceCharterHeartbeatCursors monotonically advances a charter's heartbeat
// record, non-brief inbox, and triage sequence cursors without bumping
// owner-config Revision.
func (s *Store) AdvanceCharterHeartbeatCursors(project protocol.ProjectID, recordCursor, inboxCursor, triageCursor uint64) (Charter, error) {
	if project == (protocol.ProjectID{}) {
		return Charter{}, errors.New("charter project is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Charter{}, err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return Charter{}, ErrCharterNotFound
	}
	existing := &data.Charters[idx]
	changed := false
	if recordCursor > existing.HeartbeatCursor {
		existing.HeartbeatCursor = recordCursor
		changed = true
	}
	if inboxCursor > existing.HeartbeatInboxCursor {
		existing.HeartbeatInboxCursor = inboxCursor
		changed = true
	}
	if triageCursor > existing.HeartbeatTriageCursor {
		existing.HeartbeatTriageCursor = triageCursor
		changed = true
	}
	if !changed {
		return cloneCharter(*existing), nil
	}
	if err := s.save(data); err != nil {
		return Charter{}, err
	}
	return cloneCharter(*existing), nil
}

// MarkFeedbackSummary records that project's lead posted a feedback summary
// at, so the lead's chat waits on the owner until the owner replies.
func (s *Store) MarkFeedbackSummary(project protocol.ProjectID, at int64) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return ErrCharterNotFound
	}
	data.Charters[idx].FeedbackSummaryAt = at
	return s.save(data)
}

// ClearFeedbackSummaries marks every summary of the projects lead leads as
// answered: the owner wrote to the lead after it.
func (s *Store) ClearFeedbackSummaries(lead string) error {
	if lead == "" {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	changed := false
	for i := range data.Charters {
		if data.Charters[i].Lead == lead && data.Charters[i].FeedbackSummaryAt != 0 {
			data.Charters[i].FeedbackSummaryAt = 0
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save(data)
}

// ProjectChangeCursors returns the current board record position and highest
// non-brief inbox item ID for project.
func (s *Store) ProjectChangeCursors(project protocol.ProjectID) (uint64, uint64, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return 0, 0, err
	}
	return uint64(len(data.Records)), data.maxProjectInboxID(project), nil
}

// SyncHeartbeatCursorAfterSelfMutation advances a project's HeartbeatCursor
// and HeartbeatInboxCursor past a mutation performed by the lead itself during
// a Heartbeat turn, ONLY when those cursors still match beforeRecords /
// beforeInbox (so concurrent external changes are never skipped).
func (s *Store) SyncHeartbeatCursorAfterSelfMutation(project protocol.ProjectID, beforeRecords, beforeInbox uint64) error {
	if project == (protocol.ProjectID{}) {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return nil
	}
	existing := &data.Charters[idx]
	nowRecords := uint64(len(data.Records))
	nowInbox := data.maxProjectInboxID(project)
	changed := false
	if existing.HeartbeatCursor == beforeRecords && nowRecords > beforeRecords {
		existing.HeartbeatCursor = nowRecords
		changed = true
	}
	if existing.HeartbeatInboxCursor == beforeInbox && nowInbox > beforeInbox {
		existing.HeartbeatInboxCursor = nowInbox
		changed = true
	}
	if !changed {
		return nil
	}
	return s.save(data)
}

// AdvanceHeartbeatInboxPastSelfItems advances a charter's HeartbeatInboxCursor
// across self-generated inbox item IDs ONLY while every non-brief project inbox
// item above HeartbeatInboxCursor is in selfIDs. Any concurrent external inbox
// item stops the advance so it is never skipped.
func (s *Store) AdvanceHeartbeatInboxPastSelfItems(project protocol.ProjectID, selfIDs []uint64) error {
	if project == (protocol.ProjectID{}) || len(selfIDs) == 0 {
		return nil
	}
	selfSet := make(map[uint64]bool, len(selfIDs))
	for _, id := range selfIDs {
		if id > 0 {
			selfSet[id] = true
		}
	}
	if len(selfSet) == 0 {
		return nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return nil
	}
	ch := &data.Charters[idx]
	var above []uint64
	for _, it := range data.Inbox {
		if it.Project == project && it.Kind != InboxBrief && it.ID > ch.HeartbeatInboxCursor {
			above = append(above, it.ID)
		}
	}
	slices.Sort(above)
	newCursor := ch.HeartbeatInboxCursor
	for _, id := range above {
		if !selfSet[id] {
			break
		}
		newCursor = id
	}
	if newCursor == ch.HeartbeatInboxCursor {
		return nil
	}
	ch.HeartbeatInboxCursor = newCursor
	return s.save(data)
}

// DeleteCharter removes a project's charter when expectedRevision matches and
// dismisses all open inbox items for that project (retaining reports as
// read-only history).
func (s *Store) DeleteCharter(project protocol.ProjectID, expectedRevision uint64) error {
	_, err := s.DeleteCharterDismissed(project, expectedRevision)
	return err
}

// DeleteCharterDismissed removes a project's charter when expectedRevision
// matches, dismisses all open inbox items for that project, and returns those
// dismissed items so callers can resolve their H3 notifications.
func (s *Store) DeleteCharterDismissed(project protocol.ProjectID, expectedRevision uint64) ([]InboxItem, error) {
	if project == (protocol.ProjectID{}) {
		return nil, errors.New("charter project is required")
	}
	if expectedRevision == 0 {
		return nil, ErrRevisionConflict
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	idx := data.charterIndex(project)
	if idx < 0 {
		return nil, ErrCharterNotFound
	}
	if data.Charters[idx].Revision != expectedRevision {
		return nil, ErrRevisionConflict
	}
	now := time.Now().UnixMilli()
	dismissed := data.dismissProjectOpenInbox(project, now)
	data.recordLeadGeneration(project, max(data.Charters[idx].LeadGeneration, 1))
	data.pinProjectSubscriptions(data.Charters[idx])
	data.Charters = slices.Delete(data.Charters, idx, idx+1)
	if err := s.save(data); err != nil {
		return nil, err
	}
	return dismissed, nil
}

func sanitizeSingleLine(s string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(clean), " ")
}

func firstLineSummary(s string, maxBytes int) string {
	for _, line := range strings.Split(s, "\n") {
		if clean := sanitizeSingleLine(line); clean != "" {
			return TruncateUTF8Bytes(clean, maxBytes)
		}
	}
	return ""
}
