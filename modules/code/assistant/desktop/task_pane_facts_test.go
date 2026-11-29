package desktop

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	testprotocol "github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func taskPaneFixture(t *testing.T) (*workbench, *testprotocol.Snapshot, boardTask) {
	t.Helper()
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	source := assignmentParent(3, sailry, nil)
	source.Activity.Title = " Release discussion "
	work := independentWork(t, 4, project, source, "running")
	work.Activity.Run.Kind = "task"
	work.Activity.Run.StartedMs = new(int64(100))
	workID := protocol.NewRequestID()
	work.ProjectTask.Task = &workID
	store := service.NewStore(t.TempDir())
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{{
		ID: workID, Revision: 1, Project: project, Title: "Review migrations",
		Source: &source.ID, Session: &work.ID, Turn: &work.ProjectTask.Turn,
		State: protocol.ProjectTaskWorkInProgress, ModelExecutor: true,
	}}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("stored task: %+v, %v", items, err)
	}
	snapshot := &testprotocol.Snapshot{Node: node, Sessions: []view.Session{source, work}}
	services := view.Services{
		Node: node, Connected: func() bool { return true },
		Snapshot: func(id protocol.NodeID) (*testprotocol.Snapshot, bool) { return snapshot, id == node },
		Prepare:  func(c protocol.Command) protocol.Request { return protocol.NewRequest(node, c) },
		Async:    func(f func()) bool { f(); return true },
		Post:     func(f func(*ui.Context)) bool { f(nil); return true },
		Settle: func(context.Context, protocol.Request) (protocol.Output, error) {
			t.Fatal("unexpected stop request")
			return protocol.Output{}, nil
		},
		Resolve: func(context.Context, protocol.Request) (view.Receipt, error) {
			t.Fatal("unexpected stop resolution")
			return view.Receipt{}, nil
		},
	}
	p := &workbench{
		ctx: t.Context(), visible: func() bool { return true }, services: services, store: store,
		data: readCatalog(services, nil), active: true, loaded: true, board: true, boardItem: items[0].ID,
	}
	task := boardTask{item: items[0], session: work.ID, facts: p.taskPaneFacts(items[0])}
	p.projection = screen{CanWrite: true, Task: &task}
	if !task.facts.CanStop {
		t.Fatalf("stop unavailable in a writable task fixture: %+v", task.facts)
	}
	return p, snapshot, task
}

func TestTaskPaneFactsUseVerifiedExecutionAndReadableSource(t *testing.T) {
	p, snap, task := taskPaneFixture(t)
	item := task.item
	item.Owner = "self" // A board ownership decision does not replace the frozen dispatch identity.
	facts := p.taskPaneFacts(item)
	if facts.Executor != service.OwnerModel || facts.SourceName != "Release discussion" || facts.SourceSession != item.Session ||
		facts.ExecutionName != "Review migrations" || facts.StartedAt != 100 || facts.FinishedAt != 0 || !facts.CanStop {
		t.Fatalf("unexpected task facts: %+v", facts)
	}
	if got := p.taskPaneFacts(task.item).Executor; got != service.OwnerModel {
		t.Fatalf("the verified executor was lost when it also owned the task: %q", got)
	}
	item.WorkExecutor = "" // A legacy card without a dispatch receipt does not inherit its source group or roster.
	if got := p.taskPaneFacts(item).Executor; got != "" {
		t.Fatalf("a legacy card guessed an executor: %q", got)
	}
	delete(p.data.cardSessions, item.Session)
	if got := p.taskPaneFacts(item); got.SourceSession != (protocol.SessionID{}) || got.SourceName != "" {
		t.Fatalf("an unreadable source was advertised: %+v", got)
	}
	snap.Sessions[1].Activity.Run.Origin = &item.Session
	if got := p.taskPaneFacts(item); got.StartedAt != 0 || got.FinishedAt != 0 || got.CanStop {
		t.Fatalf("an inherited run supplied execution facts: %+v", got)
	}
	run := snap.Sessions[1].Activity.Run
	run.Origin, run.Status, run.FinishedMs = nil, "completed", new(int64(200))
	if got := p.taskPaneFacts(item); got.StartedAt != 100 || got.FinishedAt != 200 || got.CanStop {
		t.Fatalf("completed run facts: %+v", got)
	}
	item.Assignment = protocol.SessionID{}
	if got := p.taskPaneFacts(item); got.ExecutionName != "" || got.CanStop {
		t.Fatalf("a discussion was treated as independent execution: %+v", got)
	}
}

