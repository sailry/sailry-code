// Package assistant stores profile-local work items and group definitions independently of session activity.
package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Status is a work item's explicit workflow state.
type Status string

const (
	Todo       Status = "todo"
	InProgress Status = "in_progress"
	InReview   Status = "in_review"
	Failed     Status = "failed"
	Done       Status = "done"
	Cancelled  Status = "cancelled"
)

func (s Status) valid() bool {
	return s == Todo || s == InProgress || s == InReview || s == Failed || s == Done || s == Cancelled
}

const (
	PreReviewPending  = "pending"
	PreReviewPassed   = "passed"
	PreReviewFailed   = "failed"
	PreReviewReturned = "returned"
)

const (
	OwnerActionConfirm = "confirm"
	OwnerActionMerge   = "merge"
	OwnerActionReply   = "reply"
)

// Item is a work item and its optional session reference within Node.
// For dispatched project work, Session is the originating discussion, if any,
// and Assignment is the independent work session. Old cards can identify a real
// delegated child in Assignment; they are retained without reimporting it.
// WorkExecutor records the confirmed Node dispatch target, independent of Owner.
// CreatedAt and UpdatedAt are Unix milliseconds, or zero when unknown.
type Item struct {
	Acceptance           AcceptanceResult    `json:"acceptance,omitzero"`
	ID                   uint64              `json:"id"`
	Revision             uint64              `json:"revision"`
	CreatedAt            int64               `json:"created_at,omitempty"`
	UpdatedAt            int64               `json:"updated_at,omitempty"`
	CreatedBy            string              `json:"created_by,omitempty"` // Reserved principal ID for multi-user V2.
	Acceptor             string              `json:"acceptor,omitempty"`   // Reserved designated acceptor principal ID for V2.
	Title                string              `json:"title"`
	Status               Status              `json:"status"`
	Node                 protocol.NodeID     `json:"node,omitzero"`
	Project              protocol.ProjectID  `json:"project,omitzero"`
	Session              protocol.SessionID  `json:"session,omitzero"`
	Assignment           protocol.SessionID  `json:"assignment,omitzero"`
	Target               string              `json:"target"`
	Description          string              `json:"description,omitempty"`
	AcceptanceCriteria   Criteria            `json:"acceptance_criteria,omitzero"`
	Owner                string              `json:"owner,omitempty"`
	ExecutionState       ExecutionState      `json:"execution_state,omitempty"`
	Progress             string              `json:"progress,omitempty"`
	Delivery             string              `json:"delivery,omitempty"`
	ReportSections       Sections            `json:"report_sections,omitzero"`
	PendingDelivery      string              `json:"pending_delivery,omitempty"`     // Formal delivery received after manual Done, awaiting review.
	PendingDeliveryTurn  protocol.TurnID     `json:"pending_delivery_turn,omitzero"` // Report turn of PendingDelivery.
	ReviewNote           string              `json:"review_note,omitempty"`
	ReviewCommit         string              `json:"review_commit,omitempty"` // Clean source commit captured for this delivery or owner pre-review.
	PreReviewStatus      string              `json:"pre_review_status,omitempty"`
	PreReviewRound       uint8               `json:"pre_review_round,omitempty"`
	PreReviewNote        string              `json:"pre_review_note,omitempty"`
	PreReviewTurn        protocol.TurnID     `json:"pre_review_turn,omitzero"`
	LocalReworkRevision  uint64              `json:"local_rework_revision,omitempty"`  // Board decision awaiting admission to its local execution session.
	RoutedReworkRevision uint64              `json:"routed_rework_revision,omitempty"` // Executor delivery that the desktop asked to revise.
	OwnerAsk             string              `json:"owner_ask,omitempty"`              // One-line action needed from the owner; empty means no owner confirmation required.
	OwnerAction          string              `json:"owner_action,omitempty"`           // Owner action kind set by coordinator review: confirm, merge, or reply.
	FailureReason        string              `json:"failure_reason,omitempty"`         // Human-readable reason when Status == Failed.
	ExecutionNode        protocol.NodeID     `json:"execution_node,omitzero"`
	ExecutionName        string              `json:"execution_name,omitempty"`
	Worktree             protocol.WorktreeID `json:"worktree,omitzero"`
	Branch               string              `json:"branch,omitempty"`
	ManagedWorktree      bool                `json:"managed_worktree,omitempty"`
	WorkID               protocol.RequestID  `json:"work_id,omitzero"`
	WorkRevision         uint64              `json:"work_revision,omitempty"`
	WorkExecutor         string              `json:"work_executor,omitempty"`
	WorkTurn             protocol.TurnID     `json:"work_turn,omitzero"`          // Original dispatch turn, not a follow-up report.
	WorkDeliveryTurn     protocol.TurnID     `json:"work_delivery_turn,omitzero"` // Last applied Node delivery, if known.
	SourceTurn           protocol.TurnID     `json:"source_turn,omitzero"`        // Originating discussion turn, if dispatched from a chat.
	SourceGroup          string              `json:"source_group,omitempty"`      // Originating or assigned group ("team:<id>"), separate from member executor.
	ParentTask           protocol.RequestID  `json:"parent_task,omitzero"`        // Optional parent task ID when split into subtasks.
	Resolves             ItemIDs             `json:"resolves,omitzero"`           // Optional older task IDs owned by the same contact to mark Done when this task completes.
	BatchID              string              `json:"batch_id,omitempty"`          // Groups parallel multi-Bot tasks for barrier synthesis.
	BatchGoal            string              `json:"batch_goal,omitempty"`        // Synthesis goal: cross_review, compare_proposals, parallel_delivery.
	BatchSynthesized     bool                `json:"batch_synthesized,omitempty"` // True once coordinator synthesis finalized this batch.
	ReviewerRole         string              `json:"reviewer_role,omitempty"`     // Optional independent peer reviewer Bot ("role:<uuid>").
	PeerReviewedVersion  uint64              `json:"peer_reviewed_version,omitempty"`
	DeliveryVersion      uint64              `json:"delivery_version,omitempty"` // Monotonic formal delivery sequence (Node or manual Deliver).
	NeedsInput           string              `json:"needs_input,omitempty"`
	NeedsInputOptions    InputOptions        `json:"needs_input_options,omitzero"`
	PendingStart         string              `json:"pending_start,omitempty"` // Original prepared request, for inspection.
	ExternalRefs         ExternalRefs        `json:"external_refs,omitzero"`  // Optional links to external issues or channels (Feishu, GitHub, Linear).
}

