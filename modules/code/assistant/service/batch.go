package assistant

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	MaxBatchItems      = 5
	maxBatchIDBytes    = 64
	BatchGoalReview    = "cross_review"
	BatchGoalProposals = "compare_proposals"
	BatchGoalParallel  = "parallel_delivery"
)

func parseRoleIDText(raw string) (protocol.RoleID, error) {
	var id protocol.RoleID
	if err := id.UnmarshalText([]byte(strings.TrimSpace(raw))); err != nil || id == (protocol.RoleID{}) {
		return protocol.RoleID{}, fmt.Errorf("invalid role id %q", raw)
	}
	return id, nil
}

func NormalizeBatchID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", nil
	}
	if len(id) > maxBatchIDBytes {
		return "", fmt.Errorf("batch_id exceeds %d bytes", maxBatchIDBytes)
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ':' || r == '.') {
			return "", fmt.Errorf("invalid batch_id %q", id)
		}
	}
	return id, nil
}

func NormalizeBatchGoal(raw string) (string, error) {
	goal := strings.ToLower(strings.TrimSpace(raw))
	switch goal {
	case "", BatchGoalReview, BatchGoalProposals, BatchGoalParallel:
		return goal, nil
	default:
		return "", fmt.Errorf("invalid batch_goal %q", raw)
	}
}

func NormalizeReviewerRole(raw string) (string, error) {
	role := strings.TrimSpace(raw)
	if role == "" {
		return "", nil
	}
	trimmed := strings.TrimPrefix(role, "role:")
	id, err := parseRoleIDText(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid reviewer_role %q", raw)
	}
	return "role:" + id.String(), nil
}

func (item Item) DeliverySequence() uint64 {
	if item.DeliveryVersion != 0 {
		return item.DeliveryVersion
	}
	if item.WorkRevision != 0 {
		return item.WorkRevision
	}
	return item.Revision
}

// NeedsPeerReview reports whether item has an independent ReviewerRole that has
// not yet approved its current delivery version.
func (item Item) NeedsPeerReview() bool {
	if strings.TrimSpace(item.ReviewerRole) == "" {
		return false
	}
	if item.Status == Done || item.Status == Failed || item.Status == Cancelled {
		return false
	}
	return item.PeerReviewedVersion < item.DeliverySequence()
}

