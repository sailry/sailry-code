package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	MaxBatchItems      = 5
	maxBatchIDBytes    = 64
	maxResolvesItems   = 8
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

// ItemIDs is a bounded JSON-array value container for task item IDs that keeps
// Item a comparable Go value type.
type ItemIDs struct {
	n     uint8
	items [maxResolvesItems]uint64
}

func (r ItemIDs) IsZero() bool { return r.n == 0 }
func (r ItemIDs) Len() int     { return int(r.n) }

func (r ItemIDs) Slice() []uint64 {
	if r.n == 0 {
		return nil
	}
	return append([]uint64(nil), r.items[:r.n]...)
}

func itemIDsFromSlice(ids []uint64) ItemIDs {
	var out ItemIDs
	for i := 0; i < len(ids) && i < maxResolvesItems; i++ {
		out.items[i] = ids[i]
		out.n++
	}
	return out
}

func (r ItemIDs) MarshalJSON() ([]byte, error) {
	if r.n == 0 {
		return []byte("null"), nil
	}
	return json.Marshal(r.items[:r.n])
}

func (r *ItemIDs) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*r = ItemIDs{}
		return nil
	}
	var ids []uint64
	if err := json.Unmarshal(data, &ids); err != nil {
		return err
	}
	clean, err := NormalizeResolves(ids, 0)
	if err != nil {
		return err
	}
	*r = itemIDsFromSlice(clean)
	return nil
}

// NormalizeResolves validates and deduplicates task item IDs that a follow-up
// task will automatically close out once completed.
func NormalizeResolves(ids []uint64, self uint64) ([]uint64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	seen := make(map[uint64]struct{}, len(ids))
	out := make([]uint64, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			return nil, errors.New("resolves must contain positive integer task item IDs")
		}
		if self != 0 && id == self {
			return nil, errors.New("a task cannot resolve itself")
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) > maxResolvesItems {
			return nil, fmt.Errorf("resolves cannot exceed %d task items", maxResolvesItems)
		}
	}
	return out, nil
}

// AttachResolves binds earlier task item IDs to be automatically marked Done
// when item id completes.
func (s *Store) AttachResolves(id uint64, resolves []uint64) (Item, error) {
	clean, err := NormalizeResolves(resolves, id)
	if err != nil {
		return Item{}, err
	}
	if len(clean) == 0 {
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
	item, err := data.item(id)
	if err != nil {
		return Item{}, err
	}
	if item.Finished() {
		return Item{}, ErrRevisionConflict
	}
	for _, linked := range clean {
		target, err := data.item(linked)
		if err != nil || !item.canResolve(*target) {
			return Item{}, errors.New("linked task is unavailable for this contact and project")
		}
	}
	merged, err := NormalizeResolves(append(item.Resolves.Slice(), clean...), id)
	if err != nil {
		return Item{}, err
	}
	previous := *item
	item.Resolves = itemIDsFromSlice(merged)
	if sameItem(previous, *item) {
		return previous, nil
	}
	committed, _, err := s.commitItemDelta(data, previous, item, TaskRecord{Kind: RecordEdited, Status: item.Status})
	return committed, err
}

func (item Item) canResolve(target Item) bool {
	owner, ok := item.HasDeskOwner()
	other, hasOther := target.HasDeskOwner()
	return ok && hasOther && owner == other && item.Project != (protocol.ProjectID{}) &&
		item.Project == target.Project && item.Node == target.Node && target.ID < item.ID &&
		!target.Finished() && target.PendingStart == ""
}

// AttachOrchestration binds optional batch synthesis metadata and/or an
// independent peer reviewer role to an existing board item.
func (s *Store) AttachOrchestration(id uint64, batchID, batchGoal, reviewerRole string, scopes ...BatchScope) (Item, error) {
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
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return Item{}, err
	}
	item, err := data.item(id)
	if err != nil {
		return Item{}, err
	}
	if len(scopes) > 1 || len(scopes) == 1 && item.BatchScope() != scopes[0] {
		return Item{}, ErrRevisionConflict
	}
	if cleanBatch != "" && cleanBatch != item.BatchID {
		count := 0
		for _, other := range data.Items {
			if other.BatchID == cleanBatch && other.BatchScope() == item.BatchScope() && other.ID != id {
				count++
			}
		}
		if count >= MaxBatchItems {
			return Item{}, fmt.Errorf("batch %q already reached the maximum of %d parallel tasks", cleanBatch, MaxBatchItems)
		}
	}
	previous := *item
	if cleanBatch != "" && item.BatchID != cleanBatch {
		item.BatchID = cleanBatch
		item.BatchSynthesized = false
	}
	if cleanGoal != "" {
		item.BatchGoal = cleanGoal
	}
	if cleanReviewer != "" {
		item.ReviewerRole = cleanReviewer
	}
	if sameItem(previous, *item) {
		return previous, nil
	}
	committed, _, err := s.commitItemDelta(data, previous, item, TaskRecord{Kind: RecordEdited, Status: item.Status})
	return committed, err
}