const maxExternalRefs = 8

// ExternalRefs is a JSON-array value container for bounded external issue and
// channel references that keeps Item a comparable Go value type.
type ExternalRefs struct {
	n     uint8
	items [maxExternalRefs]protocol.ExternalRef
}

func (r ExternalRefs) IsZero() bool { return r.n == 0 }
func (r ExternalRefs) Len() int     { return int(r.n) }
func (r ExternalRefs) At(i int) protocol.ExternalRef {
	return r.items[i]
}

// Slice returns a copy of the stored external references.
func (r ExternalRefs) Slice() []protocol.ExternalRef {
	if r.n == 0 {
		return nil
	}
	return append([]protocol.ExternalRef(nil), r.items[:r.n]...)
}

func (r ExternalRefs) Validate() error {
	if int(r.n) > maxExternalRefs {
		return fmt.Errorf("too many external references (max %d)", maxExternalRefs)
	}
	for i := 0; i < int(r.n); i++ {
		if err := r.items[i].Validate(); err != nil {
			return err
		}
	}
	return nil
}

func externalRefsSameTarget(a, b protocol.ExternalRef) bool {
	if !strings.EqualFold(a.Provider, b.Provider) || !strings.EqualFold(a.Kind, b.Kind) {
		return false
	}
	if strings.EqualFold(a.Provider, "github") {
		return strings.EqualFold(a.ID, b.ID)
	}
	return a.ID == b.ID
}

// Upsert inserts or updates ref by (Provider, Kind, ID) while retaining other
// external links on the same card (e.g., Feishu chat + GitHub issue).
func (r ExternalRefs) Upsert(ref protocol.ExternalRef) (ExternalRefs, error) {
	if err := ref.Validate(); err != nil {
		return ExternalRefs{}, err
	}
	for i := 0; i < int(r.n); i++ {
		if externalRefsSameTarget(r.items[i], ref) {
			r.items[i] = ref
			return r, nil
		}
	}
	if int(r.n) >= maxExternalRefs {
		return ExternalRefs{}, fmt.Errorf("too many external references (max %d)", maxExternalRefs)
	}
	r.items[r.n] = ref
	r.n++
	return r, nil
}

func NewExternalRefs(refs []protocol.ExternalRef) (ExternalRefs, error) {
	var out ExternalRefs
	if len(refs) > maxExternalRefs {
		return out, fmt.Errorf("too many external references (max %d)", maxExternalRefs)
	}
	var err error
	for _, ref := range refs {
		out, err = out.Upsert(ref)
		if err != nil {
			return ExternalRefs{}, err
		}
	}
	return out, nil
}

func (r ExternalRefs) MarshalJSON() ([]byte, error) {
	if r.n == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(r.items[:r.n])
}

func (r *ExternalRefs) UnmarshalJSON(data []byte) error {
	var raw []protocol.ExternalRef
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed, err := NewExternalRefs(raw)
	if err != nil {
		return err
	}
	*r = parsed
	return nil
}

func validPrincipalToken(value string) bool {
	return value == "" || (len(value) <= 128 && strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl))
}

// Draft supplies the initial fields of a new work item. If Session is set,
// the caller must have resolved it under Node.
type Draft struct {
	ExecutionNode      protocol.NodeID
	ExecutionName      string
	Title              string
	Node               protocol.NodeID
	Project            protocol.ProjectID
	Session            protocol.SessionID
	Target             string
	Description        string
	AcceptanceCriteria []string
	Owner              string
	SourceGroup        string
	CreatedBy          string
	Acceptor           string
	ExternalRefs       []protocol.ExternalRef
}

const (
	storeFilename = "assistant-work-items.json"
	storeVersion  = 6
)

// ErrRevisionConflict indicates that an item has changed since it was read.
var ErrRevisionConflict = errors.New("work item revision conflict")

// Per-profile mutex and stat-validated snapshot cache so distinct Store handles
// sharing one profile synchronize cleanly while independent profiles never block
// each other, and read-only calls avoid re-parsing unchanged files.
type storeLockEntry struct {
	mu              sync.Mutex
	taskGuards      map[uint64]*taskGuard
	pendingNotify   bool
	hasCache        bool
	db              native.ModuleDB
	initDB          native.ModuleDB
	dbSeq           uint64
	metaEnv         []byte
	fileInfo        fs.FileInfo
	modTimeNano     int64
	size            int64
	data            storeData
	corruptBackedUp bool
	corruptModTime  int64
	corruptSize     int64
}

var (
	storeLocksMu sync.Mutex
	storeLocks   = map[string]*storeLockEntry{}
)

func storeLockFor(path string) *storeLockEntry {
	clean := ""
	if strings.TrimSpace(path) != "" {
		clean = filepath.Clean(path)
		if resolved, err := filepath.EvalSymlinks(filepath.Dir(clean)); err == nil {
			clean = filepath.Join(resolved, filepath.Base(clean))
		}
	}
	storeLocksMu.Lock()
	defer storeLocksMu.Unlock()
	entry := storeLocks[clean]
	if entry == nil {
		entry = &storeLockEntry{}
		storeLocks[clean] = entry
	}
	return entry
}

func (s *Store) lockEntry() *storeLockEntry {
	return storeLockFor(s.path)
}

func (s *Store) lock() {
	s.lockEntry().mu.Lock()
}

func (s *Store) unlock() {
	entry := s.lockEntry()
	notify := entry.pendingNotify
	entry.pendingNotify = false
	entry.mu.Unlock()
	if notify {
		s.notifySubscribers()
	}
}

