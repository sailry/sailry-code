package tasks

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// DefaultDigestMaxBytes caps prompt-formatted board digests at 8 KiB.
const DefaultDigestMaxBytes = 8192

// LaneCounts summarizes the number of project tasks in each board column.
type LaneCounts struct {
	Todo       int `json:"todo"`
	InProgress int `json:"in_progress"`
	InReview   int `json:"in_review"`
	Failed     int `json:"failed,omitempty"`
	Done       int `json:"done"`
}

// DigestTask is a compact summary of a board card surfaced in a project digest.
type DigestTask struct {
	ID              uint64             `json:"id"`
	Revision        uint64             `json:"revision"`
	WorkRevision    uint64             `json:"work_revision,omitempty"`
	DeliveryVersion uint64             `json:"delivery_version,omitempty"`
	Assignment      protocol.SessionID `json:"assignment,omitzero"`
	Branch          string             `json:"branch,omitempty"`
	ManagedWorktree bool               `json:"managed_worktree,omitempty"`
	Title           string             `json:"title"`
	Status          Status             `json:"status"`
	Owner           string             `json:"owner,omitempty"`
	SourceGroup     string             `json:"source_group,omitempty"`
	PreReviewStatus string             `json:"pre_review_status,omitempty"`
	OwnerAsk        string             `json:"owner_ask,omitempty"`
	OwnerAction     string             `json:"owner_action,omitempty"`
	FailureReason   string             `json:"failure_reason,omitempty"`
	Progress        string             `json:"progress,omitempty"`
	NeedsInput      string             `json:"needs_input,omitempty"`
	NeedsInputAt    int64              `json:"needs_input_at,omitempty"`
	Delivery        string             `json:"delivery,omitempty"`
	PendingDelivery string             `json:"pending_delivery,omitempty"`
	UpdatedAt       int64              `json:"updated_at,omitempty"`
}

// HasDeskOwner reports whether t belongs to a Group or Bot desk.
func (t DigestTask) HasDeskOwner() bool {
	if sg := strings.TrimSpace(t.SourceGroup); strings.HasPrefix(sg, "team:") {
		return true
	}
	owner := strings.TrimSpace(t.Owner)
	return strings.HasPrefix(owner, "team:") || strings.HasPrefix(owner, "role:")
}

func digestTask(item Item) DigestTask {
	return DigestTask{
		ID:              item.ID,
		Revision:        item.Revision,
		WorkRevision:    item.WorkRevision,
		DeliveryVersion: item.DeliveryVersion,
		Assignment:      item.Assignment,
		Branch:          item.Branch,
		ManagedWorktree: item.ManagedWorktree,
		Title:           item.Title,
		Status:          item.Status,
		Owner:           item.Owner,
		SourceGroup:     item.SourceGroup,
		PreReviewStatus: item.PreReviewStatus,
		OwnerAsk:        item.OwnerAsk,
		OwnerAction:     item.OwnerAction,
		FailureReason:   item.FailureReason,
		Progress:        item.Progress,
		NeedsInput:      item.NeedsInput,
		Delivery:        item.Delivery,
		PendingDelivery: item.PendingDelivery,
		UpdatedAt:       item.UpdatedAt,
	}
}

