package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *workbench) taskActions() taskActions {
	return taskActions{ControlStep: p.controlFlowStep, CreateTask: p.createTask, EditTask: p.editTask, StartTask: p.startTask, MoveOwned: p.moveOwned, DeliverTask: p.deliverTask, ReturnTask: p.returnTask, AcceptTask: p.acceptTask}
}

func (p *workbench) taskFields(f taskForm, prev service.Item) (service.Draft, error) {
	var project protocol.ProjectID
	if f.Project != "" && f.Project != boardAllProjects {
		r, ok := p.projectByKey(f.Project)
		if !ok {
			return service.Draft{}, errors.New("project is no longer available")
		}
		project = r.id
	}
	if f.Owner != "" && f.Owner != "self" && f.Owner != service.OwnerModel && f.Owner != prev.Owner {
		r, found := p.data.recipient(f.Owner)
		if !found || r.Group != "team" && r.Group != "role" {
			return service.Draft{}, errors.New("task owner is no longer available")
		}
	}
	return service.Draft{Title: f.Title, Description: f.Description, AcceptanceCriteria: f.Acceptance, Owner: f.Owner, Project: project, Node: p.services.Node}, nil
}

func (p *workbench) writableTask(item service.Item, done func(error)) bool {
	if !p.projection.CanWrite || (item.ID != 0 && item.Node != p.services.Node) {
		if done != nil {
			done(errors.New("task board unavailable"))
		}
		return false
	}
	return true
}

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
		res, err := callNodeBoard[struct {
			Bots         []service.Bot                            `json:"bots"`
			Proposals    []deskProposal                           `json:"proposals"`
			HistoryBots  map[string]service.HistoricalBotIdentity `json:"history_bots"`
			Items        []service.Item                           `json:"items"`
			Bindings     []service.Binding                        `json:"bindings,omitempty"`
			Groups       []service.Group                          `json:"groups"`
			Charters     []service.Charter                        `json:"charters"`
			Reports      []service.Report                         `json:"reports"`
			Inbox        []service.InboxItem                      `json:"inbox"`
			DigestConfig *service.OwnerDigestConfig               `json:"digest_config,omitempty"`
			WakeUsage    map[protocol.ProjectID]int               `json:"wake_usage,omitempty"`
			Minutes      []service.MeetingMinutes                 `json:"minutes,omitempty"`
			Sources      []service.ProjectSource                  `json:"sources,omitempty"`
			Triage       []service.TriageItem                     `json:"triage,omitempty"`
		}](services, ctx, "command_center_list", protocol.ProjectID{}, nil)
		if err != nil {
			return boardSnapshot{}, err
		}
		bindings := res.Bindings
		if len(bindings) == 0 && store != nil {
			_, bindings, _, _ = store.ReadWithGroups()
		}
		var digestCfg service.OwnerDigestConfig
		if res.DigestConfig != nil {
			digestCfg = *res.DigestConfig
		}
		return boardSnapshot{
			HistoryBots: res.HistoryBots, Proposals: res.Proposals,
			CommandCenterState: service.CommandCenterState{
				Bots:         res.Bots,
				Items:        res.Items,
				Bindings:     bindings,
				Groups:       res.Groups,
				Charters:     res.Charters,
				Reports:      res.Reports,
				Inbox:        res.Inbox,
				DigestConfig: digestCfg,
				WakeUsage:    res.WakeUsage,
				Minutes:      res.Minutes,
				Sources:      res.Sources,
				TriageItems:  res.Triage,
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

func (p *workbench) createTask(f taskForm, done func(error)) {
	if !p.writableTask(service.Item{}, done) {
		return
	}
	draft, err := p.taskFields(f, service.Item{})
	if err != nil {
		done(err)
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var item service.Item
	p.runAfter(func() error {
		var err error
		if useNode {
			item, err = callNodeBoard[service.Item](services, ctx, "card_create", draft.Project, map[string]any{
				"title":               draft.Title,
				"project":             draft.Project,
				"description":         draft.Description,
				"acceptance_criteria": draft.AcceptanceCriteria,
				"owner":               draft.Owner,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		item, err = store.Create(draft)
		return err
	}, func(err error) {
		if err == nil && p.board {
			p.openItem(item)
		}
		if done != nil {
			done(err)
		}
	})
}

func (p *workbench) editTask(i service.Item, f taskForm, done func(error)) {
	if !p.writableTask(i, done) {
		return
	}
	d, err := p.taskFields(f, i)
	if err != nil {
		done(err)
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.Item](services, ctx, "card_edit", protocol.ProjectID{}, map[string]any{
				"item":                i.ID,
				"revision":            i.Revision,
				"title":               d.Title,
				"project":             d.Project,
				"description":         d.Description,
				"acceptance_criteria": d.AcceptanceCriteria,
				"owner":               d.Owner,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.Edit(i.ID, i.Revision, d)
		return err
	}, done)
}
func (p *workbench) moveOwned(i service.Item, stage service.Status, owner string, done func(error)) {
	if !p.writableTask(i, done) {
		return
	}
	if _, err := p.taskFields(taskForm{Owner: owner}, i); err != nil {
		done(err)
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.Item](services, ctx, "card_move", i.Project, map[string]any{
				"item":     i.ID,
				"revision": i.Revision,
				"status":   stage,
				"owner":    owner,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.MoveOwned(i.ID, i.Revision, stage, owner)
		return err
	}, done)
}
func (p *workbench) deliverTask(i service.Item, text string, done func(error)) {
	if p.writableTask(i, done) {
		useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
		p.runAfter(func() error {
			if useNode {
				_, err := callNodeBoard[service.Item](services, ctx, "card_deliver", i.Project, map[string]any{
					"item":     i.ID,
					"revision": i.Revision,
					"text":     text,
				})
				return err
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			_, err := store.Deliver(i.ID, i.Revision, text)
			return err
		}, done)
	}
}
func (p *workbench) returnTask(i service.Item, text string, done func(error)) {
	if p.writableTask(i, done) {
		useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
		p.runAfter(func() error {
			if useNode {
				_, err := callNodeBoard[service.Item](services, ctx, "card_return", i.Project, map[string]any{
					"item":     i.ID,
					"revision": i.Revision,
					"note":     text,
				})
				return err
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			_, err := store.Return(i.ID, i.Revision, text)
			return err
		}, done)
	}
}
func (p *workbench) acceptTask(i service.Item, done func(error)) {
	if p.writableTask(i, done) {
		useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
		p.runAfter(func() error {
			if useNode {
				_, err := callNodeBoard[service.Item](services, ctx, "card_accept", i.Project, map[string]any{
					"item":     i.ID,
					"revision": i.Revision,
				})
				return err
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			_, err := store.Accept(i.ID, i.Revision, "")
			return err
		}, done)
	}
}

func (p *workbench) startTask(i service.Item, f taskForm, done func(error)) {
	if !p.writableTask(i, done) {
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	if i.PendingStart != "" {
		if store == nil {
			if done != nil {
				done(errors.New("assistant workspace unavailable"))
			}
			return
		}
		p.runAfter(func() error { return sendTask(services, store, ctx, i, true) }, done)
		return
	}
	d, err := p.taskFields(f, i)
	if err != nil {
		done(err)
		return
	}
	if d.Owner == "self" {
		p.runAfter(func() error {
			if useNode {
				_, err := callNodeBoard[service.Item](services, ctx, "card_claim", protocol.ProjectID{}, map[string]any{
					"item":     i.ID,
					"revision": i.Revision,
					"project":  d.Project,
				})
				return err
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			_, err := store.Claim(i.ID, i.Revision, d.Project)
			return err
		}, done)
		return
	}
	if store == nil {
		if done != nil {
			done(errors.New("starting task execution is only available on this host"))
		}
		return
	}
	if d.Project == (protocol.ProjectID{}) || services.Prepare == nil || services.Execute == nil || services.Resolve == nil || services.Snapshot == nil {
		done(errors.New("select an available project and owner before starting"))
		return
	}
	key := i.WorkID
	if key == (protocol.RequestID{}) {
		key = protocol.NewRequestID()
	}
	msg := []string{i.Title}
	if i.Description != "" {
		msg = append(msg, i.Description)
	}
	if i.AcceptanceCriteria != "" {
		msg = append(msg, "Acceptance criteria:\n"+i.AcceptanceCriteria)
	}
	input := protocol.StartProjectTaskInput{Task: &key, Project: d.Project, Title: i.Title, Message: strings.Join(msg, "\n\n")}
	snap, ok := services.Snapshot(services.Node)
	if ok && snap != nil {
		for _, r := range snap.Teams {
			if d.Owner == "team:"+r.ID.String() {
				rev := r.Revision
				input.Team = &protocol.TeamSelection{ID: r.ID, Revision: &rev}
				break
			}
		}
		for _, r := range snap.Roles {
			if d.Owner == "role:"+r.ID.String() {
				input.Role = &protocol.RoleReference{ID: r.ID, Revision: r.Revision}
				break
			}
		}
	}
	if input.Team == nil && input.Role == nil && d.Owner != service.OwnerModel {
		done(errors.New("execution owner is no longer available"))
		return
	}
	req := services.Prepare(protocol.Command{Kind: "start_project_task", Data: &input})
	p.runAfter(func() error {
		saved, err := store.BeginStart(i.ID, i.Revision, d, key, req)
		if err != nil {
			return err
		}
		return sendTask(services, store, ctx, saved, false)
	}, done)
}

func (p *workbench) sendTask(i service.Item, recover bool) error {
	return sendTask(p.services, p.store, p.ctx, i, recover)
}

func sendTask(services view.Services, store *service.Store, ctx context.Context, i service.Item, recover bool) error {
	var req protocol.Request
	if err := json.Unmarshal([]byte(i.PendingStart), &req); err != nil {
		return err
	}
	input, ok := req.Command.Data.(*protocol.StartProjectTaskInput)
	if !ok || req.Command.Kind != "start_project_task" || req.Plugin != nil || req.Target != i.Node || req.Target != services.Node || input.Task == nil || *input.Task != i.WorkID || input.Project != i.Project {
		return errors.New("saved task request does not match this item")
	}
	if store == nil {
		return errors.New("assistant workspace unavailable")
	}
	if recover {
		if services.Resolve == nil {
			return errors.New("cannot resolve the original start request")
		}
		r, err := services.Resolve(ctx, req)
		if err != nil {
			return err
		}
		switch r.State {
		case "applied":
			return applyStartResult(store, i, r.Output)
		case "failed":
			if err := store.ClearStart(i.ID, i.PendingStart); err != nil {
				return err
			}
			if r.Fault != nil {
				return errors.New(r.Fault.Message)
			}
			return errors.New("task start failed")
		case "absent":
			// The user may have changed the task while its outcome was unknown.
			// Never send an old assignment on a recovery-only click.
			if err := store.ClearStart(i.ID, i.PendingStart); err != nil {
				return err
			}
			return errors.New("the Node did not receive this start; the task can be started again")
		default:
			return errors.New("task start is still pending confirmation")
		}
	}
	out, err := services.Execute(ctx, req)
	if err != nil {
		if services.Resolve != nil {
			r, e := services.Resolve(ctx, req)
			if e == nil {
				if r.State == "applied" {
					return applyStartResult(store, i, r.Output)
				}
				if r.State == "failed" {
					if e = store.ClearStart(i.ID, i.PendingStart); e != nil {
						return e
					}
					return err
				}
			}
		}
		return fmt.Errorf("task start outcome is not confirmed; check the original request: %w", err)
	}
	return applyStartResult(store, i, out)
}

func applyStartResult(store *service.Store, i service.Item, out protocol.Output) error {
	if store == nil {
		return errors.New("assistant workspace unavailable")
	}
	var w protocol.ProjectTaskWork
	switch v := out.Data.(type) {
	case *protocol.ProjectTaskWork:
		if v != nil {
			w = *v
		}
	case protocol.ProjectTaskWork:
		w = v
	}
	if out.Kind != "project_task_work" || w.ID != i.WorkID || w.Project != i.Project || w.Session == nil {
		return errors.New("unexpected task start result")
	}
	return store.ImportNodeWork(i.Node, []protocol.ProjectTaskWork{w})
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

func (p *workbench) refreshTaskHistory() {
	task := p.projection.Task
	if task == nil {
		p.historyKey, p.taskHistory = [2]uint64{}, nil
		return
	}
	key := [2]uint64{task.item.ID, task.item.Revision}
	useNode, services, store := p.useNodeBoard(), p.services, p.store
	if p.historyKey == key || (store == nil && !useNode) || services.Post == nil || services.Async == nil {
		return
	}
	p.historyKey, p.taskHistory = key, nil
	scope := p.readContext
	project := task.item.Project
	if !services.Async(func() {
		var rows []service.TaskRecord
		var err error
		if useNode {
			var res struct {
				Records []service.TaskRecord `json:"records"`
			}
			res, err = callNodeBoard[struct {
				Records []service.TaskRecord `json:"records"`
			}](services, scope, "board_history", project, map[string]any{"item": key[0]})
			rows = res.Records
		} else {
			rows, err = store.History(key[0])
		}
		if err == nil {
			sortTaskHistory(rows)
		}
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.readContext != scope || p.historyKey != key {
				return
			}
			if err == nil {
				p.taskHistory = rows
			} else {
				p.err = err
			}
			p.invalidate()
		})
	}) {
		p.historyKey = [2]uint64{}
	}
}

func (p *workbench) refreshNodeWork() {
	store, services, ctx := p.store, p.services, p.readContext
	if store == nil || !p.loaded || p.nodeWorkReading || !p.data.connected || services.Prepare == nil || services.Execute == nil || services.Async == nil || services.Post == nil || ctx == nil || !p.nodeWorkDirty.Swap(false) {
		return
	}
	p.nodeWorkReading = true
	if !services.Async(func() {
		err := readNodeWork(services, store, ctx)
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.readContext != ctx {
				return
			}
			p.nodeWorkReading = false
			if err != nil {
				p.err = err
			}
			p.invalidate()
		})
	}) {
		p.nodeWorkReading = false
	}
}

func readNodeWork(services view.Services, store *service.Store, ctx context.Context) error {
	if store == nil || services.Prepare == nil || services.Execute == nil {
		return errors.New("assistant workspace unavailable")
	}
	in := protocol.ListProjectTaskWorkInput{}
	var rows []protocol.ProjectTaskWork
	seen := make(map[string]bool)
	for {
		out, err := services.Execute(ctx, services.Prepare(protocol.Command{Kind: "list_project_task_work", Data: &in}))
		if err != nil {
			return err
		}
		var page protocol.ProjectTaskWorkPage
		switch v := out.Data.(type) {
		case *protocol.ProjectTaskWorkPage:
			if v != nil {
				page = *v
			}
		case protocol.ProjectTaskWorkPage:
			page = v
		default:
			return errors.New("unexpected task catalog result")
		}
		rows = append(rows, page.Tasks...)
		if page.NextBefore == nil {
			break
		}
		if seen[*page.NextBefore] || *page.NextBefore == "" {
			return errors.New("invalid task catalog cursor")
		}
		seen[*page.NextBefore] = true
		in.Before = page.NextBefore
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return store.ImportNodeWork(services.Node, rows)
}