type storeData struct {
	PendingExecutionStops []ExecutionStop                `json:"pending_execution_stops,omitempty"`
	IMCursors             map[string]string              `json:"im_cursors,omitempty"`
	WorkMigration         uint64                         `json:"work_migration,omitempty"`
	GroupMigration        int                            `json:"group_migration,omitempty"`
	Version               int                            `json:"version"`
	Items                 []Item                         `json:"items"`
	DeletedItems          map[uint64]deletedTask         `json:"deleted_items,omitempty"`
	WorktreeMerges        map[uint64]TaskMerge           `json:"worktree_merges,omitempty"`
	Bindings              []Binding                      `json:"conversations,omitempty"`
	Groups                []Group                        `json:"groups,omitempty"`
	Records               []TaskRecord                   `json:"task_history,omitempty"`
	Charters              []Charter                      `json:"charters,omitempty"`
	Bots                  []Bot                          `json:"bots,omitempty"`
	RetiredBotSessions    []retiredBotSession            `json:"retired_bot_sessions,omitempty"`
	LeadGenerations       map[string]uint64              `json:"lead_generations,omitempty"`
	Reports               []Report                       `json:"reports,omitempty"`
	Inbox                 []InboxItem                    `json:"inbox,omitempty"`
	NextReportID          uint64                         `json:"next_report_id,omitempty"`
	NextInboxID           uint64                         `json:"next_inbox_id,omitempty"`
	SailryChat            *storedSailryChat              `json:"digest_config,omitempty"`
	LeadReports           map[string]uint64              `json:"lead_reports,omitempty"`
	WakeUsage             []ProjectWakeUsage             `json:"wake_usage,omitempty"`
	WakeHandled           []WakeHandled                  `json:"wake_handled,omitempty"`
	PendingBriefWakes     []PendingBriefWake             `json:"pending_brief_wakes,omitempty"`
	Minutes               []MeetingMinutes               `json:"minutes,omitempty"`
	NextMinutesID         uint64                         `json:"next_minutes_id,omitempty"`
	SourceWakes           map[string]SourceWake          `json:"source_wakes,omitempty"`
	SourceEvents          map[string]SourceReceipt       `json:"source_events,omitempty"`
	SourceEffects         map[string]SourceEffect        `json:"source_effects,omitempty"`
	Sources               []ProjectSource                `json:"sources,omitempty"`
	TriageItems           []TriageItem                   `json:"triage_items,omitempty"`
	NextTriageID          uint64                         `json:"next_triage_id,omitempty"`
	NextTriageSeq         uint64                         `json:"next_triage_seq,omitempty"`
	DismissedTriageRefs   []DismissedTriageRef           `json:"dismissed_triage_refs,omitempty"`
	ContactPermissions    map[string]protocol.Permission `json:"contact_permissions,omitempty"`
	LastDeletedID         uint64                         `json:"last_deleted_id,omitempty"`

	assignments map[assignmentKey]uint64           // Current and historical assignment owners, rebuilt on load.
	workIDs     map[nodeWorkKey]uint64             // Active Node work IDs and pending start reservations, rebuilt on load.
	retiredWork map[nodeWorkKey]retiredWorkBinding // Superseded Node work IDs of reopened items, rebuilt on load.
	guard       *taskGuard
}

type retiredWorkBinding struct {
	itemID uint64
	child  protocol.SessionID
}

func cloneStoreData(d storeData) storeData {
	out := d
	out.PendingExecutionStops = slices.Clone(d.PendingExecutionStops)
	out.Items = slices.Clone(d.Items)
	out.DeletedItems = maps.Clone(d.DeletedItems)
	out.WorktreeMerges = maps.Clone(d.WorktreeMerges)
	out.guard = nil
	if d.SourceWakes != nil {
		out.SourceWakes = make(map[string]SourceWake, len(d.SourceWakes))
		for id, w := range d.SourceWakes {
			w.Event.ExternalRefs = slices.Clone(w.Event.ExternalRefs)
			out.SourceWakes[id] = w
		}
	}
	out.IMCursors = maps.Clone(d.IMCursors)
	out.LeadReports = maps.Clone(d.LeadReports)
	out.SourceEvents = maps.Clone(d.SourceEvents)
	out.SourceEffects = maps.Clone(d.SourceEffects)
	out.ContactPermissions = maps.Clone(d.ContactPermissions)
	out.RetiredBotSessions = slices.Clone(d.RetiredBotSessions)
	out.Bindings = slices.Clone(d.Bindings)
	if d.Groups != nil {
		out.Groups = make([]Group, len(d.Groups))
		for i, g := range d.Groups {
			g.Members = slices.Clone(g.Members)
			out.Groups[i] = g
		}
	}
	out.Records = slices.Clone(d.Records)
	if d.Charters != nil {
		out.Charters = make([]Charter, len(d.Charters))
		for i, c := range d.Charters {
			out.Charters[i] = cloneCharter(c)
		}
	}
	if d.Bots != nil {
		out.Bots = make([]Bot, len(d.Bots))
		for i, b := range d.Bots {
			out.Bots[i] = cloneBot(b)
		}
	}
	out.LeadGenerations = maps.Clone(d.LeadGenerations)
	if d.Reports != nil {
		out.Reports = make([]Report, len(d.Reports))
		for i, r := range d.Reports {
			out.Reports[i] = cloneReport(r)
		}
	}
	if d.Inbox != nil {
		out.Inbox = make([]InboxItem, len(d.Inbox))
		for i, it := range d.Inbox {
			out.Inbox[i] = cloneInboxItem(it)
		}
	}
	if d.SailryChat != nil {
		out.SailryChat = &storedSailryChat{SailryChat: d.SailryChat.SailryChat}
	}
	out.WakeUsage = slices.Clone(d.WakeUsage)
	out.WakeHandled = slices.Clone(d.WakeHandled)
	out.PendingBriefWakes = slices.Clone(d.PendingBriefWakes)
	if d.Minutes != nil {
		out.Minutes = make([]MeetingMinutes, len(d.Minutes))
		for i, m := range d.Minutes {
			out.Minutes[i] = cloneMeetingMinutes(m)
		}
	}
	if d.Sources != nil {
		out.Sources = make([]ProjectSource, len(d.Sources))
		for i, src := range d.Sources {
			out.Sources[i] = cloneProjectSource(src)
		}
	}
	if d.TriageItems != nil {
		out.TriageItems = make([]TriageItem, len(d.TriageItems))
		for i, it := range d.TriageItems {
			out.TriageItems[i] = cloneTriageItem(it)
		}
	}
	out.DismissedTriageRefs = slices.Clone(d.DismissedTriageRefs)
	if d.assignments == nil {
		out.assignments = make(map[assignmentKey]uint64)
	} else {
		out.assignments = maps.Clone(d.assignments)
	}
	if d.workIDs == nil {
		out.workIDs = make(map[nodeWorkKey]uint64)
	} else {
		out.workIDs = maps.Clone(d.workIDs)
	}
	if d.retiredWork == nil {
		out.retiredWork = make(map[nodeWorkKey]retiredWorkBinding)
	} else {
		out.retiredWork = maps.Clone(d.retiredWork)
	}
	return out
}

func allocNextID[T any](nextPtr *uint64, items []T, idOf func(T) uint64, exhaustedMsg string) (uint64, error) {
	next := *nextPtr
	if next == 0 {
		next = 1
	}
	for _, it := range items {
		if id := idOf(it); id >= next {
			if id == math.MaxUint64 {
				return 0, errors.New(exhaustedMsg)
			}
			next = id + 1
		}
	}
	if next == math.MaxUint64 {
		return 0, errors.New(exhaustedMsg)
	}
	*nextPtr = next + 1
	return next, nil
}

