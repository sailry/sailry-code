package desktop

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// boardView caches the latest CommandCenterState from a profile's tasks.Store
// and refreshes automatically whenever the store file version changes.
type boardView struct {
	mu      sync.Mutex
	store   *service.Store
	version service.BoardFileVersion
	loaded  bool
	state   service.CommandCenterState
}

func newBoardView(store *service.Store) *boardView {
	return &boardView{store: store}
}

func (b *boardView) snapshot() service.CommandCenterState {
	if b == nil || b.store == nil {
		return service.CommandCenterState{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	ver := b.store.BoardFileVersion()
	if b.loaded && ver == b.version {
		return b.state
	}
	st, err := b.store.ReadCommandCenterState(time.Now())
	if err != nil {
		return b.state
	}
	b.version = ver
	b.state = st
	b.loaded = true
	return b.state
}

func (b *boardView) item(id uint64) (service.Item, bool) {
	if b == nil || b.store == nil || id == 0 {
		return service.Item{}, false
	}
	st := b.snapshot()
	for _, it := range st.Items {
		if it.ID == id {
			return it, true
		}
	}
	return service.Item{}, false
}

func (b *boardView) itemByWorkID(workID string) (service.Item, bool) {
	if b == nil || b.store == nil || strings.TrimSpace(workID) == "" {
		return service.Item{}, false
	}
	st := b.snapshot()
	for _, it := range st.Items {
		if it.WorkID != (protocol.RequestID{}) && strings.EqualFold(it.WorkID.String(), workID) {
			return it, true
		}
	}
	return service.Item{}, false
}

func (b *boardView) itemsForSession(session protocol.SessionID) []service.Item {
	if session == (protocol.SessionID{}) {
		return nil
	}
	st := b.snapshot()
	var out []service.Item
	for _, it := range st.Items {
		if it.Session == session || it.Assignment == session {
			out = append(out, it)
		}
	}
	return out
}

func itemContactKey(item service.Item, leadByProj map[protocol.ProjectID]string) string {
	if key := service.NormalizeContactKey(item.SourceGroup); key != "" {
		return key
	}
	if key := service.NormalizeContactKey(item.ContactExecutor()); key != "" {
		return key
	}
	return service.NormalizeContactKey(leadByProj[item.Project])
}

func (b *boardView) contactTasks(contactKey string) (waiting, abnormal, running, recentDone []service.Item) {
	st := b.snapshot()
	leadByProj := make(map[protocol.ProjectID]string, len(st.Charters))
	for _, ch := range st.Charters {
		if strings.TrimSpace(ch.Lead) != "" {
			leadByProj[ch.Project] = ch.Lead
		}
	}
	target := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	for _, it := range st.Items {
		if itemContactKey(it, leadByProj) != target {
			continue
		}
		switch {
		case it.NeedsOwnerAction():
			waiting = append(waiting, it)
		case it.Status == service.Failed:
			abnormal = append(abnormal, it)
		case it.Status == service.InProgress || it.Status == service.Todo:
			running = append(running, it)
		case it.Status == service.Done:
			recentDone = append(recentDone, it)
		}
	}
	sortRecent := func(list []service.Item) {
		slices.SortFunc(list, func(a, b service.Item) int {
			if c := cmp.Compare(b.UpdatedAt, a.UpdatedAt); c != 0 {
				return c
			}
			return cmp.Compare(b.ID, a.ID)
		})
	}
	sortRecent(waiting)
	sortRecent(abnormal)
	sortRecent(running)
	sortRecent(recentDone)
	if len(recentDone) > 6 {
		recentDone = recentDone[:6]
	}
	return waiting, abnormal, running, recentDone
}

func (b *boardView) contactWaitingCount(node protocol.NodeID, contactKey string) int {
	st := b.snapshot()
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
	counts := service.ComputeContactWaitingCounts(node, st.Items, st.Charters, nil, openInbox, openTriage)
	target := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	return counts[target]
}

func (b *boardView) contactCharters(contactKey string) []service.Charter {
	st := b.snapshot()
	target := cmp.Or(service.NormalizeContactKey(contactKey), contactKey)
	var out []service.Charter
	for _, ch := range st.Charters {
		if service.NormalizeContactKey(ch.Lead) == target {
			out = append(out, ch)
		}
	}
	return out
}

func (b *boardView) projectEngineeringSources(project protocol.ProjectID) []service.ProjectSource {
	st := b.snapshot()
	var out []service.ProjectSource
	for _, src := range st.Sources {
		if src.Project == project && src.Kind.Polled() {
			out = append(out, src)
		}
	}
	return out
}
