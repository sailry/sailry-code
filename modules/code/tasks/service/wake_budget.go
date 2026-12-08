package tasks

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	maxWakeUsageRetainDays = 30
	maxWakeEventKeyBytes   = 256
	wakeHandledRetain      = 7 * 24 * time.Hour
	maxWakeHandledEntries  = 1024
	maxWakeKindBytes       = 64
)

// WakeHandled durably records wake events and delivery triages already handled
// by the assistant service so restarts between a store write and Harness job
// acknowledgement never duplicate side effects.
type WakeHandled struct {
	EventID string `json:"event_id"`
	Kind    string `json:"kind"`
	At      int64  `json:"at"`
}

func validateStoredWakeHandled(w WakeHandled) error {
	if w.EventID == "" || len(w.EventID) > maxWakeEventKeyBytes || strings.TrimSpace(w.EventID) != w.EventID || strings.ContainsFunc(w.EventID, unicode.IsControl) {
		return errors.New("invalid wake handled event ID")
	}
	if w.Kind == "" || len(w.Kind) > maxWakeKindBytes || strings.TrimSpace(w.Kind) != w.Kind || strings.ContainsFunc(w.Kind, unicode.IsControl) {
		return errors.New("invalid wake handled kind")
	}
	if w.At < 0 {
		return errors.New("invalid wake handled timestamp")
	}
	return nil
}

func (data *storeData) pruneWakeHandled(nowMs int64) {
	if len(data.WakeHandled) == 0 {
		return
	}
	var cutoff int64
	if nowMs > wakeHandledRetain.Milliseconds() {
		cutoff = nowMs - wakeHandledRetain.Milliseconds()
	}
	kept := data.WakeHandled[:0]
	for _, entry := range data.WakeHandled {
		if cutoff > 0 && entry.At > 0 && entry.At < cutoff {
			continue
		}
		kept = append(kept, entry)
	}
	if len(kept) > maxWakeHandledEntries {
		kept = append([]WakeHandled(nil), kept[len(kept)-maxWakeHandledEntries:]...)
	}
	data.WakeHandled = kept
}

func (data *storeData) hasWakeHandled(eventID, kind string) bool {
	eventID = strings.TrimSpace(eventID)
	kind = strings.TrimSpace(kind)
	if eventID == "" || kind == "" {
		return false
	}
	for _, entry := range data.WakeHandled {
		if entry.EventID == eventID && entry.Kind == kind {
			return true
		}
	}
	return false
}

func (data *storeData) recordWakeHandled(eventID, kind string, nowMs int64) (alreadyHandled bool, recorded bool) {
	eventID = strings.TrimSpace(eventID)
	kind = strings.TrimSpace(kind)
	if eventID == "" || kind == "" {
		return false, false
	}
	if len(eventID) > maxWakeEventKeyBytes {
		eventID = TruncateUTF8Bytes(eventID, maxWakeEventKeyBytes)
	}
	if len(kind) > maxWakeKindBytes {
		kind = TruncateUTF8Bytes(kind, maxWakeKindBytes)
	}
	if strings.ContainsFunc(eventID, unicode.IsControl) || strings.ContainsFunc(kind, unicode.IsControl) {
		return false, false
	}
	if data.hasWakeHandled(eventID, kind) {
		return true, false
	}
	if nowMs <= 0 {
		nowMs = time.Now().UnixMilli()
	}
	data.WakeHandled = append(data.WakeHandled, WakeHandled{
		EventID: eventID,
		Kind:    kind,
		At:      nowMs,
	})
	data.pruneWakeHandled(nowMs)
	return false, true
}

// HasWakeHandled reports whether (eventID, kind) is recorded in the persisted
// wake ledger.
func (s *Store) HasWakeHandled(eventID, kind string) (bool, error) {
	eventID = strings.TrimSpace(eventID)
	kind = strings.TrimSpace(kind)
	if eventID == "" || kind == "" || strings.ContainsFunc(eventID, unicode.IsControl) || strings.ContainsFunc(kind, unicode.IsControl) {
		return false, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return false, err
	}
	return data.hasWakeHandled(eventID, kind), nil
}

// RecordWakeHandled durably records (eventID, kind) in the wake ledger,
// pruning entries older than 7 days and capping at 1,024 entries. Returns
// alreadyHandled=true without rewriting when already recorded.
func (s *Store) RecordWakeHandled(eventID, kind string, now time.Time) (bool, error) {
	eventID = strings.TrimSpace(eventID)
	kind = strings.TrimSpace(kind)
	if eventID == "" || kind == "" || strings.ContainsFunc(eventID, unicode.IsControl) || strings.ContainsFunc(kind, unicode.IsControl) {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return false, err
	}
	already, recorded := data.recordWakeHandled(eventID, kind, now.UnixMilli())
	if already || !recorded {
		return already, nil
	}
	if err := s.save(data); err != nil {
		return false, err
	}
	return false, nil
}

// ProjectWakeUsage records UTC daily wake-triggered turn counts for one project.
type ProjectWakeUsage struct {
	Project   protocol.ProjectID `json:"project"`
	Day       string             `json:"day"` // UTC YYYY-MM-DD
	Count     int                `json:"count"`
	EventKeys []string           `json:"event_keys,omitempty"`
}

func wakeUsageDay(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	return now.UTC().Format("2006-01-02")
}

func validWakeUsageDay(day string) bool {
	if len(day) != len("2006-01-02") {
		return false
	}
	_, err := time.Parse("2006-01-02", day)
	return err == nil
}