func normalizeWeeklySchedule(hour, minute int, tz string, weekdays []int, allowAllOnEmptyEnabled bool, label string) (string, []int, error) {
	if hour < 0 || hour > 23 {
		return "", nil, fmt.Errorf("invalid %s hour %d", label, hour)
	}
	if minute < 0 || minute > 59 {
		return "", nil, fmt.Errorf("invalid %s minute %d", label, minute)
	}
	cleanTZ := strings.TrimSpace(tz)
	if len(cleanTZ) > maxCharterTimezoneBytes || strings.ContainsFunc(cleanTZ, unicode.IsControl) {
		return "", nil, fmt.Errorf("invalid %s timezone", label)
	}
	if cleanTZ != "" {
		if _, err := time.LoadLocation(cleanTZ); err != nil {
			return "", nil, fmt.Errorf("invalid %s timezone %q", label, cleanTZ)
		}
	}
	if len(weekdays) == 0 {
		if allowAllOnEmptyEnabled {
			return cleanTZ, []int{1, 2, 3, 4, 5, 6, 7}, nil
		}
		return cleanTZ, nil, nil
	}
	var seen [8]bool
	days := make([]int, 0, len(weekdays))
	for _, d := range weekdays {
		if d < 1 || d > 7 || seen[d] {
			return "", nil, fmt.Errorf("invalid %s weekday %d", label, d)
		}
		seen[d] = true
		days = append(days, d)
	}
	slices.Sort(days)
	return cleanTZ, days, nil
}

func validateWeeklySchedule(enabled bool, hour, minute int, tz string, weekdays []int, label string) error {
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return fmt.Errorf("invalid %s time", label)
	}
	if len(tz) > maxCharterTimezoneBytes || strings.TrimSpace(tz) != tz || strings.ContainsFunc(tz, unicode.IsControl) {
		return fmt.Errorf("invalid %s timezone", label)
	}
	if tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			return fmt.Errorf("invalid %s timezone", label)
		}
	}
	if enabled && len(weekdays) == 0 {
		return fmt.Errorf("enabled %s requires weekdays", label)
	}
	prev := 0
	for _, d := range weekdays {
		if d < 1 || d > 7 || d <= prev {
			return fmt.Errorf("invalid %s weekdays", label)
		}
		prev = d
	}
	return nil
}

var testSkipSync atomic.Bool

// SetTestSkipSync skips file/directory fsync barriers in JSON Store.save for
// fast ephemeral test fixtures. Production callers must never call this.
func SetTestSkipSync(skip bool) func() {
	prev := testSkipSync.Swap(skip)
	return func() { testSkipSync.Store(prev) }
}

// Store reads and writes the Assistant data owned by a single profile.
type Store struct {
	path      string
	pathErr   error
	db        native.ModuleDB
	forceSync bool
}

// NewStore uses the supplied profile directory. Store operations reject an
// empty argument instead of defaulting to the working directory.
func NewStore(profileDir string) *Store {
	return NewStoreWithDB(profileDir, nil)
}

// NewStoreWithDB backs the profile's tasks store with a Turso ModuleDB while
// retaining profileDir for one-shot migration from legacy assistant-work-items.json.
func NewStoreWithDB(profileDir string, db native.ModuleDB) *Store {
	if strings.TrimSpace(profileDir) == "" {
		return &Store{db: db}
	}
	path, err := filepath.Abs(filepath.Join(profileDir, storeFilename))
	st := &Store{path: path, pathErr: err, db: db}
	if err == nil && db != nil {
		entry := storeLockFor(path)
		entry.mu.Lock()
		storeLocksMu.Lock()
		entry.db = db
		entry.initDB = nil
		entry.hasCache = false
		entry.dbSeq = 0
		entry.metaEnv = nil
		storeLocksMu.Unlock()
		entry.mu.Unlock()
	}
	return st
}

// DetachDB clears the profile-level ModuleDB registration when a Node closes.
func (s *Store) DetachDB() {
	if s == nil || s.db == nil || s.path == "" {
		return
	}
	entry := storeLockFor(s.path)
	entry.mu.Lock()
	storeLocksMu.Lock()
	if entry.db == s.db {
		entry.db = nil
		entry.initDB = nil
		entry.hasCache = false
		entry.dbSeq = 0
		entry.metaEnv = nil
	}
	storeLocksMu.Unlock()
	entry.mu.Unlock()
}

func (s *Store) activeDB() native.ModuleDB {
	if s == nil {
		return nil
	}
	if s.db != nil {
		return s.db
	}
	if s.path == "" {
		return nil
	}
	entry := storeLockFor(s.path)
	storeLocksMu.Lock()
	db := entry.db
	storeLocksMu.Unlock()
	return db
}

// List returns work items in creation order.
func (s *Store) List() ([]Item, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	return data.Items, err
}

