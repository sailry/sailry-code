package tasks

import (
	"context"
	"errors"
	"sync"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskGuard struct {
	id   uint64
	item Item
}
type taskGuardKey struct{}

func guardFromContext(ctx context.Context) *taskGuard {
	guard, _ := ctx.Value(taskGuardKey{}).(*taskGuard)
	return guard
}

// GuardTask fences changes to one card across a Node admission or workspace
// operation. Other cards and profile reads remain available during I/O.
func (s *Store) GuardTask(ctx context.Context, id uint64) (context.Context, func(), error) {
	s.lock()
	defer s.unlock()
	entry := s.lockEntry()
	if entry.taskGuards[id] != nil {
		return ctx, nil, &protocol.Fault{Code: protocol.ErrorCodeBusy, Message: "task operation is already in progress"}
	}
	data, err := s.load()
	if err != nil {
		return ctx, nil, err
	}
	item, err := data.item(id)
	if err != nil {
		return ctx, nil, errProjectTaskUnavailable
	}
	guard := &taskGuard{id: id, item: *item}
	if entry.taskGuards == nil {
		entry.taskGuards = make(map[uint64]*taskGuard)
	}
	entry.taskGuards[id] = guard
	return context.WithValue(ctx, taskGuardKey{}, guard), sync.OnceFunc(func() {
		s.lock()
		delete(entry.taskGuards, id)
		s.unlock()
	}), nil
}

func (item Item) awaitingReworkAdmission() bool {
	return item.Status == InProgress && (item.LocalReworkRevision != 0 ||
		item.RoutedReworkRevision != 0 && item.RoutedReworkRevision == item.WorkRevision)
}

// PendingMergeDelivery is the narrow exception for a turn that stopped
// after committing its delivery but before formally submitting it.
func (item Item) PendingMergeDelivery() bool {
	return item.Status == InProgress && item.PreReviewStatus == PreReviewPending && !item.awaitingReworkAdmission() &&
		item.ManagedWorktree && item.Worktree != (protocol.WorktreeID{}) && item.Branch != "" &&
		item.ReviewCommit != "" && item.Delivery != ""
}

// Item is intentionally a comparable value, including its bounded collections.
// Compare the entire value: some receipt metadata is saved without advancing
// the public revision and still has to respect an in-flight guard.
func sameItem(a, b Item) bool { return a == b }

func (s *Store) checkTaskGuards(data *storeData) error {
	for id, guard := range s.lockEntry().taskGuards {
		if data.guard != guard {
			item, err := data.item(id)
			if err != nil || !sameItem(*item, guard.item) {
				return &protocol.Fault{Code: protocol.ErrorCodeBusy, Message: "task operation is in progress"}
			}
		}
	}
	for id, merge := range data.WorktreeMerges {
		if merge.Pending() {
			item, err := data.item(id)
			if err != nil || item.Revision != merge.Revision || item.Status != InReview &&
				(!item.PendingMergeDelivery() || item.ReviewCommit != merge.Commit || item.Worktree != merge.Source || item.Branch != merge.Branch) {
				return &protocol.Fault{Code: protocol.ErrorCodeBusy, Message: "task worktree merge is awaiting confirmation"}
			}
		}
	}
	return nil
}

// TaskMerge pins a reviewed commit and its destination before a Git operation.
// A completed receipt also identifies a retry after acceptance or cleanup.
type TaskMerge struct {
	Revision       uint64              `json:"revision"`
	Source         protocol.WorktreeID `json:"source"`
	Target         protocol.WorktreeID `json:"target"`
	Branch         string              `json:"branch"`
	Commit         string              `json:"commit"`
	TargetBranch   string              `json:"target_branch"`
	ExpectedHead   string              `json:"expected_head,omitempty"`
	ExpectedIndex  string              `json:"expected_index,omitempty"`
	RequestID      protocol.RequestID  `json:"request_id,omitzero"`
	RequestVersion uint16              `json:"request_version,omitempty"`
	Automatic      bool                `json:"automatic,omitempty"`
	NeedsReview    bool                `json:"needs_review,omitempty"`
	Accepted       bool                `json:"accepted,omitempty"`
}

// Pending indicates that an unresolved receipt still fences task changes.
func (m TaskMerge) Pending() bool {
	return m != (TaskMerge{}) && !m.Accepted && !m.NeedsReview
}

func (s *Store) TaskMerge(id uint64) (TaskMerge, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	return data.WorktreeMerges[id], err
}

func (s *Store) SetTaskMerge(ctx context.Context, id uint64, merge TaskMerge) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	data.guard = guardFromContext(ctx)
	if data.guard == nil || s.lockEntry().taskGuards[id] != data.guard {
		return errors.New("task merge requires its task guard")
	}
	if merge == (TaskMerge{}) {
		delete(data.WorktreeMerges, id)
	} else {
		if data.WorktreeMerges[id] == (TaskMerge{}) {
			// Recheck the charter under the same lock that pins the request.
			// Existing admissions must still be reconciled after a rules change.
			item := data.guard.item
			hash := data.acceptanceHash(item)
			if !item.AcceptancePassed(hash) || merge.Automatic && (!item.HasDeliveryProof(hash) || item.Acceptance.Commit != merge.Commit) {
				return ErrAcceptanceRequired
			}
		}
		if old := data.WorktreeMerges[id]; old != (TaskMerge{}) && old != merge {
			old.NeedsReview = true
			if old != merge || old.Accepted {
				return ErrRevisionConflict
			}
		}
		if data.WorktreeMerges == nil {
			data.WorktreeMerges = make(map[uint64]TaskMerge)
		}
		data.WorktreeMerges[id] = merge
	}
	return s.save(data)
}