func (item *Item) detachBatch() {
	item.BatchID, item.BatchGoal, item.BatchSynthesized = "", "", false
}

// The original batch has already reported. A new execution belongs to the
// same card and keeps its reviewer, but must not reopen its siblings.
func (item *Item) leaveCompletedBatch() {
	item.detachBatch()
	if item.PeerReviewedVersion != 0 && item.DeliverySequence() <= item.PeerReviewedVersion {
		// A turn can finish without a formal submission. Its peer review must
		// have a fresh wake key even on that path.
		item.DeliveryVersion = item.PeerReviewedVersion + 1
	}
}

// RecoverReopenedBatchItem repairs a pending review saved before reopened
// cards were detached from completed batches on write.
func (s *Store) RecoverReopenedBatchItem(id, revision uint64) (Item, error) {
	return s.update(id, revision, func(_ *storeData, item *Item) (TaskRecord, error) {
		if item.BatchSynthesized && item.PreReviewStatus == PreReviewPending && (item.Status == InReview || item.Status == InProgress) {
			item.leaveCompletedBatch()
		}
		return TaskRecord{Kind: RecordEdited, Status: item.Status}, nil
	})
}

// BatchScope identifies a coordinator and project. Legacy team-owned cards
// that predate SourceGroup use their team owner without rewriting the file.
type BatchScope struct {
	Group   string             `json:"group"`
	Project protocol.ProjectID `json:"project"`
}

func (item Item) BatchScope() BatchScope {
	group, _ := item.HasDeskOwner()
	return BatchScope{Group: group, Project: item.Project}
}

// ListBatchItems rejects ambiguous unscoped legacy lookups.
func (s *Store) ListBatchItems(batchID string, scopes ...BatchScope) ([]Item, error) {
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
	return data.batchItems(cleanBatch, scopes)
}

