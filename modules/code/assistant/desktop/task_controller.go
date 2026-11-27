package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *workbench) taskActions() taskActions {
	return taskActions{CreateTask: p.createTask, EditTask: p.editTask, StartTask: p.startTask, MoveOwned: p.moveOwned, DeliverTask: p.deliverTask, ReturnTask: p.returnTask, AcceptTask: p.acceptTask}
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
	if f.Owner != "" && f.Owner != "self" && f.Owner != prev.Owner {
		r, found := p.data.recipient(f.Owner)
		if !found || r.Group != "team" && r.Group != "role" {
			return service.Draft{}, errors.New("task owner is no longer available")
		}
	}
	return service.Draft{Title: f.Title, Description: f.Description, AcceptanceCriteria: f.Acceptance, Owner: f.Owner, Project: project, Node: p.services.Node}, nil
}

func (p *workbench) writableTask(item service.Item, done func(error)) bool {
	if !p.projection.CanWrite || !p.board || (item.ID != 0 && item.Node != p.services.Node) {
		if done != nil {
			done(errors.New("task board unavailable"))
		}
		return false
	}
	return true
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
	var item service.Item
	p.runAfter(func() error { var err error; item, err = p.store.Create(draft); return err }, func(err error) {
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
	p.runAfter(func() error { _, err := p.store.Edit(i.ID, i.Revision, d); return err }, done)
}
func (p *workbench) moveOwned(i service.Item, stage service.Status, owner string, done func(error)) {
	if !p.writableTask(i, done) {
		return
	}
	if _, err := p.taskFields(taskForm{Owner: owner}, i); err != nil {
		done(err)
		return
	}
	p.runAfter(func() error { _, err := p.store.MoveOwned(i.ID, i.Revision, stage, owner); return err }, done)
}
func (p *workbench) deliverTask(i service.Item, text string, done func(error)) {
	if p.writableTask(i, done) {
		p.runAfter(func() error { _, err := p.store.Deliver(i.ID, i.Revision, text); return err }, done)
	}
}
func (p *workbench) returnTask(i service.Item, text string, done func(error)) {
	if p.writableTask(i, done) {
		p.runAfter(func() error { _, err := p.store.Return(i.ID, i.Revision, text); return err }, done)
	}
}
func (p *workbench) acceptTask(i service.Item, done func(error)) {
	if p.writableTask(i, done) {
		p.runAfter(func() error { _, err := p.store.Accept(i.ID, i.Revision, ""); return err }, done)
	}
}

func (p *workbench) startTask(i service.Item, f taskForm, done func(error)) {
	if !p.writableTask(i, done) {
		return
	}
	if i.PendingStart != "" {
		p.runAfter(func() error { return p.sendTask(i, true) }, done)
		return
	}
	d, err := p.taskFields(f, i)
	if err != nil {
		done(err)
		return
	}
	if d.Owner == "self" {
		p.runAfter(func() error { _, err := p.store.Claim(i.ID, i.Revision, d.Project); return err }, done)
		return
	}
	if d.Project == (protocol.ProjectID{}) || p.services.Prepare == nil || p.services.Execute == nil || p.services.Resolve == nil || p.services.Snapshot == nil {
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
	snap, ok := p.services.Snapshot(p.services.Node)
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
	if input.Team == nil && input.Role == nil {
		done(errors.New("execution owner is no longer available"))
		return
	}
	req := p.services.Prepare(protocol.Command{Kind: "start_project_task", Data: &input})
	p.runAfter(func() error {
		saved, err := p.store.BeginStart(i.ID, i.Revision, d, key, req)
		if err != nil {
			return err
		}
		return p.sendTask(saved, false)
	}, done)
}

func (p *workbench) sendTask(i service.Item, recover bool) error {
	var req protocol.Request
	if err := json.Unmarshal([]byte(i.PendingStart), &req); err != nil {
		return err
	}
	input, ok := req.Command.Data.(*protocol.StartProjectTaskInput)
	if !ok || req.Command.Kind != "start_project_task" || req.Plugin != nil || req.Target != i.Node || req.Target != p.services.Node || input.Task == nil || *input.Task != i.WorkID || input.Project != i.Project {
		return errors.New("saved task request does not match this item")
	}
	ctx := p.ctx
	if recover {
		if p.services.Resolve == nil {
			return errors.New("cannot resolve the original start request")
		}
		r, err := p.services.Resolve(ctx, req)
		if err != nil {
			return err
		}
		switch r.State {
		case "applied":
			return p.applyStartResult(i, r.Output)
		case "failed":
			if err := p.store.ClearStart(i.ID, i.PendingStart); err != nil {
				return err
			}
			if r.Fault != nil {
				return errors.New(r.Fault.Message)
			}
			return errors.New("task start failed")
		case "absent":
			// The user may have changed the task while its outcome was unknown.
			// Never send an old assignment on a recovery-only click.
			if err := p.store.ClearStart(i.ID, i.PendingStart); err != nil {
				return err
			}
			return errors.New("the Node did not receive this start; the task can be started again")
		default:
			return errors.New("task start is still pending confirmation")
		}
	}
	out, err := p.services.Execute(ctx, req)
	if err != nil {
		if p.services.Resolve != nil {
			r, e := p.services.Resolve(ctx, req)
			if e == nil {
				if r.State == "applied" {
					return p.applyStartResult(i, r.Output)
				}
				if r.State == "failed" {
					if e = p.store.ClearStart(i.ID, i.PendingStart); e != nil {
						return e
					}
					return err
				}
			}
		}
		return fmt.Errorf("task start outcome is not confirmed; check the original request: %w", err)
	}
	return p.applyStartResult(i, out)
}
func (p *workbench) applyStartResult(i service.Item, out protocol.Output) error {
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
	return p.store.ImportNodeWork(i.Node, []protocol.ProjectTaskWork{w})
}

func (p *workbench) refreshTaskHistory() {
	task := p.projection.Task
	if task == nil {
		p.historyKey, p.taskHistory = [2]uint64{}, nil
		return
	}
	key := [2]uint64{task.item.ID, task.item.Revision}
	if p.historyKey == key || p.store == nil || p.services.Post == nil || p.services.Async == nil {
		return
	}
	p.historyKey, p.taskHistory = key, nil
	scope := p.readContext
	p.services.Async(func() {
		rows, err := p.store.History(key[0])
		p.services.Post(func(*ui.Context) {
			if p.readContext != scope || p.historyKey != key {
				return
			}
			if err == nil {
				p.taskHistory = rows
			} else {
				p.err = err
			}
			p.invalidate()
		})
	})
}

func (p *workbench) refreshNodeWork() {
	if !p.loaded || p.nodeWorkReading || !p.data.connected || p.services.Prepare == nil || p.services.Execute == nil || p.services.Async == nil || p.services.Post == nil || !p.nodeWorkDirty.Swap(false) {
		return
	}
	ctx := p.readContext
	if ctx == nil {
		return
	}
	p.nodeWorkReading = true
	if !p.services.Async(func() {
		err := p.readNodeWork(ctx)
		p.services.Post(func(*ui.Context) {
			if p.readContext != ctx {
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
func (p *workbench) readNodeWork(ctx context.Context) error {
	in := protocol.ListProjectTaskWorkInput{}
	var rows []protocol.ProjectTaskWork
	seen := make(map[string]bool)
	for {
		out, err := p.services.Execute(ctx, p.services.Prepare(protocol.Command{Kind: "list_project_task_work", Data: &in}))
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
	return p.store.ImportNodeWork(p.services.Node, rows)
}
