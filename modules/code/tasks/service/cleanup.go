package tasks

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// A removed task keeps only the identity needed to reject late execution
// reports. The append-only task history can still serve existing cursors.
type deletedTask struct {
	Node       protocol.NodeID    `json:"node,omitzero"`
	Work       protocol.RequestID `json:"work,omitzero"`
	Assignment protocol.SessionID `json:"assignment,omitzero"`
}

func (data *storeData) rememberDeleted(id uint64, value deletedTask) {
	if data.DeletedItems == nil {
		data.DeletedItems = make(map[uint64]deletedTask)
	}
	data.DeletedItems[id] = value
	data.LastDeletedID = max(data.LastDeletedID, id)
}

func (data *storeData) indexDeletedIdentity(id uint64, node protocol.NodeID, work protocol.RequestID, assignments ...protocol.SessionID) {
	if work != (protocol.RequestID{}) {
		data.workIDs[nodeWorkKey{node, work}] = id
	}
	for _, child := range assignments {
		if child != (protocol.SessionID{}) {
			data.assignments[assignmentKey{node, child}] = id
		}
	}
}

func (data *storeData) restoreDeletedItems() error {
	// Files saved before deletion retained identities can be recognized by
	// a missing card whose last recorded workflow state was terminal. Old
	// history names the execution UUIDs but does not contain the Node ID.
	orphanStatus := make(map[uint64]Status)
	for _, record := range data.Records {
		if _, known := data.DeletedItems[record.ItemID]; known || record.Status == "" {
			continue
		}
		if _, err := data.item(record.ItemID); err != nil {
			orphanStatus[record.ItemID] = record.Status
		}
	}
	for id, status := range orphanStatus {
		if status == Done || status == Cancelled {
			data.rememberDeleted(id, deletedTask{})
		}
	}
	for id, value := range data.DeletedItems {
		if item, _ := data.item(id); id == 0 || item != nil {
			return fmt.Errorf("invalid deleted task identity %d", id)
		}
		data.LastDeletedID = max(data.LastDeletedID, id)
		data.indexDeletedIdentity(id, value.Node, value.Work, value.Assignment)
	}
	return nil
}

// Finished reports whether a task has ended, accepted or cancelled.
func (it Item) Finished() bool {
	return it.Status == Done || it.Status == Cancelled
}

// DismissOpenInboxForItem closes the approvals, decisions and blockers still
// open on a task, as when the task is cancelled, and returns the ones it closed.
func (s *Store) DismissOpenInboxForItem(itemID uint64) ([]InboxItem, error) {
	if itemID == 0 {
		return nil, errors.New("work item ID is required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	var closed []InboxItem
	for i := range data.Inbox {
		entry := &data.Inbox[i]
		if entry.State != InboxOpen || entry.Item != itemID {
			continue
		}
		entry.State = InboxDismissed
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

// DeleteFinishedItems removes finished tasks and their inbox entries for good
// and returns the tasks it removed. A task still under way is never removed;
// unknown IDs are skipped. The task history log keeps its entries, so history
// cursors stay valid.
func (s *Store) DeleteFinishedItems(ids []uint64) ([]Item, []InboxItem, error) {
	if len(ids) == 0 {
		return nil, nil, errors.New("work item IDs are required")
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, nil, err
	}
	var removed []Item
	data.Items = slices.DeleteFunc(data.Items, func(it Item) bool {
		if !slices.Contains(ids, it.ID) || !it.Finished() || it.PendingStart != "" {
			return false
		}
		removed = append(removed, it)
		data.rememberDeleted(it.ID, deletedTask{it.Node, it.WorkID, it.Assignment})
		delete(data.WorktreeMerges, it.ID)
		return true
	})
	if len(removed) == 0 {
		return nil, nil, nil
	}
	var inbox []InboxItem
	data.Inbox = slices.DeleteFunc(data.Inbox, func(it InboxItem) bool {
		if it.Item == 0 || !slices.ContainsFunc(removed, func(item Item) bool { return item.ID == it.Item }) {
			return false
		}
		inbox = append(inbox, cloneInboxItem(it))
		return true
	})
	data.rebuildIndexes()
	if err := s.save(data); err != nil {
		return nil, nil, err
	}
	return removed, inbox, nil
}

// DeleteReportsBefore removes the reports filed before cutoff (Unix ms) and
// returns how many it removed.
func (s *Store) DeleteReportsBefore(cutoff int64) (int, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return 0, err
	}
	before := len(data.Reports)
	data.Reports = slices.DeleteFunc(data.Reports, func(r Report) bool { return r.At < cutoff })
	removed := before - len(data.Reports)
	if removed == 0 {
		return 0, nil
	}
	if err := s.save(data); err != nil {
		return 0, err
	}
	return removed, nil
}
