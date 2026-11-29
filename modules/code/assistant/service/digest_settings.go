package assistant

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// OwnerDigestConfig configures the cross-project Owner Digest wake schedule
// ("digest") and tracks the report/inbox cursor already summarized by the Bot.
type OwnerDigestConfig struct {
	Revision     uint64             `json:"revision,omitempty"`
	Enabled      bool               `json:"enabled,omitempty"`
	Weekdays     []int              `json:"weekdays,omitempty"` // 1=Mon..7=Sun; defaults to daily [1..7] when Enabled
	Hour         int                `json:"hour,omitempty"`
	Minute       int                `json:"minute,omitempty"`
	Timezone     string             `json:"timezone,omitempty"`
	Session      protocol.SessionID `json:"session,omitzero"`
	LastReportID uint64             `json:"last_report_id,omitempty"`
	LastInboxID  uint64             `json:"last_inbox_id,omitempty"`
	LastDigestAt int64              `json:"last_digest_at,omitempty"`
	UpdatedAt    int64              `json:"updated_at,omitempty"`
}

func cloneOwnerDigestConfig(cfg OwnerDigestConfig) OwnerDigestConfig {
	cfg.Weekdays = slices.Clone(cfg.Weekdays)
	return cfg
}

func normalizeOwnerDigestConfig(cfg OwnerDigestConfig) (OwnerDigestConfig, error) {
	tz, days, err := normalizeWeeklySchedule(cfg.Hour, cfg.Minute, cfg.Timezone, cfg.Weekdays, cfg.Enabled, "owner digest")
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	cfg.Timezone, cfg.Weekdays = tz, days
	return cfg, nil
}

func validateStoredOwnerDigestConfig(cfg *OwnerDigestConfig) error {
	if cfg == nil {
		return nil
	}
	return validateWeeklySchedule(cfg.Enabled, cfg.Hour, cfg.Minute, cfg.Timezone, cfg.Weekdays, "owner digest")
}

// ReadOwnerDigestConfig returns the persisted Owner Digest configuration.
func (s *Store) ReadOwnerDigestConfig() (OwnerDigestConfig, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	if data.DigestConfig == nil {
		return OwnerDigestConfig{}, nil
	}
	return cloneOwnerDigestConfig(*data.DigestConfig), nil
}

// SaveOwnerDigestConfig saves the Owner Digest schedule settings with
// optimistic revision checking while preserving Session and cursor fields.
func (s *Store) SaveOwnerDigestConfig(draft OwnerDigestConfig, expectedRevision uint64) (OwnerDigestConfig, error) {
	normalized, err := normalizeOwnerDigestConfig(draft)
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	var existing OwnerDigestConfig
	if data.DigestConfig != nil {
		existing = *data.DigestConfig
	}
	if expectedRevision != existing.Revision {
		return OwnerDigestConfig{}, ErrRevisionConflict
	}
	if existing.Revision == math.MaxUint64 {
		return OwnerDigestConfig{}, errors.New("owner digest revision exhausted")
	}
	now := time.Now().UnixMilli()
	next := normalized
	next.Revision = existing.Revision + 1
	next.UpdatedAt = max(existing.UpdatedAt, now)
	next.Session = existing.Session
	next.LastReportID = existing.LastReportID
	next.LastInboxID = existing.LastInboxID
	next.LastDigestAt = existing.LastDigestAt
	stored := cloneOwnerDigestConfig(next)
	data.DigestConfig = &stored
	if err := s.save(data); err != nil {
		return OwnerDigestConfig{}, err
	}
	return cloneOwnerDigestConfig(next), nil
}

