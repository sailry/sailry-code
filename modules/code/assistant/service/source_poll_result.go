package assistant

import "github.com/sailry/sailry-harness/sdk/native/protocol"

// ApplyProjectSourcePollResult commits the rows and the HTTP validators that
// describe them together. A competing poll or source edit can retire the read.
func (s *Store) ApplyProjectSourcePollResult(node protocol.NodeID, polled ProjectSource, cursor SourceCursor, drafts []TriageItem, now int64) ([]TriageItem, bool, error) {
	return s.ApplyProjectSourcePollResultReconciled(node, polled, cursor, drafts, false, now)
}

// ApplyProjectSourcePollResultReconciled commits polled rows, optional upstream
// closed-item reconciliation, and cursor updates together under one store lock.
func (s *Store) ApplyProjectSourcePollResultReconciled(node protocol.NodeID, polled ProjectSource, cursor SourceCursor, drafts []TriageItem, reconcileClosed bool, now int64) ([]TriageItem, bool, error) {
	cursor = sanitizeSourceCursor(cursor)
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, false, err
	}
	idx := data.sourceIndex(polled.Project, polled.ID)
	if idx < 0 {
		return nil, false, nil
	}
	current := &data.Sources[idx]
	if sourceTargetChanged(*current, polled) || current.Enabled != polled.Enabled || current.Cursor != polled.Cursor {
		return nil, false, nil
	}
	var normalized []TriageItem
	for _, draft := range drafts {
		item, err := normalizeTriageDraft(polled.Project, polled.ID, draft, now)
		if err != nil {
			return nil, false, err
		}
		normalized = append(normalized, item)
	}
	var items []TriageItem
	var changed bool
	if len(normalized) > 0 {
		items, changed, err = data.upsertTriage(node, polled.Project, normalized, now)
		if err != nil {
			return nil, false, err
		}
	}
	if reconcileClosed {
		openRefKeys := make(map[string]bool, len(normalized))
		for _, item := range normalized {
			openRefKeys[externalRefMatchKey(item.Ref)] = true
		}
		if data.reconcileClosedTriage(polled.Project, polled.ID, openRefKeys, now) > 0 {
			changed = true
		}
	}
	if changed || current.Cursor != cursor {
		current.Cursor = cursor
		if err := s.save(data); err != nil {
			return nil, false, err
		}
	}
	return items, true, nil
}

func (data *storeData) reconcileClosedTriage(project protocol.ProjectID, sourceID string, openRefKeys map[string]bool, now int64) int {
	if project == (protocol.ProjectID{}) || sourceID == "" {
		return 0
	}
	closed := 0
	for i := range data.TriageItems {
		it := &data.TriageItems[i]
		if it.Project != project || it.SourceID != sourceID || it.Status != TriageOpen {
			continue
		}
		if openRefKeys[externalRefMatchKey(it.Ref)] {
			continue
		}
		it.Status = TriageDismissed
		if now > 0 {
			it.UpdatedAt = now
		}
		closed++
	}
	return closed
}

// ReconcileClosedTriageItems marks previously open triage items from (project,
// sourceID) whose upstream ref is no longer in openRefKeys as dismissed without
// writing a permanent tombstone, so items closed upstream disappear cleanly and
// reappear if reopened later.
func (s *Store) ReconcileClosedTriageItems(project protocol.ProjectID, sourceID string, openRefKeys map[string]bool, now int64) (int, error) {
	if project == (protocol.ProjectID{}) || sourceID == "" {
		return 0, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return 0, err
	}
	closed := data.reconcileClosedTriage(project, sourceID, openRefKeys, now)
	if closed == 0 {
		return 0, nil
	}
	return closed, s.save(data)
}
