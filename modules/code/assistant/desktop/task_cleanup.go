package desktop

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// reportRetention is how long the Records cleanup keeps reports.
const reportRetention = 30 * 24 * time.Hour

// cancelTask ends an unfinished task: the Node stops its run, closes what it
// waited on and marks it cancelled.
func (p *workbench) cancelTask(c *ui.Context, item service.Item) {
	if !p.projection.CanWrite || item.Finished() {
		return
	}
	tasks := taskUIOf(c)
	doneMsg := i18n.T(c, "assistant_task_cancelled")
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.Item](services, ctx, "card_cancel", protocol.ProjectID{},
				map[string]any{"item": item.ID, "revision": item.Revision})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		if _, err := store.Move(item.ID, item.Revision, service.Cancelled); err != nil {
			return err
		}
		_, err := store.DismissOpenInboxForItem(item.ID)
		return err
	}, func(err error) { tasks.finish(err, doneMsg) })
}

func (p *workbench) deleteTaskRecords(c *ui.Context, items []service.Item) {
	if !p.projection.CanWrite {
		return
	}
	var ids []uint64
	for _, it := range items {
		if !it.Finished() {
			continue
		}
		ids = append(ids, it.ID)
	}
	if len(ids) == 0 {
		return
	}
	p.runRecordCleanup(c, "card_delete", map[string]any{"ids": ids}, func(store *service.Store) (int, error) {
		items, _, err := store.DeleteFinishedItems(ids)
		return len(items), err
	})
}

// pruneReports removes the reports older than reportRetention.
func (p *workbench) pruneReports(c *ui.Context) {
	if !p.projection.CanWrite {
		return
	}
	cutoff := time.Now().Add(-reportRetention).UnixMilli()
	p.runRecordCleanup(c, "report_prune", map[string]any{"before": cutoff}, func(store *service.Store) (int, error) {
		return store.DeleteReportsBefore(cutoff)
	})
}

func (p *workbench) runRecordCleanup(c *ui.Context, action string, input any, local func(*service.Store) (int, error)) {
	tasks := taskUIOf(c)
	deletedMsg := i18n.T(c, "assistant_records_deleted")
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var count int
	p.runAfter(func() error {
		if useNode {
			result, err := callNodeBoard[struct {
				Deleted int `json:"deleted"`
			}](services, ctx, action, protocol.ProjectID{}, input)
			count = result.Deleted
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		var err error
		count, err = local(store)
		return err
	}, func(err error) {
		if err != nil || count > 0 {
			tasks.finish(err, deletedMsg)
		}
		if err == nil && p.loaded {
			p.closeDeletedRecordTabs()
		}
	})
}

// runAfter has read the current board. A failed deletion or refresh leaves
// its detail tabs available to the owner.
func (p *workbench) closeDeletedRecordTabs() {
	if p.services.ClosePanelTab == nil {
		return
	}
	for key := range p.recordTabs {
		pos := strings.LastIndexByte(key, '/')
		if pos < 0 {
			continue
		}
		id, err := strconv.ParseUint(key[pos+1:], 10, 64)
		if err != nil {
			continue
		}
		var exists bool
		switch key[:pos] {
		case "task", "internal/prereview", "internal/rework":
			_, exists = p.findItem(p.services.Node, id)
		case "approval/inbox":
			exists = slices.ContainsFunc(p.inbox, func(it service.InboxItem) bool { return it.ID == id })
		case "report":
			exists = slices.ContainsFunc(p.reports, func(it service.Report) bool { return it.ID == id })
		default:
			continue
		}
		if !exists {
			p.services.ClosePanelTab(recordPanelKind, key)
		}
	}
}

// recordCleanupSets gathers what the Records cleanup can remove.
func (p *workbench) recordCleanupSets() (finished []service.Item, handled []service.InboxItem, oldReports int) {
	for _, it := range p.items {
		if it.Node == p.services.Node && it.Finished() {
			finished = append(finished, it)
		}
	}
	for _, it := range p.inbox {
		if it.Kind == service.InboxApproval && it.State != service.InboxOpen {
			handled = append(handled, it)
		}
	}
	cutoff := time.Now().Add(-reportRetention).UnixMilli()
	for _, r := range p.reports {
		if r.At < cutoff {
			oldReports++
		}
	}
	return finished, handled, oldReports
}