func validateStoredWakeUsage(u ProjectWakeUsage) error {
	if u.Project == (protocol.ProjectID{}) || !validWakeUsageDay(u.Day) || u.Count < 0 {
		return errors.New("invalid project wake usage record")
	}
	if len(u.EventKeys) > MaxProjectDailyWakeLimit*2 {
		return errors.New("invalid project wake usage keys")
	}
	for _, k := range u.EventKeys {
		if k == "" || len(k) > maxWakeEventKeyBytes || strings.TrimSpace(k) != k || strings.ContainsFunc(k, unicode.IsControl) {
			return errors.New("invalid project wake usage key")
		}
	}
	return nil
}

func (data *storeData) pruneWakeUsage(now time.Time) {
	if len(data.WakeUsage) == 0 {
		return
	}
	cutoff := now.UTC().AddDate(0, 0, -maxWakeUsageRetainDays).Format("2006-01-02")
	kept := data.WakeUsage[:0]
	for _, u := range data.WakeUsage {
		if u.Day >= cutoff && u.Count > 0 {
			kept = append(kept, u)
		}
	}
	data.WakeUsage = kept
}

func (data *storeData) effectiveWakeLimit(project protocol.ProjectID) int {
	if idx := data.charterIndex(project); idx >= 0 {
		return data.Charters[idx].EffectiveDailyWakeLimit()
	}
	return DefaultProjectDailyWakeLimit
}

func normalizeWakeEventKey(eventKey string) string {
	eventKey = strings.TrimSpace(eventKey)
	if len(eventKey) > maxWakeEventKeyBytes {
		eventKey = TruncateUTF8Bytes(eventKey, maxWakeEventKeyBytes)
	}
	if strings.ContainsFunc(eventKey, unicode.IsControl) {
		return ""
	}
	return eventKey
}

// ReserveProjectWakeBudget atomically checks whether project has remaining UTC
// daily wake budget for now and, if allowed, increments the day's counter.
// Passing a non-empty eventKey makes repeated calls for the same wake event
// idempotent without double-counting (returning newlyReserved == false).
func (s *Store) ReserveProjectWakeBudget(project protocol.ProjectID, now time.Time, eventKey string) (allowed bool, newlyReserved bool, used int, limit int, err error) {
	if project == (protocol.ProjectID{}) {
		return false, false, 0, 0, errors.New("wake budget project is required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	eventKey = normalizeWakeEventKey(eventKey)

	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return false, false, 0, 0, err
	}
	limit = data.effectiveWakeLimit(project)
	day := wakeUsageDay(now)
	data.pruneWakeUsage(now)

	idx := slices.IndexFunc(data.WakeUsage, func(u ProjectWakeUsage) bool {
		return u.Project == project && u.Day == day
	})
	if idx >= 0 {
		entry := &data.WakeUsage[idx]
		if eventKey != "" && slices.Contains(entry.EventKeys, eventKey) {
			return true, false, entry.Count, limit, nil
		}
		if entry.Count >= limit {
			return false, false, entry.Count, limit, nil
		}
		entry.Count++
		if eventKey != "" && len(entry.EventKeys) < MaxProjectDailyWakeLimit*2 {
			entry.EventKeys = append(entry.EventKeys, eventKey)
		}
		used = entry.Count
	} else {
		if limit <= 0 {
			return false, false, 0, limit, nil
		}
		entry := ProjectWakeUsage{
			Project: project,
			Day:     day,
			Count:   1,
		}
		if eventKey != "" {
			entry.EventKeys = []string{eventKey}
		}
		data.WakeUsage = append(data.WakeUsage, entry)
		used = 1
	}

	if err := s.save(data); err != nil {
		return false, false, 0, limit, err
	}
	return true, true, used, limit, nil
}

// ReleaseProjectWakeBudget rolls back a newly reserved wake budget slot when
// queueing the module turn fails.
func (s *Store) ReleaseProjectWakeBudget(project protocol.ProjectID, now time.Time, eventKey string) error {
	if project == (protocol.ProjectID{}) {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	eventKey = normalizeWakeEventKey(eventKey)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	day := wakeUsageDay(now)
	idx := slices.IndexFunc(data.WakeUsage, func(u ProjectWakeUsage) bool {
		return u.Project == project && u.Day == day
	})
	if idx < 0 {
		return nil
	}
	entry := &data.WakeUsage[idx]
	if eventKey != "" {
		kIdx := slices.Index(entry.EventKeys, eventKey)
		if kIdx < 0 {
			return nil
		}
		entry.EventKeys = slices.Delete(entry.EventKeys, kIdx, kIdx+1)
	}
	if entry.Count > 0 {
		entry.Count--
	}
	if entry.Count == 0 {
		data.WakeUsage = slices.Delete(data.WakeUsage, idx, idx+1)
	}
	return s.save(data)
}

// ProjectWakeUsageToday returns today's UTC wake turn count and effective daily
// budget for project.
func (s *Store) ProjectWakeUsageToday(project protocol.ProjectID, now time.Time) (used int, limit int, err error) {
	if project == (protocol.ProjectID{}) {
		return 0, DefaultProjectDailyWakeLimit, nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return 0, 0, err
	}
	limit = data.effectiveWakeLimit(project)
	day := wakeUsageDay(now)
	for _, u := range data.WakeUsage {
		if u.Project == project && u.Day == day {
			return u.Count, limit, nil
		}
	}
	return 0, limit, nil
}

// ReadWakeUsageForDay returns the UTC daily wake count for every project with
// non-zero usage on now's UTC date.
func (s *Store) ReadWakeUsageForDay(now time.Time) (map[protocol.ProjectID]int, error) {
	if now.IsZero() {
		now = time.Now()
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	day := wakeUsageDay(now)
	out := make(map[protocol.ProjectID]int)
	for _, u := range data.WakeUsage {
		if u.Day == day && u.Count > 0 {
			out[u.Project] = u.Count
		}
	}
	return out, nil
}
