package tasks

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type AcceptanceResult struct {
	State           string `json:"state"`
	Commit          string `json:"commit,omitempty"`
	Detail          string `json:"detail,omitempty"`
	DeliveryVersion uint64 `json:"delivery_version"`
	RuleHash        string `json:"rule_hash"`
}

func normalizeCommands(s string) string {
	return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
}

func AcceptanceRuleHash(commands string) string {
	commands = normalizeCommands(commands)
	if commands == "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(commands)))
}

// AcceptanceArgv parses one explicit executable per line. Quotes group
// arguments, with no shell expansion or interpretation of backslashes.
func AcceptanceArgv(commands string) ([][]string, error) {
	if len(commands) > 4096 {
		return nil, errors.New("delivery checks exceed 4096 bytes")
	}
	var result [][]string
	for _, line := range strings.Split(normalizeCommands(commands), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var argv []string
		var word strings.Builder
		var quote rune
		active := false
		flush := func() {
			if active {
				argv = append(argv, word.String())
				word.Reset()
				active = false
			}
		}
		for _, r := range line {
			switch {
			case unicode.IsControl(r) && r != '\t':
				return nil, errors.New("invalid character in delivery check")
			case quote != 0:
				if quote == r {
					quote = 0
				} else {
					word.WriteRune(r)
				}
			case r == '"' || r == '\'':
				quote = r
				active = true
			case unicode.IsSpace(r):
				flush()
			case strings.ContainsRune("|&;<>$\x60", r):
				return nil, errors.New("use one delivery check per line without shell operators")
			default:
				word.WriteRune(r)
				active = true
			}
		}
		flush()
		if quote != 0 || len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
			return nil, errors.New("invalid delivery check or unclosed quote")
		}
		result = append(result, argv)
		if len(result) > 8 {
			return nil, errors.New("use at most eight delivery checks")
		}
	}
	return result, nil
}

func (item Item) AcceptancePassed(hash string) bool {
	// A project without checks can still be accepted by its owner. It never
	// supplies the positive proof required for an unattended merge.
	return (hash == "" && item.Acceptance.State != "running") || item.HasDeliveryProof(hash)
}

func (item Item) HasDeliveryProof(hash string) bool {
	a := item.Acceptance
	return hash != "" && a.State == "passed" && a.Commit != "" && (!item.ManagedWorktree || a.Commit == item.ReviewCommit) && a.RuleHash == hash && a.DeliveryVersion == item.DeliveryVersion
}

func (item Item) NeedsDeliveryCheck(hash string) bool {
	return item.Status == InReview && !item.AcceptancePassed(hash)
}

func (item Item) PendingDeliveryCheck() bool {
	return (item.Status == InReview || item.Status == InProgress && item.PreReviewStatus == PreReviewPending) &&
		(item.Acceptance.State == "pending" || item.Acceptance.State == "running")
}

func (item Item) AcceptanceStopped() bool {
	return item.Acceptance.State == "failed" || item.Acceptance.State == "blocked"
}

func (data *storeData) acceptanceHash(item Item) string {
	if idx := data.charterIndex(item.Project); idx >= 0 {
		return AcceptanceRuleHash(data.Charters[idx].AcceptanceCommands)
	}
	return ""
}

// Reserve the obligation in the same transaction as the delivery. In
// particular, a self-owned task has no pre-review wake to recover it.
func (data *storeData) resetDeliveryCheck(item *Item) {
	item.Acceptance = AcceptanceResult{}
	if item.Status == InReview && item.Delivery != "" {
		if hash := data.acceptanceHash(*item); hash != "" {
			item.Acceptance = AcceptanceResult{State: "pending", RuleHash: hash, DeliveryVersion: item.DeliveryVersion}
		}
	}
}

var ErrAcceptanceRequired = errors.New("run the project delivery checks for this delivery before accepting")

// AcceptanceCurrent is checked before each executable. A cancelled,
// superseded or edited delivery cannot start another command.
func (s *Store) AcceptanceCurrent(running Item) bool {
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return false
	}
	item, err := data.item(running.ID)
	return err == nil && item.Revision == running.Revision && item.Status == running.Status &&
		item.Acceptance == running.Acceptance && item.Acceptance.State == "running" &&
		item.Acceptance.RuleHash == data.acceptanceHash(*item)
}

