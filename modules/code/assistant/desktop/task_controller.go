package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *workbench) useNodeBoard() bool {
	return p.data.connected && p.services.Prepare != nil && p.services.Execute != nil && p.services.Node != (protocol.NodeID{})
}

func callNodeBoard[T any](services view.Services, ctx context.Context, action string, project protocol.ProjectID, payload any) (T, error) {
	var zero T
	if services.Prepare == nil || services.Execute == nil {
		return zero, errors.New("assistant workspace unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var input json.RawMessage
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return zero, err
		}
		input = raw
	} else {
		input = json.RawMessage(`{}`)
	}
	out, err := services.Execute(ctx, services.Prepare(protocol.Command{
		Kind: protocol.CallNativeModule,
		Data: &protocol.NativeModuleCall{
			Module:    "assistant",
			Scope:     protocol.NativeModuleScopeProfile,
			ProjectID: project,
			Action:    action,
			ReadOnly:  service.ReadOnlyAction(action),
			Input:     input,
		},
	}))
	if err != nil {
		return zero, err
	}
	var res protocol.NativeModuleResult
	switch v := out.Data.(type) {
	case *protocol.NativeModuleResult:
		if v != nil {
			res = *v
		}
	case protocol.NativeModuleResult:
		res = v
	default:
		return zero, errors.New("unexpected assistant board response")
	}
	var value T
	if err := json.Unmarshal(res.Output, &value); err != nil {
		return zero, err
	}
	return value, nil
}

type boardSnapshot struct {
	Proposals []deskProposal
	service.CommandCenterState
	HistoryBots map[string]service.HistoricalBotIdentity
}

func readBoard(services view.Services, store *service.Store, ctx context.Context, useNode bool) (boardSnapshot, error) {
	if useNode {
		if ctx == nil {
			ctx = context.Background()
		}
		document, err := service.ReadBoardDocument(ctx, func(cursor service.BoardCursor) (json.RawMessage, error) {
			return callNodeBoard[json.RawMessage](services, ctx, "command_center_list", protocol.ProjectID{}, cursor)
		})
		if err != nil {
			return boardSnapshot{}, err
		}
		var res struct {
			Bots               []service.Bot                            `json:"bots"`
			Proposals          []deskProposal                           `json:"proposals"`
			HistoryBots        map[string]service.HistoricalBotIdentity `json:"history_bots"`
			Items              []service.Item                           `json:"items"`
			Bindings           []service.Binding                        `json:"bindings,omitempty"`
			Groups             []service.Group                          `json:"groups"`
			Charters           []service.Charter                        `json:"charters"`
			Reports            []service.Report                         `json:"reports"`
			Inbox              []service.InboxItem                      `json:"inbox"`
			WakeUsage          map[protocol.ProjectID]int               `json:"wake_usage,omitempty"`
			Minutes            []service.MeetingMinutes                 `json:"minutes,omitempty"`
			Sources            []service.ProjectSource                  `json:"sources,omitempty"`
			Triage             []service.TriageItem                     `json:"triage,omitempty"`
			ContactPermissions map[string]protocol.Permission           `json:"contact_permissions,omitempty"`
		}
		if err := json.Unmarshal(document, &res); err != nil {
			return boardSnapshot{}, err
		}
		bindings := res.Bindings
		if len(bindings) == 0 && store != nil {
			_, bindings, _, _ = store.ReadWithGroups()
		}
		return boardSnapshot{
			HistoryBots: res.HistoryBots, Proposals: res.Proposals,
			CommandCenterState: service.CommandCenterState{
				Bots:               res.Bots,
				Items:              res.Items,
				Bindings:           bindings,
				Groups:             res.Groups,
				Charters:           res.Charters,
				Reports:            res.Reports,
				Inbox:              res.Inbox,
				WakeUsage:          res.WakeUsage,
				Minutes:            res.Minutes,
				Sources:            res.Sources,
				TriageItems:        res.Triage,
				ContactPermissions: res.ContactPermissions,
			},
		}, nil
	}
	if store == nil {
		return boardSnapshot{}, errors.New("assistant workspace unavailable")
	}
	state, err := store.ReadCommandCenterState(time.Now())
	if err != nil {
		return boardSnapshot{}, err
	}
	return boardSnapshot{CommandCenterState: state}, nil
}

func boardScopeProject(i service.Item) protocol.ProjectID {
	if i.ExecutionNode != (protocol.NodeID{}) && i.ExecutionNode != i.Node {
		return protocol.ProjectID{}
	}
	return i.Project
}

func sortTaskHistory(records []service.TaskRecord) {
	slices.SortStableFunc(records, func(a, b service.TaskRecord) int {
		switch {
		case a.Revision != b.Revision:
			if a.Revision > b.Revision {
				return -1
			}
			return 1
		case a.At != b.At:
			if a.At > b.At {
				return -1
			}
			return 1
		}
		return 0
	})
}