func TestTaskStopRejectsStaleOrReadOnlyConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*workbench, *testprotocol.Snapshot)
	}{
		{"replacement turn in same session", func(_ *workbench, snap *testprotocol.Snapshot) {
			snap.Sessions = slices.Clone(snap.Sessions)
			run := *snap.Sessions[1].Activity.Run
			run.Turn = protocol.TurnID{99}
			snap.Sessions[1].Activity.Run = &run
		}},
		{"removed execution access", func(_ *workbench, snap *testprotocol.Snapshot) {
			snap.Sessions = snap.Sessions[:1]
		}},
		{"archived after confirmation", func(_ *workbench, snap *testprotocol.Snapshot) {
			snap.Sessions = slices.Clone(snap.Sessions)
			snap.Sessions[1].Archived = true
		}},
		{"board selection changed", func(p *workbench, _ *testprotocol.Snapshot) { p.boardItem++ }},
		{"read only", func(p *workbench, _ *testprotocol.Snapshot) { p.projection.ReadOnly = true }},
		{"disconnected", func(p *workbench, _ *testprotocol.Snapshot) { p.services.Connected = func() bool { return false } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, snapshot, task := taskPaneFixture(t)
			tc.change(p, snapshot)
			p.stopTaskTurn(task)
			if p.mutating || len(p.taskStopInFlight) != 0 || len(p.taskStopRequests) != 0 {
				t.Fatal("rejected stop left an admitted request")
			}
		})
	}
}

func TestTaskStopInFlightOnlyBlocksTheConfirmedTurn(t *testing.T) {
	p, _, task := taskPaneFixture(t)
	var workers []func()
	p.services.Async = func(f func()) bool { workers = append(workers, f); return true }
	p.services.Post = func(func(*ui.Context)) bool { return false }
	var sends int
	p.services.Settle = func(context.Context, protocol.Request) (protocol.Output, error) {
		sends++
		return protocol.Output{}, context.Canceled
	}
	p.stopTaskTurn(task)
	if p.mutating || !p.writableTask(task.item, nil) || !p.taskStopInFlight[task.facts.stop] || p.taskPaneFacts(task.item).CanStop {
		t.Fatal("a pending stop must only lock the stop control for the confirmed turn")
	}
	p.stopTaskTurn(task) // Stale confirmation while the first worker has not yet run.
	if len(workers) != 1 {
		t.Fatalf("duplicate stop scheduled: %d workers", len(workers))
	}
	current := p.data.cardSessions[task.session]
	replacement, run := *current, *current.Activity.Run
	run.Turn = protocol.TurnID{99}
	replacement.Activity.Run = &run
	p.data.cardSessions[task.session] = &replacement
	if facts := p.taskPaneFacts(task.item); !facts.CanStop || facts.stop.turn != run.Turn {
		t.Fatalf("the original stop blocked a distinct turn in the same session: %+v", facts)
	}
	p.data.cardSessions[task.session] = current
	p.mutating = true // A separate task edit started while the stop was pending.
	workers[0]()      // Cancellation, including an undeliverable UI callback, must still release the target.
	if !p.mutating {
		t.Fatal("stop completion cleared another operation's busy state")
	}
	p.mutating = false
	if sends != 1 || len(p.taskStopInFlight) != 0 || !p.taskPaneFacts(task.item).CanStop {
		t.Fatalf("canceled stop did not release the target: sends = %d, in flight = %v", sends, p.taskStopInFlight)
	}
}

func TestTaskStopReleasesTargetWhenWorkerIsRejected(t *testing.T) {
	p, _, task := taskPaneFixture(t)
	p.services.Async = func(func()) bool { return false }
	p.stopTaskTurn(task)
	if len(p.taskStopInFlight) != 0 || !p.taskPaneFacts(task.item).CanStop {
		t.Fatal("worker rejection did not release the target")
	}
}

func TestTaskStopResolvesTheOriginalRequestWithoutResending(t *testing.T) {
	p, _, task := taskPaneFixture(t)
	p.services.Post = func(func(*ui.Context)) bool { return false }
	var original protocol.RequestID
	var sends, reads int
	p.services.Settle = func(_ context.Context, req protocol.Request) (protocol.Output, error) {
		sends++
		payload, ok := req.Command.Data.(*protocol.CommandStopTurnPayload)
		if req.Command.Kind != "stop_turn" || !req.Command.Durable() || req.Target != task.item.Node || !ok || payload.Turn != task.facts.stop.turn {
			t.Fatalf("not an exact native stop: %+v", req)
		}
		original = req.ID
		return protocol.Output{}, fmt.Errorf("lost response: %w", protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown})
	}
	p.services.Resolve = func(_ context.Context, req protocol.Request) (view.Receipt, error) {
		reads++
		if req.ID != original || req.Command.Data.(*protocol.CommandStopTurnPayload).Turn != task.facts.stop.turn {
			t.Fatalf("stop resolution changed the request: %+v", req)
		}
		if reads == 1 {
			return view.Receipt{State: "pending"}, nil
		}
		return view.Receipt{State: "applied"}, nil
	}
	p.stopTaskTurn(task) // Unconfirmed effect.
	p.stopTaskTurn(task) // Original receipt is still pending.
	p.stopTaskTurn(task) // Original receipt reports applied.
	p.stopTaskTurn(task) // A stale snapshot still shows the original running turn.
	if sends != 1 || reads != 2 || p.taskPaneFacts(task.item).CanStop {
		t.Fatalf("stop attempts: sends = %d, receipt reads = %d, facts = %+v", sends, reads, p.taskPaneFacts(task.item))
	}
}