func (data *storeData) batchItems(cleanBatch string, scopes []BatchScope) ([]Item, error) {
	if len(scopes) > 1 {
		return nil, errors.New("expected one batch scope")
	}
	var out []Item
	for _, it := range data.Items {
		if it.BatchID != cleanBatch || len(scopes) == 1 && it.BatchScope() != scopes[0] {
			continue
		}
		if len(scopes) == 0 && len(out) > 0 && it.BatchScope() != out[0].BatchScope() {
			return nil, errors.New("batch scope is ambiguous")
		}
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b Item) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// ItemReadyForBatchBarrier reports whether a batch member has reached a state
// where coordinator synthesis can consume its outcome.
func ItemReadyForBatchBarrier(item Item) bool {
	if item.Status == InReview && item.AcceptanceStopped() {
		return true
	}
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
func (s *Store) BatchReadyForSynthesis(batchID string, scopes ...BatchScope) ([]Item, bool, error) {
	items, err := s.ListBatchItems(batchID, scopes...)
	if err != nil || len(items) == 0 {
		return items, false, err
	}
	charter, _, err := s.ReadProjectSettings(items[0].Project)
	if err != nil {
		return nil, false, err
	}
	hash := AcceptanceRuleHash(charter.AcceptanceCommands)
	allSynthesized := true
	for _, it := range items {
		if !it.BatchSynthesized {
			allSynthesized = false
		}
		if !ItemReadyForBatchBarrier(it) || !it.acceptanceReadyForBatch(hash) {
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
		} else if deliveryVersion != item.DeliverySequence() {
			return TaskRecord{}, ErrRevisionConflict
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
	items, err := s.ListBatchItems(batchID)
	if err != nil {
		return nil, InboxTransition{}, err
	}
	if len(items) == 0 {
		return nil, InboxTransition{}, errors.New("batch not found")
	}
	return s.CompleteScopedBatchSynthesisWithDelta(items[0].BatchScope(), batchID, items, summary, outcome, ownerAsk, sections)
}

// CompleteScopedBatchSynthesisWithDelta compares the complete authorized member
// snapshot under the profile lock and publishes the batch in a single write.
func (s *Store) CompleteScopedBatchSynthesisWithDelta(scope BatchScope, batchID string, expected []Item, summary, outcome, ownerAsk string, sections []TaskSection) ([]Item, InboxTransition, error) {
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
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, InboxTransition{}, err
	}
	items, err := data.batchItems(cleanBatch, []BatchScope{scope})
	if err != nil {
		return nil, InboxTransition{}, err
	}
	if len(items) == 0 || !slices.EqualFunc(items, expected, sameItem) || !slices.ContainsFunc(items, func(it Item) bool { return !it.BatchSynthesized }) {
		return nil, InboxTransition{}, ErrRevisionConflict
	}
	for _, it := range items {
		if !ItemReadyForBatchBarrier(it) || !it.acceptanceReadyForBatch(data.acceptanceHash(it)) {
			return nil, InboxTransition{}, ErrRevisionConflict
		}
	}
	var updated []Item
	var combined InboxTransition
	for pos, existing := range items {
		item, err := data.item(existing.ID)
		if err != nil {
			return nil, InboxTransition{}, err
		}
		if item.BatchSynthesized {
			updated = append(updated, *item)
			continue
		}
		previousStatus := item.Status
		item.BatchSynthesized = true
		item.PreReviewTurn = protocol.TurnID{}
		if !item.Finished() && item.Status != Failed && !item.AcceptanceStopped() {
			item.PreReviewStatus = PreReviewPassed
			if cleanSummary != "" {
				item.PreReviewNote = cleanSummary
			}
			if pos == 0 && len(normSections) > 0 {
				item.ReportSections = SectionsOf(normSections)
			}
			itemKind := item.ReviewOutcome(kind, ask)
			itemAsk := ask
			if (itemKind == OwnerActionMerge || itemKind == OwnerActionConfirm) && item.ManagedWorktree {
				// Preserve unmerged isolated-worktree commits for explicit owner merge.
				itemKind = OwnerActionMerge
				if item.ReviewCommit == "" {
					itemKind = OwnerActionReply
					itemAsk = cmp.Or(itemAsk, "No clean commit was recorded. Review the isolated worktree before continuing.")
				}
			}
			switch itemKind {
			case "done":
				item.Status = Done
				item.OwnerAsk = ""
				item.OwnerAction = ""
				item.FailureReason = ""
				item.NeedsInput = ""
				item.NeedsInputOptions = InputOptions{}
			case "failed":
				item.PreReviewStatus = PreReviewFailed
				item.Status = Failed
				item.FailureReason = cmp.Or(itemAsk, cleanSummary)
				item.OwnerAsk = ""
				item.OwnerAction = ""
				item.NeedsInput = ""
				item.NeedsInputOptions = InputOptions{}
			default:
				item.Status = InReview
				item.OwnerAction = itemKind
				item.OwnerAsk = itemAsk
				item.NeedsInput = ""
				item.NeedsInputOptions = InputOptions{}
			}
		}
		recKind := RecordEdited
		if item.Status == Done && previousStatus != Done {
			recKind = RecordAccepted
		} else if item.Status != previousStatus {
			recKind = RecordMoved
		}
		next, delta, err := data.applyItemDelta(existing, item, TaskRecord{Kind: recKind, PreviousStatus: previousStatus, Status: item.Status, Text: cleanSummary})
		if err != nil {
			return nil, InboxTransition{}, err
		}
		mergeInboxTransition(&combined, delta)
		updated = append(updated, next)
	}
	if err := s.save(data); err != nil {
		return nil, InboxTransition{}, err
	}
	return updated, combined, nil
}