// Item returns a single work item by ID without cloning the full board slice.
func (s *Store) Item(id uint64) (Item, bool, error) {
	if id == 0 {
		return Item{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return Item{}, false, err
	}
	item, err := data.item(id)
	if err != nil {
		return Item{}, false, nil
	}
	return *item, true, nil
}

// ItemByAssignment finds the latest non-cancelled item whose execution session
// matches session.
func (s *Store) ItemByAssignment(session protocol.SessionID) (Item, bool, error) {
	if session == (protocol.SessionID{}) {
		return Item{}, false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return Item{}, false, err
	}
	for i := len(data.Items) - 1; i >= 0; i-- {
		it := data.Items[i]
		if it.Assignment == session && it.Status != Cancelled {
			return it, true, nil
		}
	}
	return Item{}, false, nil
}

// ItemsByIDs loads the requested work items under one store lock.
func (s *Store) ItemsByIDs(ids []uint64) (map[uint64]Item, error) {
	out := make(map[uint64]Item, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if item, err := data.item(id); err == nil {
			out[id] = *item
		}
	}
	return out, nil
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
	refs, err := NewExternalRefs(draft.ExternalRefs)
	if err != nil {
		return Item{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	now := time.Now().UnixMilli()
	item := Item{
		ID: data.nextItemID(), Revision: 1, Title: draft.Title, Status: Todo,
		Node: draft.Node, Project: draft.Project, Session: draft.Session, Target: draft.Target,
		Description: draft.Description, AcceptanceCriteria: criteriaOf(draft.AcceptanceCriteria), Owner: draft.Owner,
		SourceGroup: draft.SourceGroup, CreatedBy: draft.CreatedBy, Acceptor: draft.Acceptor,
		ExecutionNode: draft.ExecutionNode, ExecutionName: draft.ExecutionName, CreatedAt: now, UpdatedAt: now, WorkID: workID, ExternalRefs: refs,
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
		if item.Status == Cancelled {
			return TaskRecord{}, errors.New("cancelled work item cannot be edited; reopen it first")
		}
		if (item.Assignment != (protocol.SessionID{}) || item.WorkRevision != 0) && item.Session != session {
			return TaskRecord{}, errors.New("cannot change the parent session of an assigned work item")
		}
		previous := item.Session
		item.Session = session
		return TaskRecord{Kind: RecordSessionLinked, Session: session, PreviousSession: previous}, nil
	})
}

func (data *storeData) item(id uint64) (*Item, error) {
	i, ok := slices.BinarySearchFunc(data.Items, id, func(it Item, id uint64) int { return cmp.Compare(it.ID, id) })
	if !ok {
		return nil, fmt.Errorf("work item %d not found", id)
	}
	return &data.Items[i], nil
}

func (data *storeData) nextItemID() uint64 {
	last := data.LastDeletedID
	if n := len(data.Items); n > 0 {
		last = max(last, data.Items[n-1].ID)
	}
	for id := range data.DeletedItems {
		last = max(last, id)
	}
	for _, rec := range data.Records {
		last = max(last, rec.ItemID)
	}
	return last + 1
}

func (s *Store) update(id, revision uint64, edit func(*storeData, *Item) (TaskRecord, error)) (Item, error) {
	return s.updateScoped(context.Background(), id, revision, nil, edit)
}

// InboxTransition captures exact inbox changes committed during a single
// locked board operation so Node callers can reconcile H3 notifications without
// unlocking and re-reading outside the lock.
type InboxTransition struct {
	OpenedReviews   []InboxItem
	ClosedReviews   []InboxItem
	ClosedBlocked   []InboxItem
	ClosedApprovals []InboxItem
}

func (s *Store) updateScoped(ctx context.Context, id, revision uint64, scope *projectTaskScope, edit func(*storeData, *Item) (TaskRecord, error)) (Item, error) {
	item, _, err := s.updateScopedWithDelta(ctx, id, revision, scope, edit)
	return item, err
}

func (s *Store) updateScopedWithDelta(ctx context.Context, id, revision uint64, scope *projectTaskScope, edit func(*storeData, *Item) (TaskRecord, error)) (Item, InboxTransition, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	data.guard = guardFromContext(ctx)
	item, err := data.item(id)
	if scope != nil && (err != nil || !scope.matches(*item)) {
		return Item{}, InboxTransition{}, errProjectTaskUnavailable
	}
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	if item.Revision != revision {
		return Item{}, InboxTransition{}, ErrRevisionConflict
	}
	previous := *item
	record, err := edit(&data, item)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	if err := ctx.Err(); err != nil {
		return Item{}, InboxTransition{}, err
	}
	if sameItem(*item, previous) {
		return *item, InboxTransition{}, nil
	}
	return s.commitItemDelta(data, previous, item, record)
}

func (s *Store) commitItem(data storeData, previous Item, item *Item, record TaskRecord) (Item, error) {
	out, _, err := s.commitItemDelta(data, previous, item, record)
	return out, err
}

func (s *Store) commitItemDelta(data storeData, previous Item, item *Item, record TaskRecord) (Item, InboxTransition, error) {
	out, delta, err := data.applyItemDelta(previous, item, record)
	if err != nil {
		return Item{}, InboxTransition{}, err
	}
	if err := s.save(data); err != nil {
		return Item{}, InboxTransition{}, err
	}
	return out, delta, nil
}

func (data *storeData) applyItemDelta(previous Item, item *Item, record TaskRecord) (Item, InboxTransition, error) {
	var delta InboxTransition
	merge := data.WorktreeMerges[item.ID]
	if item.Status == Done && previous.Status != Done && !merge.Accepted && !previous.AcceptancePassed(data.acceptanceHash(previous)) {
		return Item{}, delta, ErrAcceptanceRequired
	}
	if previous.DeliveryVersion != item.DeliveryVersion && item.Acceptance.DeliveryVersion != item.DeliveryVersion {
		data.resetDeliveryCheck(item)
	} else if record.Kind == RecordReturned || item.Status == Todo || item.Status == Cancelled || (item.Status == InProgress && item.PreReviewStatus != PreReviewPending) {
		item.Acceptance = AcceptanceResult{}
	}
	if merge.Accepted && previous.Status == Done && item.Status != Done ||
		merge.NeedsReview && (item.Status != InReview || item.DeliveryVersion != previous.DeliveryVersion) {
		delete(data.WorktreeMerges, item.ID)
	}
	if item.Status == Cancelled && previous.Status != Cancelled && previous.ExecutionNode != (protocol.NodeID{}) &&
		previous.ExecutionNode != item.Node && previous.Assignment != (protocol.SessionID{}) && previous.WorkID != (protocol.RequestID{}) {
		stop := ExecutionStop{Work: previous.WorkID, Session: previous.Assignment}
		if !slices.Contains(data.PendingExecutionStops, stop) {
			data.PendingExecutionStops = append(data.PendingExecutionStops, stop)
		}
	}
	if err := data.recordChange(item, record); err != nil {
		return Item{}, delta, err
	}
	switch record.Kind {
	case RecordDelivered:
		delta.OpenedReviews, delta.ClosedReviews, _ = data.syncTaskReviewInboxDelta(*item, item.UpdatedAt)
	case RecordEdited:
		if item.Status == InReview || (item.Status == Done && (item.PendingDelivery != "" || previous.PendingDelivery != "")) {
			delta.OpenedReviews, delta.ClosedReviews, _ = data.syncTaskReviewInboxDelta(*item, item.UpdatedAt)
		}
	case RecordReturned, RecordAccepted, RecordHandoff:
		delta.ClosedReviews = data.resolveTaskReviewInboxDelta(item.ID, "", item.UpdatedAt)
	case RecordMoved:
		if record.PreviousStatus != InReview && item.Status == InReview {
			delta.OpenedReviews, delta.ClosedReviews, _ = data.syncTaskReviewInboxDelta(*item, item.UpdatedAt)
		} else if record.PreviousStatus == InReview && item.Status != InReview {
			delta.ClosedReviews = data.resolveTaskReviewInboxDelta(item.ID, "", item.UpdatedAt)
		} else if record.PreviousStatus == Done && item.Status != Done {
			delta.ClosedReviews = data.resolveTaskReviewInboxDelta(item.ID, "", item.UpdatedAt)
		}
	}
	// A handoff supersedes the prior execution's alerts, like a return for
	// rework. WorkRevision updates are merged separately in task_node.go.
	closeExecutionAlerts := record.Kind == RecordDelivered || record.Kind == RecordReturned ||
		record.Kind == RecordAccepted || record.Kind == RecordHandoff ||
		(previous.Status != Done && item.Status == Done) ||
		(previous.Status != Cancelled && item.Status == Cancelled) ||
		(previous.Status != InReview && item.Status == InReview)
	if closeExecutionAlerts || (previous.NeedsInput != "" && item.NeedsInput == "") {
		delta.ClosedBlocked = data.resolveTaskBlockedInboxDelta(item.ID, "", item.UpdatedAt)
	}
	if closeExecutionAlerts {
		delta.ClosedApprovals = data.resolveTaskApprovalInboxDelta(item.ID, item.UpdatedAt)
	}
	return *item, delta, nil
}

// BackfillReviewInbox ensures every InReview card and every Done card with a
// pending delivery has an up-to-date automatic review inbox item, saving once
// when any inbox entry changed. Keys make repeated runs idempotent.
func (s *Store) BackfillReviewInbox() error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	changed := false
	for _, item := range data.Items {
		if item.Status == InReview || (item.Status == Done && item.PendingDelivery != "") {
			if data.syncTaskReviewInbox(item, item.UpdatedAt) {
				changed = true
			}
		}
	}
	if !changed {
		return nil
	}
	return s.save(data)
}

func (data *storeData) recordChange(item *Item, record TaskRecord) error {
	if item.Revision == math.MaxUint64 {
		return errors.New("work item revision exhausted")
	}
	if item.BatchSynthesized && (item.Status == Todo || item.Status == InProgress ||
		item.Status == InReview && (item.PreReviewStatus == PreReviewPending || record.Kind == RecordDelivered)) {
		item.leaveCompletedBatch()
	}
	item.Revision++
	if record.Kind == RecordReturned && item.Assignment != (protocol.SessionID{}) && (item.ExecutionNode == (protocol.NodeID{}) || item.ExecutionNode == item.Node) {
		item.LocalReworkRevision = item.Revision
	} else if item.Status != InProgress || item.ReviewNote == "" {
		item.LocalReworkRevision = 0
	}
	if record.At == 0 {
		record.At = time.Now().UnixMilli()
	}
	item.UpdatedAt = max(item.CreatedAt, item.UpdatedAt, record.At)
	data.appendRecord(*item, record)
	return nil
}

// loadReadOnly returns a pointer to the cached storeData without deep-cloning.
// Callers MUST hold s.lock() and MUST NOT mutate any slice or map in the result.
func (s *Store) loadReadOnly() (*storeData, error) {
	if db := s.activeDB(); db != nil {
		return s.loadReadOnlyDB(db)
	}
	if s.pathErr != nil {
		return nil, s.pathErr
	}
	if s.path == "" {
		return nil, errors.New("assistant profile directory is required")
	}
	entry := s.lockEntry()
	if info, statErr := os.Stat(s.path); errors.Is(statErr, os.ErrNotExist) {
		entry.hasCache = false
		entry.metaEnv = nil
		entry.fileInfo = nil
		empty := &storeData{
			Version:     storeVersion,
			Items:       []Item{},
			assignments: make(map[assignmentKey]uint64),
			workIDs:     make(map[nodeWorkKey]uint64),
			retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
		}
		return empty, nil
	} else if statErr == nil && entry.hasCache && entry.fileInfo != nil &&
		os.SameFile(entry.fileInfo, info) && info.ModTime().UnixNano() == entry.modTimeNano && info.Size() == entry.size {
		return &entry.data, nil
	}
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	if entry.hasCache {
		return &entry.data, nil
	}
	return &data, nil
}

func (s *Store) load() (storeData, error) {
	if db := s.activeDB(); db != nil {
		return s.loadDB(db)
	}
	if s.pathErr != nil {
		return storeData{}, s.pathErr
	}
	if s.path == "" {
		return storeData{}, errors.New("assistant profile directory is required")
	}
	entry := s.lockEntry()
	if info, statErr := os.Stat(s.path); errors.Is(statErr, os.ErrNotExist) {
		entry.hasCache = false
		entry.metaEnv = nil
		entry.fileInfo = nil
		data := storeData{
			Version:     storeVersion,
			Items:       []Item{},
			assignments: make(map[assignmentKey]uint64),
			workIDs:     make(map[nodeWorkKey]uint64),
			retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
		}
		return data, nil
	} else if statErr == nil && entry.hasCache && entry.fileInfo != nil &&
		os.SameFile(entry.fileInfo, info) && info.ModTime().UnixNano() == entry.modTimeNano && info.Size() == entry.size {
		return cloneStoreData(entry.data), nil
	}

	data := storeData{
		assignments: make(map[assignmentKey]uint64),
		workIDs:     make(map[nodeWorkKey]uint64),
		retiredWork: make(map[nodeWorkKey]retiredWorkBinding),
	}
	file, err := os.Open(s.path)
	if errors.Is(err, os.ErrNotExist) {
		entry.hasCache = false
		entry.metaEnv = nil
		entry.fileInfo = nil
		data.Version = storeVersion
		data.Items = []Item{}
		return data, nil
	}
	if err != nil {
		return storeData{}, err
	}
	info, _ := file.Stat()
	defer file.Close()

	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return storeData{}, fmt.Errorf("read work item store: %w", err)
	}
	if data.Version < 1 || data.Version > storeVersion {
		return storeData{}, fmt.Errorf("unsupported work item store version %d", data.Version)
	}
	// Upgrade v1 stores in memory without modifying the file on read-only calls;
	// the next write persists storeVersion.
	data.Version = storeVersion
	if err := decoder.Decode(new(any)); err != io.EOF || data.Items == nil {
		return storeData{}, errors.New("invalid work item store")
	}
	for i, item := range data.Items {
		if item.ID == 0 || (i > 0 && data.Items[i-1].ID >= item.ID) || item.Revision == 0 || strings.TrimSpace(item.Title) == "" || !item.Status.valid() || !validOwner(item.Owner) {
			return storeData{}, fmt.Errorf("invalid work item at position %d", i+1)
		}
		if !validPrincipalToken(item.CreatedBy) || !validPrincipalToken(item.Acceptor) {
			return storeData{}, fmt.Errorf("invalid principal metadata at work item %d", item.ID)
		}
		if (item.PendingDeliveryTurn != (protocol.TurnID{}) && item.PendingDelivery == "") || (item.PendingDelivery != "" && item.Status != Done) {
			return storeData{}, fmt.Errorf("invalid pending delivery state at work item %d", item.ID)
		}
		if item.ExecutionState != "" && item.ExecutionState.valid() && item.Assignment == (protocol.SessionID{}) &&
			item.WorkID != (protocol.RequestID{}) && item.WorkRevision != 0 && !data.hasNodeWorkRecord(item.ID, item.WorkID) {
			// Heal a reopened card whose WorkID already switched while retaining
			// the retired execution's state and revision prior to rebinding.
			data.Items[i].ExecutionState = ""
			data.Items[i].WorkRevision = 0
			item = data.Items[i]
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
		if err := item.ExternalRefs.Validate(); err != nil {
			return storeData{}, fmt.Errorf("invalid external refs at item %d: %w", item.ID, err)
		}
	}
	if err := data.restoreDeletedItems(); err != nil {
		return storeData{}, err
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
	droppedBots := data.validateBots()
	droppedCC, err := data.validateCommandCenter()
	if err != nil {
		return storeData{}, err
	}
	if (droppedBots || droppedCC) && info != nil {
		if !entry.corruptBackedUp || entry.corruptModTime != info.ModTime().UnixNano() || entry.corruptSize != info.Size() {
			if raw, readErr := os.ReadFile(s.path); readErr == nil {
				_ = os.WriteFile(s.path+".corrupt."+strconv.FormatInt(time.Now().UnixMilli(), 10), raw, 0o600)
			}
			entry.corruptBackedUp = true
			entry.corruptModTime = info.ModTime().UnixNano()
			entry.corruptSize = info.Size()
		}
	}
	if info != nil {
		entry.data = cloneStoreData(data)
		entry.hasCache = true
		entry.metaEnv = nil
		entry.fileInfo = info
		entry.modTimeNano = info.ModTime().UnixNano()
		entry.size = info.Size()
	} else {
		entry.hasCache = false
		entry.metaEnv = nil
		entry.fileInfo = nil
	}
	return data, nil
}

// CommandCenterState is a single consistent profile snapshot combining board
// items, bindings, groups, charters, reports, inbox items, today's per-project
// UTC wake usage, group-chat meeting minutes, external project sources, and
// triage items.
type CommandCenterState struct {
	Bots               []Bot
	Items              []Item
	Bindings           []Binding
	Groups             []Group
	Charters           []Charter
	Reports            []Report
	Inbox              []InboxItem
	WakeUsage          map[protocol.ProjectID]int
	Minutes            []MeetingMinutes
	Sources            []ProjectSource
	TriageItems        []TriageItem
	ContactPermissions map[string]protocol.Permission
	SailryChat         *SailryChat
}

// ReadCommandCenter returns one consistent snapshot of the board, conversation
// bindings, groups, project charters, reports, and inbox items.
func (s *Store) ReadCommandCenter() (items []Item, bindings []Binding, groups []Group, charters []Charter, reports []Report, inbox []InboxItem, err error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	for i, c := range data.Charters {
		data.Charters[i] = c.forOwner()
	}
	return data.Items, data.Bindings, data.Groups, data.Charters, data.Reports, data.Inbox, nil
}

// ReadCommandCenterState returns one consistent snapshot including UTC daily
// wake usage for now, meeting minutes, and external project sources and
// triage items.
func (s *Store) ReadCommandCenterState(now time.Time) (CommandCenterState, error) {
	if now.IsZero() {
		now = time.Now()
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return CommandCenterState{}, err
	}
	day := wakeUsageDay(now)
	usage := make(map[protocol.ProjectID]int)
	for _, u := range data.WakeUsage {
		if u.Day == day && u.Count > 0 {
			usage[u.Project] = u.Count
		}
	}
	sources := make([]ProjectSource, len(data.Sources))
	for i, src := range data.Sources {
		sources[i] = cloneProjectSource(src)
	}
	triage := make([]TriageItem, len(data.TriageItems))
	for i, it := range data.TriageItems {
		triage[i] = cloneTriageItem(it)
	}
	sortTriageItems(triage)
	for i, c := range data.Charters {
		data.Charters[i] = c.forOwner()
	}
	perms := make(map[string]protocol.Permission, len(data.ContactPermissions))
	for k, v := range data.ContactPermissions {
		norm := NormalizeContactPermissionTarget(k)
		if k != norm {
			if _, hasCanonical := data.ContactPermissions[norm]; hasCanonical {
				continue
			}
		}
		switch v {
		case protocol.PermissionAsk, protocol.PermissionFull:
			perms[norm] = v
		case protocol.PermissionSmart, protocol.PermissionProject:
			// Smart is the default permission and omitted from sparse maps.
		}
	}
	if len(perms) == 0 {
		perms = nil
	}
	var sailryChat *SailryChat
	if data.SailryChat != nil && data.SailryChat.Session != (protocol.SessionID{}) {
		sc := SailryChat{Session: data.SailryChat.Session}
		sailryChat = &sc
	}
	return CommandCenterState{
		Bots:               data.botsWithDefault(),
		Items:              data.Items,
		Bindings:           data.Bindings,
		Groups:             nil,
		Charters:           data.Charters,
		Reports:            data.Reports,
		Inbox:              data.Inbox,
		WakeUsage:          usage,
		Minutes:            nil,
		Sources:            sources,
		TriageItems:        triage,
		ContactPermissions: perms,
		SailryChat:         sailryChat,
	}, nil
}

// NormalizeContactPermissionTarget maps all aliases of Sailry's built-in chat
// ("", "sailry", "bot", "bot:default") onto the canonical LeadBot key ("bot").
func NormalizeContactPermissionTarget(target string) string {
	key := strings.TrimSpace(target)
	switch key {
	case "", "sailry", LeadBot, "bot:" + DefaultBotID:
		return LeadBot
	default:
		return key
	}
}

// ValidContactPermissionTarget reports whether target names a valid contact
// permission scope (Sailry, a role Bot, a team Squad, or a custom bot).
func ValidContactPermissionTarget(target string) bool {
	key := NormalizeContactPermissionTarget(target)
	if key == LeadBot {
		return true
	}
	kind, id, ok := strings.Cut(key, ":")
	if !ok || strings.TrimSpace(id) == "" || len(key) > 128 || strings.ContainsFunc(key, unicode.IsControl) {
		return false
	}
	switch kind {
	case "role", "team", "bot":
		return true
	default:
		return false
	}
}

// ContactPermission returns the saved permission for a Bot, Squad, or Sailry
// chat target, defaulting to PermissionSmart.
func (s *Store) ContactPermission(target string) (protocol.Permission, error) {
	key := NormalizeContactPermissionTarget(target)
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return protocol.PermissionSmart, err
	}
	if perm, ok := data.ContactPermissions[key]; ok {
		switch perm {
		case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
			return perm, nil
		case protocol.PermissionProject:
			return protocol.PermissionSmart, nil
		}
	}
	// Honor any legacy "sailry" key written before target normalization.
	if key == LeadBot {
		if perm, ok := data.ContactPermissions["sailry"]; ok {
			switch perm {
			case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
				return perm, nil
			case protocol.PermissionProject:
				return protocol.PermissionSmart, nil
			}
		}
	}
	return protocol.PermissionSmart, nil
}

// SetContactPermission persists the unified permission for a Bot, Squad, or
// Sailry chat target (ask, smart, full).
func (s *Store) SetContactPermission(target string, perm protocol.Permission) error {
	if !ValidContactPermissionTarget(target) {
		return fmt.Errorf("invalid contact permission target %q", target)
	}
	key := NormalizeContactPermissionTarget(target)
	switch perm {
	case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
	case protocol.PermissionProject:
		perm = protocol.PermissionSmart
	default:
		return fmt.Errorf("invalid contact permission %q", perm)
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if data.ContactPermissions == nil {
		data.ContactPermissions = map[string]protocol.Permission{}
	}
	if key == LeadBot {
		delete(data.ContactPermissions, "sailry")
	}
	if perm == protocol.PermissionSmart {
		delete(data.ContactPermissions, key)
	} else {
		data.ContactPermissions[key] = perm
	}
	return s.save(data)
}

// RecordPosition returns the current 1-based task history cursor (total number
// of recorded task history entries).
func (s *Store) RecordPosition() (uint64, error) {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return 0, err
	}
	return uint64(len(data.Records)), nil
}

func (s *Store) save(data storeData) error {
	if err := s.checkTaskGuards(&data); err != nil {
		return err
	}
	data.pruneSourceState(time.Now().UnixMilli())
	data.Version = storeVersion
	if db := s.activeDB(); db != nil {
		return s.saveDB(db, data)
	}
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
	doSync := s.forceSync || !testSkipSync.Load()
	if doSync {
		if err := file.Sync(); err != nil {
			return err
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	// Do not touch the previous file until the replacement is complete.
	if err := os.Rename(name, s.path); err != nil {
		return err
	}
	if doSync {
		if dir, dirErr := os.Open(filepath.Dir(s.path)); dirErr == nil {
			_ = dir.Sync()
			_ = dir.Close()
		}
	}
	cached := cloneStoreData(data)
	cached.rebuildIndexes()
	entry := s.lockEntry()
	if info, statErr := os.Stat(s.path); statErr == nil {
		entry.data = cached
		entry.hasCache = true
		entry.metaEnv = nil
		entry.fileInfo = info
		entry.modTimeNano = info.ModTime().UnixNano()
		entry.size = info.Size()
	} else {
		entry.hasCache = false
		entry.metaEnv = nil
		entry.fileInfo = nil
	}
	entry.pendingNotify = true
	if guard := data.guard; guard != nil && entry.taskGuards[guard.item.ID] == guard {
		if item, err := data.item(guard.item.ID); err == nil {
			guard.item = *item
		}
	}
	return nil
}

func (data *storeData) indexRetiredWork(item Item, record TaskRecord) {
	if record.Kind != RecordNodeWork || item.Node == (protocol.NodeID{}) ||
		record.WorkID == (protocol.RequestID{}) || record.WorkID == item.WorkID {
		return
	}
	key := nodeWorkKey{item.Node, record.WorkID}
	if data.workIDs[key] != 0 {
		return
	}
	if data.retiredWork == nil {
		data.retiredWork = make(map[nodeWorkKey]retiredWorkBinding)
	}
	prev := data.retiredWork[key]
	if prev.itemID == 0 || prev.itemID == item.ID {
		if prev.child == (protocol.SessionID{}) {
			prev.child = record.Assignment
		}
		prev.itemID = item.ID
		data.retiredWork[key] = prev
	}
}

func (data *storeData) hasNodeWorkRecord(itemID uint64, workID protocol.RequestID) bool {
	for _, record := range data.Records {
		if record.ItemID == itemID && record.Kind == RecordNodeWork && record.WorkID == workID {
			return true
		}
	}
	return false
}

func (data *storeData) rebuildIndexes() {
	data.assignments = make(map[assignmentKey]uint64, len(data.Items))
	data.workIDs = make(map[nodeWorkKey]uint64, len(data.Items))
	data.retiredWork = make(map[nodeWorkKey]retiredWorkBinding)
	for _, item := range data.Items {
		if item.Assignment != (protocol.SessionID{}) {
			data.indexAssignment(item, item.Assignment, item.Session)
		}
		if item.WorkID != (protocol.RequestID{}) {
			_ = data.indexNodeWork(item)
		}
	}
	for id, deleted := range data.DeletedItems {
		data.LastDeletedID = max(data.LastDeletedID, id)
		data.indexDeletedIdentity(id, deleted.Node, deleted.Work, deleted.Assignment)
	}
	for _, record := range data.Records {
		data.LastDeletedID = max(data.LastDeletedID, record.ItemID)
		if deleted, ok := data.DeletedItems[record.ItemID]; ok {
			data.indexDeletedIdentity(record.ItemID, deleted.Node, record.WorkID, record.Assignment, record.PreviousAssignment)
			continue
		}
		item, err := data.item(record.ItemID)
		if err != nil {
			continue
		}
		switch record.Kind {
		case RecordExecutionLinked, RecordExecutionEvent, RecordNodeWork:
			if record.Kind != RecordNodeWork || record.Assignment != (protocol.SessionID{}) {
				data.indexAssignment(*item, record.Assignment, record.Session)
			}
			if record.PreviousAssignment != (protocol.SessionID{}) {
				data.indexAssignment(*item, record.PreviousAssignment, record.PreviousSession)
			}
			data.indexRetiredWork(*item, record)
		}
	}
}