// ProjectDigest captures a project's board lane counts, current state shown to
// the lead, and change signals since the given record and inbox cursors.
type ProjectDigest struct {
	Node             protocol.NodeID    `json:"node,omitzero"`
	Project          protocol.ProjectID `json:"project"`
	SinceCursor      uint64             `json:"since_cursor"`
	RecordCursor     uint64             `json:"record_cursor"`
	SinceInboxCursor uint64             `json:"since_inbox_cursor,omitempty"`
	InboxCursor      uint64             `json:"inbox_cursor,omitempty"`
	Counts           LaneCounts         `json:"counts"`
	UnownedTodos     []DigestTask       `json:"unowned_todos,omitempty"`
	StaleProgress    []DigestTask       `json:"stale_in_progress,omitempty"`
	NeedsInput       []DigestTask       `json:"needs_input,omitempty"`
	FailedStarts     []DigestTask       `json:"failed_starts,omitempty"`
	Failed           []DigestTask       `json:"failed,omitempty"`
	InReview         []DigestTask       `json:"in_review,omitempty"`
	RecentRecords    []TaskRecord       `json:"recent_records,omitempty"`
	OpenInbox        []InboxItem        `json:"open_inbox,omitempty"`
	NewInbox         []InboxItem        `json:"new_inbox,omitempty"`
	HasChanges       bool               `json:"has_changes"`
}

// HasActionableSignals reports whether any heartbeat-actionable signal is
// present (unowned todos, stale in-progress items, needs_input items, or
// unresolved failed starts).
func (d ProjectDigest) HasActionableSignals() bool {
	return len(d.UnownedTodos) > 0 ||
		len(d.StaleProgress) > 0 ||
		len(d.NeedsInput) > 0 ||
		len(d.FailedStarts) > 0
}

// BuildProjectDigest computes the board digest for project (optionally scoped
// to node when non-zero) using record cursor sinceCursor and non-brief inbox
// cursor sinceInboxCursor. State fields (unowned todos, stale progress,
// in-review items, open inbox items) are populated for lead context without
// setting HasChanges; HasChanges is true only for new task records (including
// new needs-input or failed starts) after sinceCursor or non-brief inbox items
// with ID greater than sinceInboxCursor.
func (s *Store) BuildProjectDigest(node protocol.NodeID, project protocol.ProjectID, sinceCursor, sinceInboxCursor uint64, staleAfter time.Duration, now time.Time) (ProjectDigest, error) {
	if project == (protocol.ProjectID{}) {
		return ProjectDigest{}, errors.New("digest project is required")
	}
	if now.IsZero() {
		now = time.Now()
	}
	s.lock()
	defer s.unlock()
	data, err := s.loadReadOnly()
	if err != nil {
		return ProjectDigest{}, err
	}

	recordCursor := uint64(len(data.Records))
	inboxCursor := max(sinceInboxCursor, data.maxProjectInboxID(project))
	digest := ProjectDigest{
		Node:             node,
		Project:          project,
		SinceCursor:      sinceCursor,
		RecordCursor:     recordCursor,
		SinceInboxCursor: sinceInboxCursor,
		InboxCursor:      inboxCursor,
	}

	projectItemIDs := make(map[uint64]bool)
	projectItems := make([]Item, 0)
	for _, item := range data.Items {
		if item.Project != project {
			continue
		}
		if node != (protocol.NodeID{}) && item.Node != node {
			continue
		}
		projectItemIDs[item.ID] = true
		projectItems = append(projectItems, item)
	}

	failedStartItems := make(map[uint64]bool)
	needsInputAt := make(map[uint64]int64)
	for _, rec := range data.Records {
		if !projectItemIDs[rec.ItemID] {
			continue
		}
		switch rec.Kind {
		case RecordStartFailed:
			failedStartItems[rec.ItemID] = true
		case RecordStartIntent, RecordExecutionLinked:
			delete(failedStartItems, rec.ItemID)
		case RecordMoved:
			if rec.Owner == "self" {
				delete(failedStartItems, rec.ItemID)
			}
		case RecordNodeWork:
			if rec.Assignment != (protocol.SessionID{}) {
				delete(failedStartItems, rec.ItemID)
			}
			if rec.WorkState == protocol.ProjectTaskWorkNeedsInput && rec.At > 0 {
				needsInputAt[rec.ItemID] = rec.At
			}
		}
	}

	for _, item := range projectItems {
		summary := digestTask(item)
		if ts := needsInputAt[item.ID]; ts > 0 {
			summary.NeedsInputAt = ts
		} else if item.NeedsInput != "" {
			summary.NeedsInputAt = item.UpdatedAt
		}
		switch item.Status {
		case Todo:
			digest.Counts.Todo++
			if item.Owner == "" {
				digest.UnownedTodos = append(digest.UnownedTodos, summary)
			}
		case InProgress:
			digest.Counts.InProgress++
			if staleAfter > 0 {
				ts := item.UpdatedAt
				if ts == 0 {
					ts = item.CreatedAt
				}
				if ts > 0 && now.Sub(time.UnixMilli(ts)) > staleAfter {
					digest.StaleProgress = append(digest.StaleProgress, summary)
				}
			}
		case InReview:
			digest.Counts.InReview++
			digest.InReview = append(digest.InReview, summary)
		case Failed:
			digest.Counts.Failed++
			digest.Failed = append(digest.Failed, summary)
		case Done:
			digest.Counts.Done++
			if item.PendingDelivery != "" {
				digest.InReview = append(digest.InReview, summary)
			}
		}
		if item.NeedsInput != "" && item.Status != Done && item.Status != Cancelled && item.Status != InReview {
			digest.NeedsInput = append(digest.NeedsInput, summary)
		}
		if failedStartItems[item.ID] && (item.Status == Todo || item.Status == InProgress) &&
			item.Assignment == (protocol.SessionID{}) && item.PendingStart == "" {
			digest.FailedStarts = append(digest.FailedStarts, summary)
		}
	}

	start := min(sinceCursor, recordCursor)
	for _, rec := range data.Records[start:] {
		if projectItemIDs[rec.ItemID] {
			digest.RecentRecords = append(digest.RecentRecords, rec)
		}
	}

	for _, it := range data.Inbox {
		if it.Project != project {
			continue
		}
		if it.State == InboxOpen {
			digest.OpenInbox = append(digest.OpenInbox, cloneInboxItem(it))
		}
		if it.Kind != InboxBrief && it.State == InboxOpen && it.ID > sinceInboxCursor {
			digest.NewInbox = append(digest.NewInbox, cloneInboxItem(it))
		}
	}
	sortInboxItems(digest.OpenInbox)
	sortInboxItems(digest.NewInbox)

	// Open inbox items, items in review, unowned todos, and stale in-progress
	// items are state only; only new records (including new needs-input or
	// failed starts) after sinceCursor or new non-brief inbox items after
	// sinceInboxCursor set HasChanges.
	digest.HasChanges = len(digest.RecentRecords) > 0 || len(digest.NewInbox) > 0

	return digest, nil
}

