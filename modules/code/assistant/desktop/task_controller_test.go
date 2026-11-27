package desktop

import (
	"context"
	"errors"
	"testing"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestBoardStartResolvesLostReplyWithoutSendingAnotherTurn(t *testing.T) {
	node, project, child := protocol.NodeID{1}, protocol.ProjectID{2}, protocol.SessionID{3}
	s := service.NewStore(t.TempDir())
	role := protocol.RoleReference{Revision: 1}
	role.ID[0] = 5
	draft := service.Draft{Title: "Check release", Node: node, Project: project, Owner: "role:" + role.ID.String()}
	i, err := s.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	key := protocol.NewRequestID()
	req := protocol.NewRequest(node, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{Task: &key, Project: project, Role: &role, Title: i.Title, Message: i.Title}})
	i, err = s.BeginStart(i.ID, i.Revision, draft, key, req)
	if err != nil {
		t.Fatal(err)
	}
	lost := errors.New("disconnected")
	sent := 0
	p := workbench{store: s, ctx: context.Background(), services: view.Services{Node: node, Execute: func(_ context.Context, r protocol.Request) (protocol.Output, error) {
		sent++
		if r.ID != req.ID {
			t.Fatal("new request ID")
		}
		return protocol.Output{}, lost
	}, Resolve: func(context.Context, protocol.Request) (view.Receipt, error) { return view.Receipt{}, lost }}}
	if err := p.sendTask(i, false); !errors.Is(err, lost) {
		t.Fatal(err)
	}
	turn := testprotocol.TurnID{6}
	work := protocol.ProjectTaskWork{ID: key, Project: project, Session: &child, Turn: &turn, Worktree: protocol.WorktreeID{7}, Role: &role, Title: i.Title, Message: i.Title, Revision: 1, State: protocol.ProjectTaskWorkInProgress}
	p.services.Resolve = func(_ context.Context, r protocol.Request) (view.Receipt, error) {
		if r.ID != req.ID {
			t.Fatal("resolved wrong request")
		}
		return view.Receipt{State: "applied", Output: protocol.Output{Kind: "project_task_work", Data: &work}}, nil
	}
	if err := p.sendTask(i, true); err != nil {
		t.Fatal(err)
	}
	items, err := s.List()
	if err != nil || len(items) != 1 || items[0].Assignment != child || items[0].PendingStart != "" || sent != 1 {
		t.Fatalf("sent %d, items %+v, error %v", sent, items, err)
	}
}
