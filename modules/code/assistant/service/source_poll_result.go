package assistant

import "github.com/sailry/sailry-harness/sdk/native/protocol"

// ApplyProjectSourcePollResult commits the rows and the HTTP validators that
// describe them together. A competing poll or source edit can retire the read.
func (s *Store) ApplyProjectSourcePollResult(node protocol.NodeID, polled ProjectSource, cursor SourceCursor, drafts []TriageItem, now int64) ([]TriageItem, bool, error) {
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
	if changed || current.Cursor != cursor {
		current.Cursor = cursor
		if err := s.save(data); err != nil {
			return nil, false, err
		}
	}
	return items, true, nil
}