// FormatForPrompt renders a concise, UTF-8-safe text summary of the digest
// capped at maxBytes (defaulting to and never exceeding 8 KiB).
func (d ProjectDigest) FormatForPrompt(maxBytes int) string {
	if maxBytes <= 0 || maxBytes > DefaultDigestMaxBytes {
		maxBytes = DefaultDigestMaxBytes
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Board: todo=%d in_progress=%d in_review=%d done=%d",
		d.Counts.Todo, d.Counts.InProgress, d.Counts.InReview, d.Counts.Done)
	if d.Counts.Failed > 0 {
		fmt.Fprintf(&b, " failed=%d", d.Counts.Failed)
	}

	if len(d.NeedsInput) > 0 {
		b.WriteString("\nNeeds input:")
		for _, t := range d.NeedsInput {
			fmt.Fprintf(&b, "\n- #%d %s: %s", t.ID, sanitizeSingleLine(t.Title), TruncateUTF8Bytes(sanitizeSingleLine(t.NeedsInput), 200))
		}
	}
	if len(d.FailedStarts) > 0 {
		b.WriteString("\nFailed starts:")
		for _, t := range d.FailedStarts {
			if t.Owner != "" {
				fmt.Fprintf(&b, "\n- #%d %s (owner=%s)", t.ID, sanitizeSingleLine(t.Title), t.Owner)
			} else {
				fmt.Fprintf(&b, "\n- #%d %s", t.ID, sanitizeSingleLine(t.Title))
			}
		}
	}
	if len(d.Failed) > 0 {
		b.WriteString("\nAbnormal / failed:")
		for _, t := range d.Failed {
			reason := TruncateUTF8Bytes(sanitizeSingleLine(t.FailureReason), 200)
			if reason != "" {
				fmt.Fprintf(&b, "\n- #%d %s — %s", t.ID, sanitizeSingleLine(t.Title), reason)
			} else {
				fmt.Fprintf(&b, "\n- #%d %s", t.ID, sanitizeSingleLine(t.Title))
			}
		}
	}
	if len(d.InReview) > 0 {
		b.WriteString("\nIn review:")
		for _, t := range d.InReview {
			detail := t.Delivery
			if t.Status == Done && t.PendingDelivery != "" {
				detail = t.PendingDelivery
			}
			branchTag := ""
			if t.ManagedWorktree && t.Branch != "" {
				branchTag = fmt.Sprintf(" [branch %s, awaiting merge]", sanitizeSingleLine(t.Branch))
			}
			if clean := TruncateUTF8Bytes(sanitizeSingleLine(detail), 200); clean != "" {
				fmt.Fprintf(&b, "\n- #%d %s%s — %s", t.ID, sanitizeSingleLine(t.Title), branchTag, clean)
			} else {
				fmt.Fprintf(&b, "\n- #%d %s%s", t.ID, sanitizeSingleLine(t.Title), branchTag)
			}
		}
	}
	if len(d.StaleProgress) > 0 {
		b.WriteString("\nStale in progress:")
		for _, t := range d.StaleProgress {
			if t.Owner != "" {
				fmt.Fprintf(&b, "\n- #%d %s (owner=%s)", t.ID, sanitizeSingleLine(t.Title), t.Owner)
			} else {
				fmt.Fprintf(&b, "\n- #%d %s", t.ID, sanitizeSingleLine(t.Title))
			}
		}
	}
	if len(d.UnownedTodos) > 0 {
		b.WriteString("\nUnowned todos:")
		for _, t := range d.UnownedTodos {
			fmt.Fprintf(&b, "\n- #%d %s", t.ID, sanitizeSingleLine(t.Title))
		}
	}
	if len(d.OpenInbox) > 0 {
		b.WriteString("\nOpen inbox:")
		for _, it := range d.OpenInbox {
			fmt.Fprintf(&b, "\n- [%s] #%d %s", it.Kind, it.ID, it.PromptTitle(sanitizeSingleLine(it.Title)))
		}
	}
	if len(d.RecentRecords) > 0 {
		fmt.Fprintf(&b, "\nRecent activity (%d):", len(d.RecentRecords))
		for _, rec := range d.RecentRecords {
			text := TruncateUTF8Bytes(sanitizeSingleLine(rec.Text), 160)
			switch {
			case rec.Status != "" && text != "":
				fmt.Fprintf(&b, "\n- #%d %s (%s): %s", rec.ItemID, rec.Kind, rec.Status, text)
			case rec.Status != "":
				fmt.Fprintf(&b, "\n- #%d %s (%s)", rec.ItemID, rec.Kind, rec.Status)
			case text != "":
				fmt.Fprintf(&b, "\n- #%d %s: %s", rec.ItemID, rec.Kind, text)
			default:
				fmt.Fprintf(&b, "\n- #%d %s", rec.ItemID, rec.Kind)
			}
		}
	}

	out := b.String()
	if len(out) <= maxBytes {
		return out
	}
	const suffix = "\n... (truncated)"
	if maxBytes <= len(suffix) {
		return TruncateUTF8Bytes(out, maxBytes)
	}
	prefix := TruncateUTF8Bytes(out, maxBytes-len(suffix))
	return prefix + suffix
}
