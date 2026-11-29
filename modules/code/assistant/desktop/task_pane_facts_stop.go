package desktop

import (
	"context"
	"errors"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var (
	errTaskStopChanged = errors.New("the task's active turn is no longer available")
	errTaskStopUnknown = errors.New("stop unconfirmed; check the conversation status")
)

// stopTaskTurn receives the snapshot that exposed the confirmation, not a
// replacement read after the user confirmed. Only that exact turn may stop.
func (p *workbench) stopTaskTurn(task boardTask) {
	target := task.facts.stop
	current := p.projection.Task
	if !p.active || p.closed || p.visible == nil || !p.visible() || p.ctx == nil || p.ctx.Err() != nil ||
		!task.facts.CanStop || target == (taskStopTarget{}) || target.session != task.session ||
		!p.taskStopAvailable() || !p.projection.CanWrite || p.projection.BoardReadOnly || ((p.board || p.projection.View == viewBoard) && p.projection.ReadOnly) ||
		current == nil || p.boardItem != task.item.ID || !sameTaskExecution(task.item, current.item) || current.session != target.session {
		return
	}
	if latest := p.taskPaneFacts(current.item); !latest.CanStop || latest.stop != target {
		return
	}
	p.taskStopMu.Lock()
	req, inspect := p.taskStopRequests[target]
	if p.taskStopInFlight[target] || inspect && req.ID == (protocol.RequestID{}) {
		p.taskStopMu.Unlock()
		return
	}
	if p.taskStopInFlight == nil {
		p.taskStopInFlight = make(map[taskStopTarget]bool)
	}
	p.taskStopInFlight[target] = true
	p.taskStopMu.Unlock()
	services, store, useNode, ctx := p.services, p.store, p.useNodeBoard(), p.ctx
	if !inspect {
		req = services.Prepare(protocol.Command{Kind: "stop_turn", Data: &protocol.CommandStopTurnPayload{Turn: target.turn}})
		if req.ID == (protocol.RequestID{}) || req.Target != task.item.Node || req.Plugin != nil {
			p.finishTaskStop(target, req, nil, false)
			return
		}
	}
	p.invalidate()
	if !services.Async(func() {
		err := ctx.Err()
		if err == nil {
			err = checkTaskStop(ctx, services, store, useNode, task.item, target)
		}
		checked := err == nil
		if checked {
			err = settleTaskStop(ctx, services, req, inspect)
		}
		// Releasing the target and storing any uncertain receipt cannot depend
		// on a queued UI callback surviving window cancellation.
		p.finishTaskStop(target, req, err, checked)
		services.Post(func(c *ui.Context) {
			if c == nil || p.closed || !p.active || ctx.Err() != nil {
				return
			}
			switch {
			case err == nil:
				kit.Toast(c, kit.Done, i18n.T(c, "chat_stopping"))
			case errors.Is(err, errTaskStopUnknown):
				kit.Toast(c, kit.Uncertain, err.Error())
			default:
				kit.Toast(c, kit.Failed, err.Error())
			}
		})
	}) {
		p.finishTaskStop(target, req, nil, false)
	}
}

func (p *workbench) finishTaskStop(target taskStopTarget, request protocol.Request, err error, checked bool) {
	p.taskStopMu.Lock()
	if checked {
		p.recordTaskStop(target, request, err)
	}
	delete(p.taskStopInFlight, target)
	p.taskStopMu.Unlock()
	p.invalidate()
}

// Once the authenticated projection moves past a turn its stop receipt can no
// longer serve the pane. A disconnect alone is not evidence of completion.
func (p *workbench) pruneTaskStops() {
	if !p.data.connected {
		return
	}
	p.taskStopMu.Lock()
	defer p.taskStopMu.Unlock()
	for target := range p.taskStopRequests {
		session := p.data.cardSessions[target.session]
		if session != nil {
			if current, _, _ := taskPaneRun(session); current == target {
				continue
			}
		}
		delete(p.taskStopRequests, target)
	}
}

// recordTaskStop runs with taskStopMu held. Another turn in the same session
// may already have its own stop request, so only update this exact target.
func (p *workbench) recordTaskStop(target taskStopTarget, request protocol.Request, err error) {
	if err == nil {
		request = protocol.Request{} // Acknowledged; block duplicate clicks until the projection updates.
	} else if !errors.Is(err, errTaskStopUnknown) {
		delete(p.taskStopRequests, target)
		return
	}
	if p.taskStopRequests == nil {
		p.taskStopRequests = make(map[taskStopTarget]protocol.Request)
	}
	p.taskStopRequests[target] = request
}

func sameTaskExecution(a, b service.Item) bool {
	return a.ID != 0 && a.ID == b.ID && a.Node == b.Node && a.Project == b.Project && a.Session == b.Session &&
		a.Assignment == b.Assignment && a.WorkID == b.WorkID && a.WorkTurn == b.WorkTurn
}

func checkTaskStop(ctx context.Context, services view.Services, store *service.Store, useNode bool, item service.Item, target taskStopTarget) error {
	// Check both the persisted link and latest authenticated Node projection
	// again after scheduling. A late race still addresses only the original turn.
	var items []service.Item
	var err error
	if store != nil {
		items, err = store.List()
	} else if useNode {
		var res struct {
			Items []service.Item `json:"items"`
		}
		res, err = callNodeBoard[struct {
			Items []service.Item `json:"items"`
		}](services, ctx, "board_list", item.Project, nil)
		items = res.Items
	} else {
		return errTaskStopChanged
	}
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(items, func(current service.Item) bool { return sameTaskExecution(current, item) }) {
		return errTaskStopChanged
	}
	if services.Snapshot == nil || services.Connected == nil {
		return errTaskStopChanged
	}
	snapshot, ok := services.Snapshot(item.Node)
	if !ok || snapshot == nil || snapshot.Node != item.Node || !services.Connected() {
		return errTaskStopChanged
	}
	for _, session := range snapshot.Sessions {
		if session.ID == target.session && matchesTaskExecution(item, &session) {
			if current, _, _ := taskPaneRun(&session); current == target {
				return nil
			}
			break
		}
	}
	return errTaskStopChanged
}

func settleTaskStop(ctx context.Context, services view.Services, req protocol.Request, inspect bool) error {
	if !inspect {
		// Settle sends once and inspects the original ID if the reply was lost.
		_, err := services.Settle(ctx, req)
		if fault, ok := errors.AsType[protocol.Fault](err); ok && fault.Code == protocol.ErrorCodeOutcomeUnknown {
			return errTaskStopUnknown
		}
		if fault, ok := errors.AsType[*protocol.Fault](err); ok && fault != nil && fault.Code == protocol.ErrorCodeOutcomeUnknown {
			return errTaskStopUnknown
		}
		return err
	}
	receipt, err := services.Resolve(ctx, req)
	if err != nil {
		return errTaskStopUnknown
	}
	switch receipt.State {
	case "applied":
		return nil
	case "absent":
		return errors.New("the Node did not receive the stop request")
	case "failed":
		if receipt.Fault != nil {
			return receipt.Fault
		}
		return errors.New("the Node rejected the stop request")
	default:
		return errTaskStopUnknown
	}
}