// BindOwnerDigestSession binds or rebinds the main Bot session used for Owner
// Digest turns when the stored session currently matches previous.
func (s *Store) BindOwnerDigestSession(previous, next protocol.SessionID) (OwnerDigestConfig, error) {
	if next == (protocol.SessionID{}) {
		return OwnerDigestConfig{}, errors.New("digest session ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	var cur OwnerDigestConfig
	if data.DigestConfig != nil {
		cur = cloneOwnerDigestConfig(*data.DigestConfig)
	}
	if cur.Session == next {
		return cloneOwnerDigestConfig(cur), nil
	}
	if cur.Session != previous {
		return OwnerDigestConfig{}, fmt.Errorf("%w: digest bound to a different session", ErrRevisionConflict)
	}
	cur.Session = next
	cur.UpdatedAt = max(cur.UpdatedAt, time.Now().UnixMilli())
	data.DigestConfig = &cur
	if err := s.save(data); err != nil {
		return OwnerDigestConfig{}, err
	}
	return cloneOwnerDigestConfig(cur), nil
}

// AdvanceOwnerDigestCursor advances the Owner Digest report/inbox watermarks
// monotonically after a digest turn is queued.
func (s *Store) AdvanceOwnerDigestCursor(lastReportID, lastInboxID uint64, at int64) (OwnerDigestConfig, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return OwnerDigestConfig{}, err
	}
	var cur OwnerDigestConfig
	if data.DigestConfig != nil {
		cur = cloneOwnerDigestConfig(*data.DigestConfig)
	}
	if at <= 0 {
		at = time.Now().UnixMilli()
	}
	changed := false
	if lastReportID > cur.LastReportID {
		cur.LastReportID = lastReportID
		changed = true
	}
	if lastInboxID > cur.LastInboxID {
		cur.LastInboxID = lastInboxID
		changed = true
	}
	if at > cur.LastDigestAt {
		cur.LastDigestAt = at
		changed = true
	}
	if !changed {
		return cloneOwnerDigestConfig(cur), nil
	}
	cur.UpdatedAt = max(cur.UpdatedAt, at)
	data.DigestConfig = &cur
	if err := s.save(data); err != nil {
		return OwnerDigestConfig{}, err
	}
	return cloneOwnerDigestConfig(cur), nil
}

// OwnerDigestSummary captures the Go-only pre-check result for the "digest" wake.
type OwnerDigestSummary struct {
	HasChanges     bool
	ProjectCount   int
	NewReportCount int
	NewInboxCount  int
	OpenInboxCount int
	MaxReportID    uint64
	MaxInboxID     uint64
}

// CheckOwnerDigestChanges inspects chartered authorized projects for any new
// reports or new open inbox items since the saved digest cursor.
func (s *Store) CheckOwnerDigestChanges(allowedProjects map[protocol.ProjectID]string) (OwnerDigestSummary, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return OwnerDigestSummary{}, err
	}
	var cfg OwnerDigestConfig
	if data.DigestConfig != nil {
		cfg = *data.DigestConfig
	}
	chartered := make(map[protocol.ProjectID]bool, len(data.Charters))
	for _, c := range data.Charters {
		if c.Lead == "" {
			continue
		}
		if allowedProjects != nil {
			if _, ok := allowedProjects[c.Project]; !ok {
				continue
			}
		}
		chartered[c.Project] = true
	}
	summary := OwnerDigestSummary{
		ProjectCount: len(chartered),
		MaxReportID:  cfg.LastReportID,
		MaxInboxID:   cfg.LastInboxID,
	}
	if len(chartered) == 0 {
		return summary, nil
	}
	for _, r := range data.Reports {
		if !chartered[r.Project] {
			continue
		}
		if r.ID > summary.MaxReportID {
			summary.MaxReportID = r.ID
		}
		if r.ID > cfg.LastReportID {
			summary.NewReportCount++
		}
	}
	for _, it := range data.Inbox {
		if it.State != InboxOpen || !chartered[it.Project] {
			continue
		}
		summary.OpenInboxCount++
		if it.ID > summary.MaxInboxID {
			summary.MaxInboxID = it.ID
		}
		if it.ID > cfg.LastInboxID {
			summary.NewInboxCount++
		}
	}
	summary.HasChanges = summary.NewReportCount > 0 || summary.NewInboxCount > 0
	return summary, nil
}
