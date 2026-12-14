package desktop

import (
	"cmp"
	"slices"
	"strings"

	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The board owns one index per snapshot. Sidebar rows need only counts, so
// keep positions here and materialize cards only for a visible contact.
type contactTaskIndex struct {
	groups map[string]*contactTaskGroup
	node   protocol.NodeID
	counts map[string]int
}

type contactTaskGroup struct {
	waiting, abnormal, running, done []int
	rows                             contactTaskRows
}

type contactTaskRows struct {
	all, waiting, abnormal, running, done []service.Item
}

func indexContactTasks(st service.CommandCenterState) map[string]*contactTaskGroup {
	leadByProj := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, ch := range st.Charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	blockedItems := make(map[uint64]bool)
	for _, inb := range st.Inbox {
		if inb.State == service.InboxOpen && inb.Item != 0 &&
			(inb.Kind == service.InboxBlocked || inb.Kind == service.InboxDecision || inb.Kind == service.InboxApproval) {
			blockedItems[inb.Item] = true
		}
	}

	groups := make(map[string]*contactTaskGroup)
	for i := range st.Items {
		it := &st.Items[i]
		key := itemContactKey(*it, leadByProj)
		g := groups[key]
		if g == nil {
			g = &contactTaskGroup{}
			groups[key] = g
		}
		switch {
		case it.Finished():
			// Closed tasks remain in history without contributing to active counts.
			g.done = append(g.done, i)
		case it.NeedsOwnerAction() || blockedItems[it.ID]:
			g.waiting = append(g.waiting, i)
		case it.Status == service.Failed:
			g.abnormal = append(g.abnormal, i)
		case it.Status == service.InProgress || it.Status == service.Todo || it.Status == service.InReview:
			g.running = append(g.running, i)
		}
	}
	return groups
}

func (b *boardView) contactGroupLocked(key string) *contactTaskGroup {
	if b.contacts.groups == nil {
		b.contacts.groups = indexContactTasks(b.state)
	}
	return b.contacts.groups[key]
}

// Rows are immutable once published. Keep a single backing array in display
// order so the inspector can show the full list without concatenating it.
func (b *boardView) contactTasks(contactKey string) contactTaskRows {
	if b == nil {
		return contactTaskRows{}
	}
	b.snapshot()
	b.mu.Lock()
	defer b.mu.Unlock()
	g := b.contactGroupLocked(cmp.Or(service.NormalizeContactKey(contactKey), contactKey))
	if g == nil {
		return contactTaskRows{}
	}
	if g.rows.all != nil {
		return g.rows
	}
	items := b.state.Items
	rows := contactTaskRows{all: make([]service.Item, 0, len(g.waiting)+len(g.abnormal)+len(g.running)+min(5, len(g.done)))}
	add := func(indices []int, limit int) []service.Item {
		slices.SortFunc(indices, func(i, j int) int {
			if n := cmp.Compare(items[j].UpdatedAt, items[i].UpdatedAt); n != 0 {
				return n
			}
			return cmp.Compare(items[j].ID, items[i].ID)
		})
		start := len(rows.all)
		for _, i := range indices[:min(limit, len(indices))] {
			rows.all = append(rows.all, items[i])
		}
		end := len(rows.all)
		return rows.all[start:end:end]
	}
	rows.waiting = add(g.waiting, len(g.waiting))
	rows.abnormal = add(g.abnormal, len(g.abnormal))
	rows.running = add(g.running, len(g.running))
	rows.done = add(g.done, 5)
	g.rows = rows
	return rows
}

// The deduplicated inbox count is node-specific. Keep only the last node
// so switching workspaces cannot accumulate old node maps.
func (b *boardView) contactCounts(node protocol.NodeID, contactKey string) (waiting, abnormal, running int) {
	if b == nil {
		return 0, 0, 0
	}
	b.snapshot()
	b.mu.Lock()
	defer b.mu.Unlock()
	key := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	if b.contacts.counts == nil || b.contacts.node != node {
		b.contacts.node = node
		b.contacts.counts = waitingCounts(node, b.state)
	}
	waiting = b.contacts.counts[key]
	if g := b.contactGroupLocked(key); g != nil {
		if waiting == 0 {
			waiting = len(g.waiting)
		}
		abnormal, running = len(g.abnormal), len(g.running)
	}
	return
}

func waitingCounts(node protocol.NodeID, st service.CommandCenterState) map[string]int {
	var openInbox []service.InboxItem
	for _, inb := range st.Inbox {
		if inb.State == service.InboxOpen {
			openInbox = append(openInbox, inb)
		}
	}
	awaitingSummary := make(map[protocol.ProjectID]bool, len(st.Charters))
	for _, ch := range st.Charters {
		if ch.FeedbackSummaryAt > 0 && strings.TrimSpace(ch.Lead) != "" {
			awaitingSummary[ch.Project] = true
		}
	}
	var openTriage []service.TriageItem
	for _, tr := range st.TriageItems {
		if tr.Status == service.TriageOpen && awaitingSummary[tr.Project] {
			openTriage = append(openTriage, tr)
		}
	}
	return service.ComputeContactWaitingCounts(node, st.Items, st.Charters, nil, openInbox, openTriage)
}