// AttachOrchestration binds optional batch synthesis metadata and/or an
// independent peer reviewer role to an existing board item.
func (s *Store) AttachOrchestration(id uint64, batchID, batchGoal, reviewerRole string) (Item, error) {
	cleanBatch, err := NormalizeBatchID(batchID)
	if err != nil {
		return Item{}, err
	}
	cleanGoal, err := NormalizeBatchGoal(batchGoal)
	if err != nil {
		return Item{}, err
	}
	cleanReviewer, err := NormalizeReviewerRole(reviewerRole)
	if err != nil {
		return Item{}, err
	}
	if cleanBatch == "" && cleanGoal == "" && cleanReviewer == "" {
		item, ok, err := s.Item(id)
		if err != nil {
			return Item{}, err
		}
		if !ok {
			return Item{}, errors.New("work item not found")
		}
		return item, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	if cleanBatch != "" {
		count := 0
		for _, other := range data.Items {
			if other.BatchID == cleanBatch && other.ID != id {
				count++
			}
		}
		if count >= MaxBatchItems {
			return Item{}, fmt.Errorf("batch %q already reached the maximum of %d parallel tasks", cleanBatch, MaxBatchItems)
		}
	}
	item, err := data.item(id)
	if err != nil {
		return Item{}, err
	}
	previous := *item
	if cleanBatch != "" {
		item.BatchID = cleanBatch
		item.BatchSynthesized = false
	}
	if cleanGoal != "" {
		item.BatchGoal = cleanGoal
	}
	if cleanReviewer != "" {
		item.ReviewerRole = cleanReviewer
	}
	committed, _, err := s.commitItemDelta(data, previous, item, TaskRecord{Kind: RecordEdited, Status: item.Status})
	return committed, err
}

// ListBatchItems returns all items belonging to batchID ordered by item ID.
func (s *Store) ListBatchItems(batchID string) ([]Item, error) {
	cleanBatch := strings.TrimSpace(batchID)
	if cleanBatch == "" {
		return nil, nil
	}
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range data.Items {
		if it.BatchID == cleanBatch {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b Item) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// ItemReadyForBatchBarrier reports whether a batch member has reached a state
// where coordinator synthesis can consume its outcome.
func ItemReadyForBatchBarrier(item Item) bool {
	if item.NeedsPeerReview() {
		return false
	}
	switch item.Status {
	case Done, Failed, Cancelled:
		return true
	case InReview:
		return true
	case InProgress:
		return item.PreReviewStatus == PreReviewPending
	default:
		return false
	}
}

// BatchReadyForSynthesis reports whether all items in batchID are ready for a
// single coordinator synthesis turn and have not already been synthesized.
func (s *Store) BatchReadyForSynthesis(batchID string) ([]Item, bool, error) {
	items, err := s.ListBatchItems(batchID)
	if err != nil || len(items) == 0 {
		return items, false, err
	}
	allSynthesized := true
	for _, it := range items {
		if !it.BatchSynthesized {
			allSynthesized = false
		}
		if !ItemReadyForBatchBarrier(it) {
			return items, false, nil
		}
	}
	if allSynthesized {
		return items, false, nil
	}
	return items, true, nil
}

// RecordPeerReviewPassed records that an independent ReviewerRole approved the
// current delivery version so the task can advance to coordinator reporting or
// batch barrier synthesis.
func (s *Store) RecordPeerReviewPassed(id, revision, deliveryVersion uint64, note string) (Item, error) {
	clean := strings.TrimSpace(note)
	item, _, err := s.updateScopedWithDelta(context.Background(), id, revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.Status != InReview && !(item.Status == InProgress && item.PreReviewStatus == PreReviewPending) {
			return TaskRecord{}, errors.New("work item is not in review")
		}
		if deliveryVersion == 0 {
			deliveryVersion = item.DeliverySequence()
		}
		if item.DeliveryVersion == 0 {
			item.DeliveryVersion = deliveryVersion
		}
		if deliveryVersion > item.PeerReviewedVersion {
			item.PeerReviewedVersion = deliveryVersion
		}
		item.PreReviewTurn = protocol.TurnID{}
		if clean != "" {
			item.PreReviewNote = clean
		}
		return TaskRecord{Kind: RecordEdited, Status: item.Status, Text: clean}, nil
	})
	return item, err
}

func mergeInboxTransition(dst *InboxTransition, add InboxTransition) {
	dst.OpenedReviews = append(dst.OpenedReviews, add.OpenedReviews...)
	dst.ClosedReviews = append(dst.ClosedReviews, add.ClosedReviews...)
	dst.ClosedBlocked = append(dst.ClosedBlocked, add.ClosedBlocked...)
	dst.ClosedApprovals = append(dst.ClosedApprovals, add.ClosedApprovals...)
}

// CompleteBatchSynthesisWithDelta marks all items in batchID synthesized and
// applies the coordinator's unified outcome and structured sections.
func (s *Store) CompleteBatchSynthesisWithDelta(batchID, summary, outcome, ownerAsk string, sections []TaskSection) ([]Item, InboxTransition, error) {
	cleanBatch := strings.TrimSpace(batchID)
	if cleanBatch == "" {
		return nil, InboxTransition{}, errors.New("batch_id is required")
	}
	cleanSummary := strings.TrimSpace(summary)
	ask := strings.TrimSpace(ownerAsk)
	kind := strings.ToLower(strings.TrimSpace(outcome))
	switch kind {
	case "":
		if ask == "" {
			kind = "done"
		} else {
			kind = OwnerActionReply
		}
	case "done", "failed", OwnerActionConfirm, OwnerActionMerge, OwnerActionReply:
	default:
		return nil, InboxTransition{}, fmt.Errorf("invalid batch outcome %q", outcome)
	}
	normSections, err := NormalizeSections(sections)
	if err != nil {
		return nil, InboxTransition{}, err
	}
	items, err := s.ListBatchItems(cleanBatch)
	if err != nil {
		return nil, InboxTransition{}, err
	}
	if len(items) == 0 {
		return nil, InboxTransition{}, errors.New("batch not found")
	}
	var updated []Item
	var combined InboxTransition
	for pos, existing := range items {
		next, delta, err := s.updateScopedWithDelta(context.Background(), existing.ID, existing.Revision, nil, func(_ *storeData, item *Item) (TaskRecord, error) {
			previousStatus := item.Status
			item.BatchSynthesized = true
			item.PreReviewTurn = protocol.TurnID{}
			if item.Status != Failed && item.Status != Cancelled {
				item.PreReviewStatus = PreReviewPassed
				if cleanSummary != "" {
					item.PreReviewNote = cleanSummary
				}
				if pos == 0 && len(normSections) > 0 {
					item.ReportSections = SectionsOf(normSections)
				}
				itemKind := kind
				itemAsk := ask
				if itemKind == OwnerActionMerge {
					if !item.ManagedWorktree {
						if itemAsk == "" {
							itemKind = "done"
						} else {
							itemKind = OwnerActionReply
						}
					} else if item.ReviewCommit == "" {
						itemKind = OwnerActionReply
					}
				} else if itemKind == "done" && item.ManagedWorktree && item.ReviewCommit != "" {
					// Preserve unmerged isolated-worktree commits for explicit owner merge.
					itemKind = OwnerActionMerge
				}
				switch itemKind {
				case "done":
					item.Status = Done
					item.OwnerAsk = ""
					item.OwnerAction = ""
					item.FailureReason = ""
					item.NeedsInput = ""
				case "failed":
					item.Status = Failed
					item.FailureReason = cmp.Or(itemAsk, cleanSummary)
					item.OwnerAsk = ""
					item.OwnerAction = ""
				default:
					item.Status = InReview
					item.OwnerAction = itemKind
					item.OwnerAsk = itemAsk
				}
			}
			recKind := RecordEdited
			if item.Status == Done && previousStatus != Done {
				recKind = RecordAccepted
			} else if item.Status != previousStatus {
				recKind = RecordMoved
			}
			return TaskRecord{Kind: recKind, PreviousStatus: previousStatus, Status: item.Status, Text: cleanSummary}, nil
		})
		if err != nil {
			return nil, InboxTransition{}, err
		}
		mergeInboxTransition(&combined, delta)
		updated = append(updated, next)
	}
	return updated, combined, nil
}