type taskHistoryKey struct {
	node protocol.NodeID
	id   uint64
}

type taskHistoryEntry struct {
	revision  uint64
	updatedAt int64
	loading   bool
	failed    bool
	records   []service.TaskRecord
}

func (p *workbench) taskHistoryFor(node protocol.NodeID, itemID uint64) []service.TaskRecord {
	item, ok := p.findItem(node, itemID)
	if !ok {
		return nil
	}
	p.ensureTaskHistory(item)
	return p.taskHistory[taskHistoryKey{node: item.Node, id: item.ID}].records
}

func (p *workbench) ensureTaskHistory(item service.Item) {
	if item.ID == 0 || p.closed {
		return
	}
	key := taskHistoryKey{node: item.Node, id: item.ID}
	if entry, ok := p.taskHistory[key]; ok {
		if entry.loading || (entry.revision == item.Revision && entry.updatedAt == item.UpdatedAt) {
			return
		}
	}
	useNode := p.useNodeBoard() || p.store == nil || (item.Node != (protocol.NodeID{}) && item.Node != p.services.Node)
	services, store := p.services, p.store
	if services.Async == nil || services.Post == nil {
		return
	}
	if useNode && (services.Prepare == nil || services.Execute == nil) {
		return
	}
	if !useNode && store == nil {
		return
	}
	if p.taskHistory == nil {
		p.taskHistory = make(map[taskHistoryKey]taskHistoryEntry)
	}
	var prev []service.TaskRecord
	if old, ok := p.taskHistory[key]; ok {
		prev = old.records
	}
	p.taskHistory[key] = taskHistoryEntry{
		revision:  item.Revision,
		updatedAt: item.UpdatedAt,
		loading:   true,
		records:   prev,
	}
	scope := p.readContext
	ctx := scope
	if ctx == nil {
		ctx = p.ctx
	}
	project := boardScopeProject(item)
	itemID, rev, updatedAt, itemNode := item.ID, item.Revision, item.UpdatedAt, item.Node
	targetServices := services
	if itemNode != (protocol.NodeID{}) && itemNode != services.Node {
		targetServices = hostServices(p.hosts.base, itemNode)
	}
	if !services.Async(func() {
		var rows []service.TaskRecord
		var err error
		if useNode {
			var res struct {
				Records []service.TaskRecord `json:"records"`
			}
			res, err = callNodeBoard[struct {
				Records []service.TaskRecord `json:"records"`
			}](targetServices, ctx, "board_history", project, map[string]any{"item": itemID})
			rows = res.Records
		} else {
			rows, err = store.History(itemID)
		}
		if err == nil {
			sortTaskHistory(rows)
		}
		services.Post(func(*ui.Context) {
			if p.closed || p.readContext != scope {
				return
			}
			cur, exists := p.taskHistory[key]
			if !exists || cur.revision != rev || cur.updatedAt != updatedAt {
				return
			}
			if err == nil {
				cur.records = rows
				cur.failed = false
			} else {
				cur.failed = true
			}
			cur.loading = false
			p.taskHistory[key] = cur
			if latest, ok := p.findItem(key.node, key.id); ok && (latest.Revision != rev || latest.UpdatedAt != updatedAt) {
				p.ensureTaskHistory(latest)
			}
			p.invalidate()
		})
	}) {
		delete(p.taskHistory, key)
	}
}

func (p *workbench) retryFailedTaskHistories() {
	for key, entry := range p.taskHistory {
		if entry.failed && !entry.loading {
			entry.failed = false
			entry.revision = 0
			entry.updatedAt = 0
			p.taskHistory[key] = entry
		}
	}
}

func (p *workbench) hasOpenTaskTab(node protocol.NodeID, itemID uint64) bool {
	for _, tab := range p.openTaskTabs {
		if tab.itemID == itemID && (tab.node == node || (tab.node == (protocol.NodeID{}) && node == p.services.Node) || (node == (protocol.NodeID{}) && tab.node == p.services.Node)) {
			return true
		}
	}
	if node == p.services.Node || node == (protocol.NodeID{}) {
		if p.recordTabs[fmt.Sprintf("task/%d", itemID)] {
			return true
		}
	}
	return false
}

func (p *workbench) refreshOpenTaskHistories() {
	for key, entry := range p.taskHistory {
		if !p.hasOpenTaskTab(key.node, key.id) {
			delete(p.taskHistory, key)
			continue
		}
		cur, ok := p.findItem(key.node, key.id)
		if !ok {
			delete(p.taskHistory, key)
			continue
		}
		if (cur.Revision != entry.revision || cur.UpdatedAt != entry.updatedAt) && !entry.loading {
			p.ensureTaskHistory(cur)
		}
	}
}