func (item *Item) awaitManualAcceptance() {
	item.Status = InReview
	item.PreReviewTurn = protocol.TurnID{}
	item.PreReviewStatus = PreReviewFailed
	item.OwnerAsk = ""
	item.OwnerAction = OwnerActionConfirm
	if item.ManagedWorktree {
		item.OwnerAction = OwnerActionMerge
	}
}

// InvalidateAcceptance records a failed checkout revalidation without
// discarding the previously checked commit or replacing a newer result.
func (s *Store) InvalidateAcceptance(ctx context.Context, before Item) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(ctx, before.ID, before.Revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if item.Acceptance != before.Acceptance || item.Acceptance.State != "passed" || data.WorktreeMerges[item.ID].Pending() ||
			(item.Status != InReview && !(item.Status == InProgress && item.PreReviewStatus == PreReviewPending)) {
			return TaskRecord{}, ErrRevisionConflict
		}
		item.Acceptance.State = "blocked"
		item.Acceptance.Detail = "The delivery or project checks changed. Run the checks again."
		if item.PreReviewStatus == PreReviewPending {
			// The reviewer already consumed this delivery's wake. Rechecking
			// must not enqueue a duplicate turn or wait for one that has ended.
			item.awaitManualAcceptance()
		}
		return TaskRecord{Kind: RecordEdited, Status: item.Status, Text: item.Acceptance.Detail}, nil
	})
}

// StartAcceptance reserves this delivery without holding a store lock while
// commands run. A retry can resume review, never the executor.
func (s *Store) StartAcceptance(ctx context.Context, before Item, hash string) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(ctx, before.ID, before.Revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		if hash == "" || hash != data.acceptanceHash(*item) || item.PreReviewTurn != (protocol.TurnID{}) || (item.Status != InReview && !(item.Status == InProgress && item.PreReviewStatus == PreReviewPending)) || data.WorktreeMerges[item.ID].Pending() {
			return TaskRecord{}, ErrRevisionConflict
		}
		if item.AcceptanceStopped() && item.PreReviewStatus == PreReviewFailed && item.OwnerAction == OwnerActionReply && item.OwnerAsk == item.Acceptance.Detail {
			if item.BatchSynthesized {
				// Rechecking does not submit a new delivery or undo peer review.
				item.detachBatch()
			}
			item.OwnerAction = ""
			item.OwnerAsk = ""
			item.PreReviewStatus = ""
			if _, ok := item.HasDeskOwner(); ok {
				item.PreReviewStatus = PreReviewPending
			}
		}
		// A turn can reach review without a formal submission. Freeze its
		// fallback sequence before a check or peer review changes the revision.
		item.DeliveryVersion = item.DeliverySequence()
		item.Acceptance = AcceptanceResult{State: "running", RuleHash: hash, DeliveryVersion: item.DeliveryVersion}
		return TaskRecord{Kind: RecordEdited, Status: item.Status}, nil
	})
}

func (s *Store) FinishAcceptance(ctx context.Context, before Item, result AcceptanceResult) (Item, InboxTransition, error) {
	return s.updateScopedWithDelta(ctx, before.ID, before.Revision, nil, func(data *storeData, item *Item) (TaskRecord, error) {
		active := item.Acceptance.State == "running" || (item.Acceptance.State == "pending" && result.State == "blocked")
		if !active || result.RuleHash != item.Acceptance.RuleHash || result.DeliveryVersion != item.DeliveryVersion ||
			(result.State != "passed" && result.State != "blocked" && result.State != "failed") {
			return TaskRecord{}, ErrRevisionConflict
		}
		hash := data.acceptanceHash(*item)
		if result.RuleHash != hash {
			result.State = "blocked"
			result.Detail = "Delivery checks changed. Review the project settings."
		}
		item.Acceptance = result
		if item.AcceptanceStopped() {
			item.Status = InReview
			if item.PreReviewStatus == PreReviewPending || item.OwnerAction == "" {
				if hash == "" {
					// There are no checks left to retry. Only the owner may proceed.
					item.awaitManualAcceptance()
				} else {
					item.PreReviewStatus = PreReviewFailed
					item.OwnerAction = OwnerActionReply
					item.OwnerAsk = result.Detail
				}
			}
		} else if !item.AcceptancePassed(result.RuleHash) {
			return TaskRecord{}, ErrAcceptanceRequired
		}
		return TaskRecord{Kind: RecordEdited, Status: item.Status, Text: result.Detail}, nil
	})
}

func (item Item) acceptanceReadyForBatch(hash string) bool {
	return item.Finished() || item.Status == Failed || item.AcceptanceStopped() || item.AcceptancePassed(hash)
}
