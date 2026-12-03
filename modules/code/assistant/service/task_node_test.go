package assistant

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func nodeTaskItem(t *testing.T, store *Store, id uint64) Item {
	t.Helper()
	items, err := store.List()
	if err != nil || id == 0 || id > uint64(len(items)) {
		t.Fatalf("load task %d: %v (%d cards)", id, err, len(items))
	}
	return items[id-1]
}

func nodeTaskFixture() protocol.ProjectTaskWork {
	return protocol.ProjectTaskWork{
		ID: protocol.RequestID{1}, Project: protocol.ProjectID{2}, Worktree: protocol.WorktreeID{3},
		Session: new(protocol.SessionID{4}), Role: &protocol.RoleReference{ID: [16]byte{5}, Revision: 1},
		Title: "Check the build", Message: "Read the build report", State: protocol.ProjectTaskWorkInProgress,
		Revision: 1, CreatedAt: 100, UpdatedAt: 110,
	}
}

func nodeTaskStart(node protocol.NodeID, work protocol.ProjectTaskWork) protocol.Request {
	input := &protocol.StartProjectTaskInput{
		Task: &work.ID, Project: work.Project, Worktree: &work.Worktree,
		Title: work.Title, Message: work.Message, Team: work.Team, Role: work.Role,
	}
	return protocol.NewRequest(node, protocol.Command{Kind: "start_project_task", Data: input})
}

func TestPendingIsolatedStartBindsDerivedCheckout(t *testing.T) {
	board := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	work := nodeTaskFixture()
	request := nodeTaskStart(node, work)
	input := request.Command.Data.(*protocol.StartProjectTaskInput)
	input.Worktree = new(work.Worktree)
	input.Isolation = "worktree"
	draft := Draft{Node: node, Project: work.Project, Owner: "role:" + work.Role.ID.String(), Title: work.Title}
	card, err := board.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = board.BeginStart(card.ID, card.Revision, draft, work.ID, request); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := board.ImportNodeWorkDetailed(node, work); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("unmanaged source receipt = %v", err)
	}
	work.ManagedWorktree, work.Branch = true, "task/new"
	if _, _, _, err := board.ImportNodeWorkDetailed(node, work); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("source returned as isolated checkout = %v", err)
	}
	work.Worktree = protocol.WorktreeID{9}
	_, bound, _, err := board.ImportNodeWorkDetailed(node, work)
	if err != nil || bound.ID != card.ID || bound.PendingStart != "" || bound.Worktree != work.Worktree || bound.Branch != work.Branch {
		t.Fatalf("derived checkout receipt = %+v, %v", bound, err)
	}
}

func TestRoutedFailurePersistsOnDesktop(t *testing.T) {
	dir := t.TempDir()
	node := protocol.NodeID{1}
	work := nodeTaskFixture()
	work.ExecutionNode = new(protocol.NodeID{2})
	s := NewStore(dir)
	if _, _, _, err := s.ImportNodeWorkDetailed(node, work); err != nil {
		t.Fatal(err)
	}
	work.Revision++
	work.State, work.Detail = protocol.ProjectTaskWorkFailed, "Model unavailable on executor"
	_, failed, effect, err := s.ImportNodeWorkDetailed(node, work)
	if err != nil || !effect.Changed || failed.Status != Failed || failed.FailureReason != work.Detail || failed.ExecutionState != ExecutionTurnEnded {
		t.Fatalf("failed execution was not recorded: %v, %s, %q", err, failed.Status, failed.FailureReason)
	}
	_, retained, effect, err := NewStore(dir).ImportNodeWorkDetailed(node, work)
	if err != nil || effect.Changed || retained.FailureReason != work.Detail {
		t.Fatalf("replayed failure after restart = %+v, %v", effect, err)
	}
}

func TestDesktopNodeWorkLifecycle(t *testing.T) {
	profile := t.TempDir()
	desktop, nodeStore := NewStore(profile), NewStore(profile)
	node := protocol.NodeID{1}
	work := nodeTaskFixture()
	work.Role, work.Team = nil, &protocol.TeamSelection{ID: protocol.TeamID{6}, Revision: new(uint64(8))}
	work.State = protocol.ProjectTaskWorkQueued
	owner := "team:" + work.Team.ID.String()
	manual, err := desktop.Create(Draft{
		Node: node, Session: protocol.SessionID{7}, Title: "Local card title", Description: "Local task brief",
		AcceptanceCriteria: []string{"Report the failing step"}, Target: "group:coordination",
	})
	if err != nil {
		t.Fatal(err)
	}
	req := nodeTaskStart(node, work)
	draft := Draft{Node: node, Project: work.Project, Owner: owner}
	pending, err := desktop.BeginStart(manual.ID, manual.Revision, draft, work.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	exact, err := json.Marshal(req)
	if err != nil || pending.PendingStart != string(exact) || pending.Status != Todo || pending.WorkRevision != 0 ||
		pending.Assignment != (protocol.SessionID{}) || pending.WorkExecutor != "" {
		t.Fatalf("pending start = %+v, %v", pending, err)
	}
	assertItems(t, NewStore(profile), pending)
	if _, err := desktop.BeginStart(pending.ID, pending.Revision, draft, work.ID, nodeTaskStart(node, work)); err == nil {
		t.Fatal("started a second request while the first outcome was unknown")
	}
	for name, change := range map[string]func(*protocol.ProjectTaskWork){
		"origin":   func(w *protocol.ProjectTaskWork) { w.Source = new(protocol.SessionID{8}) },
		"brief":    func(w *protocol.ProjectTaskWork) { w.Message = "Different operation" },
		"worktree": func(w *protocol.ProjectTaskWork) { w.Worktree = protocol.WorktreeID{9} },
		"owner": func(w *protocol.ProjectTaskWork) {
			w.Team = &protocol.TeamSelection{ID: protocol.TeamID{9}, Revision: new(uint64(8))}
		},
	} {
		t.Run(name, func(t *testing.T) {
			wrong := work
			change(&wrong)
			if err := nodeStore.ImportNodeWork(node, []protocol.ProjectTaskWork{wrong}); !errors.Is(err, ErrAssignmentConflict) {
				t.Fatalf("resolved a pending request using different work: %v", err)
			}
			assertItems(t, desktop, pending)
		})
	}
	importWork := func(w protocol.ProjectTaskWork) Item {
		t.Helper()
		if err := nodeStore.ImportNodeWork(node, []protocol.ProjectTaskWork{w}); err != nil {
			t.Fatal(err)
		}
		return nodeTaskItem(t, desktop, manual.ID)
	}
	queued := importWork(work)
	if queued.Status != Todo || queued.ExecutionState != ExecutionQueued || queued.Owner != owner || queued.WorkExecutor != owner || queued.WorkID != work.ID ||
		queued.PendingStart != "" || queued.Session != (protocol.SessionID{}) || queued.Assignment != *work.Session || queued.Revision != pending.Revision+1 {
		t.Fatalf("queued execution advanced the card or lost its link: %+v", queued)
	}
	if err := desktop.ClearStart(queued.ID, pending.PendingStart); err != nil {
		t.Fatal(err)
	}
	assertItems(t, desktop, queued)
	work.State, work.Revision, work.UpdatedAt = protocol.ProjectTaskWorkInProgress, 2, 120
	started := importWork(work)
	if started.Status != InProgress || started.ExecutionState != ExecutionStarted {
		t.Fatalf("confirmed start = %+v", started)
	}
	work.State, work.Revision, work.Detail, work.UpdatedAt = protocol.ProjectTaskWorkNeedsInput, 3, "  Select a build target.  ", 130
	blocked := importWork(work)
	if blocked.Status != InProgress || blocked.NeedsInput != "Select a build target." || blocked.Delivery != "" {
		t.Fatalf("request for input = %+v", blocked)
	}
	work.State, work.Revision, work.Detail, work.UpdatedAt = protocol.ProjectTaskWorkInProgress, 4, "Built selected target.", 140
	resumed := importWork(work)
	if resumed.NeedsInput != "" || resumed.Progress != work.Detail || resumed.Status != InProgress || resumed.Delivery != "" {
		t.Fatalf("progress report = %+v", resumed)
	}
	stale := work
	stale.State, stale.Revision, stale.Detail = protocol.ProjectTaskWorkNeedsInput, 3, "This blocker no longer applies"
	if got := importWork(stale); got != resumed {
		t.Fatalf("stale report changed the card: %+v", got)
	}
	work.State, work.Revision, work.Detail, work.UpdatedAt = protocol.ProjectTaskWorkSubmitted, 5, "  Build logs and result.  ", 150
	delivered := importWork(work)
	if delivered.Status != InReview || delivered.ExecutionState != ExecutionDelivered || delivered.Delivery != "Build logs and result." || delivered.NeedsInput != "" {
		t.Fatalf("user-visible delivery = %+v", delivered)
	}
	if delivered.Title != manual.Title || delivered.Description != manual.Description || delivered.AcceptanceCriteria != manual.AcceptanceCriteria || delivered.Target != manual.Target {
		t.Fatalf("Node replaced manually authored fields: %+v", delivered)
	}
	if got := importWork(work); got != delivered {
		t.Fatalf("duplicate result changed the card: %+v", got)
	}
	assertItems(t, NewStore(profile), delivered)
	history, err := desktop.History(manual.ID)
	wantStates := []protocol.ProjectTaskWorkState{protocol.ProjectTaskWorkQueued, protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkNeedsInput, protocol.ProjectTaskWorkInProgress, protocol.ProjectTaskWorkSubmitted}
	if err != nil || len(history) != len(wantStates)+2 || history[1].Kind != RecordStartIntent || history[2].PreviousSession != manual.Session {
		t.Fatalf("execution history = %+v, %v", history, err)
	}
	for i, want := range wantStates {
		rec := history[i+2]
		if rec.Kind != RecordNodeWork || rec.WorkID != work.ID || rec.WorkRevision != uint64(i+1) || rec.WorkState != want || rec.At != int64(110+10*i) || rec.Assignment != *work.Session {
			t.Fatalf("history revision %d: %+v", i+1, rec)
		}
	}
}

func TestNodeWorkMergesLegacyAssignmentWithoutSource(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	legacy := Item{
		ID: 1, Revision: 4, Title: "Old dispatch card", Node: node, Project: work.Project, Assignment: *work.Session,
		Status: Todo, Target: "group:kept", CreatedAt: 20, UpdatedAt: 30,
	}
	old := Item{ID: 2, Revision: 2, Title: "Another old card", Status: Done}
	raw, err := json.Marshal(storeData{Version: storeVersion, Items: []Item{legacy, old}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, legacy, old)
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	merged := legacy
	merged.Revision, merged.UpdatedAt, merged.WorkID, merged.WorkRevision = legacy.Revision+1, work.UpdatedAt, work.ID, work.Revision
	merged.Owner, merged.Status, merged.ExecutionState = "role:"+work.Role.ID.String(), InProgress, ExecutionStarted
	merged.WorkExecutor = merged.Owner
	merged.Worktree = work.Worktree
	assertItems(t, NewStore(profile), merged, old)
	if err := store.ImportAssignments([]Assignment{{Node: node, Project: work.Project, Session: protocol.SessionID{9}, Child: *work.Session, Title: "Legacy replay"}}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, merged, old)
}

func TestNodeWorkExecutorSurvivesReassignmentAndReload(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	item := nodeTaskItem(t, store, 1)
	executor := "role:" + work.Role.ID.String()
	if item.Owner != executor || item.WorkExecutor != executor {
		t.Fatalf("initial owner and executor = %+v", item)
	}
	reassigned, err := store.Reassign(item.ID, item.Revision, "self")
	if err != nil {
		t.Fatal(err)
	}
	want := item
	want.Owner, want.Revision, want.UpdatedAt = "self", item.Revision+1, reassigned.UpdatedAt
	if reassigned != want {
		t.Fatalf("reassigned = %+v, want %+v", reassigned, want)
	}
	reloaded := NewStore(profile)
	assertItems(t, reloaded, want)

	work.Role, work.Revision, work.UpdatedAt = nil, work.Revision+1, want.UpdatedAt+1
	work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "Late delivery without recipient metadata"
	if err := reloaded.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	want.Revision, want.WorkRevision, want.UpdatedAt = want.Revision+1, work.Revision, work.UpdatedAt
	assertItems(t, NewStore(profile), want)
}

func TestNodeWorkBackfillsExecutorWithoutReplayingHistory(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	work.Revision = 2
	executor := "role:" + work.Role.ID.String()
	legacy := Item{
		ID: 1, Revision: 3, Node: node, Project: work.Project, Assignment: *work.Session,
		WorkID: work.ID, WorkRevision: work.Revision, Status: Done, ExecutionState: ExecutionStarted,
		Title: "Local task", Owner: "self", Progress: "Checked the report", CreatedAt: work.CreatedAt, UpdatedAt: work.UpdatedAt + 1,
	}
	history := []TaskRecord{
		{ItemID: legacy.ID, Revision: 2, Kind: RecordNodeWork, At: work.UpdatedAt, Assignment: legacy.Assignment,
			Owner: executor, Status: InProgress, State: ExecutionStarted, WorkID: work.ID, WorkRevision: work.Revision, WorkState: work.State},
		{ItemID: legacy.ID, Revision: legacy.Revision, Kind: RecordMoved, At: legacy.UpdatedAt,
			PreviousOwner: executor, Owner: legacy.Owner, PreviousStatus: InProgress, Status: Done},
	}
	if err := store.save(storeData{Version: storeVersion, Items: []Item{legacy}, Records: history}); err != nil {
		t.Fatal(err)
	}
	stale, unknown := work, work
	stale.Revision--
	unknown.Role = nil
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{stale, unknown}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, legacy)

	wrong := work
	wrong.Session = new(protocol.SessionID{9})
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work, wrong}); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("backfill conflicting assignment = %v", err)
	}
	assertItems(t, store, legacy)

	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	want := legacy
	want.WorkExecutor = executor
	reloaded := NewStore(profile)
	assertItems(t, reloaded, want)
	if got, err := reloaded.History(want.ID); err != nil || !slices.Equal(got, history) {
		t.Fatalf("backfill changed history: %+v, %v", got, err)
	}
}

func TestNodeWorkTodoAndOwnerlessDispatchNeverAutoStart(t *testing.T) {
	store := NewStore(t.TempDir())
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	todo := work
	todo.Project, todo.Worktree, todo.Session = protocol.ProjectID{}, protocol.WorktreeID{}, nil
	todo.State, todo.Source = protocol.ProjectTaskWorkTodo, new(protocol.SessionID{8})
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{todo}); err != nil {
		t.Fatal(err)
	}
	card := nodeTaskItem(t, store, 1)
	if card.Status != Todo || card.Assignment != (protocol.SessionID{}) || card.ExecutionState != "" || card.Session != *todo.Source ||
		card.Project != (protocol.ProjectID{}) || card.Owner != "role:"+todo.Role.ID.String() || card.WorkExecutor != "" {
		t.Fatalf("projectless Bot todo = %+v", card)
	}
	sameRevision := work
	sameRevision.Source = todo.Source
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{sameRevision}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, card)

	work.ID, work.Role, work.Source = protocol.RequestID{2}, nil, todo.Source
	legacy := Assignment{Node: node, Project: work.Project, Session: *work.Source, Child: *work.Session, Title: "Old", Target: "group:coordination"}
	if err := store.ImportAssignments([]Assignment{legacy}); err != nil {
		t.Fatal(err)
	}
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	ownerless := nodeTaskItem(t, store, 2)
	if ownerless.Status != Todo || ownerless.Owner != "" || ownerless.WorkExecutor != "" || ownerless.Target != legacy.Target || ownerless.ExecutionState == ExecutionStarted {
		t.Fatalf("coordination discussion was mistaken for a primary owner: %+v", ownerless)
	}
}

func TestNodeWorkMergeIsAtomicAndRejectsIdentityCollisions(t *testing.T) {
	store := NewStore(t.TempDir())
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	work.Source = new(protocol.SessionID{8})
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	before := nodeTaskItem(t, store, 1)
	older, err := store.Move(before.ID, before.Revision, Done)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	var notified atomic.Bool
	t.Cleanup(store.Subscribe(func() { notified.Store(true) }))
	good := work
	good.ID, good.Session = protocol.RequestID{2}, new(protocol.SessionID{6})
	for _, tc := range []struct {
		name   string
		change func(*protocol.ProjectTaskWork)
		want   error
	}{
		{"other stable key claims the same child", func(w *protocol.ProjectTaskWork) { w.ID = protocol.RequestID{3} }, ErrAssignmentConflict},
		{"existing stable key claims another card's child", func(w *protocol.ProjectTaskWork) { w.Session = good.Session }, ErrAssignmentConflict},
		{"existing key changes child", func(w *protocol.ProjectTaskWork) { w.Session = new(protocol.SessionID{7}) }, ErrAssignmentConflict},
		{"existing key changes source", func(w *protocol.ProjectTaskWork) { w.Source = nil }, ErrAssignmentConflict},
		{"existing key changes project", func(w *protocol.ProjectTaskWork) { w.Project = protocol.ProjectID{9} }, ErrExecutionProjectLocked},
		{"invalid workflow state on manually done card", func(w *protocol.ProjectTaskWork) { w.State = "done" }, nil},
		{"blank delivery on manually done card", func(w *protocol.ProjectTaskWork) { w.State, w.Detail = protocol.ProjectTaskWorkSubmitted, " \n " }, nil},
		{"todo with a child", func(w *protocol.ProjectTaskWork) { w.State = protocol.ProjectTaskWorkTodo }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := work
			bad.Revision++
			tc.change(&bad)
			err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{good, bad})
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("invalid batch error = %v, want %v", err, tc.want)
			}
			after, err := os.ReadFile(store.path)
			if err != nil || !bytes.Equal(snapshot, after) || notified.Load() {
				t.Fatalf("invalid batch persisted changes or notified a subscriber: %v", err)
			}
			assertItems(t, store, older)
		})
	}
	if err := store.ImportNodeWork(protocol.NodeID{2}, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatalf("same stable and child IDs on another Node: %v", err)
	}
	if item := nodeTaskItem(t, store, 2); item.Node != (protocol.NodeID{2}) || item.WorkID != work.ID {
		t.Fatalf("Node-scoped second identity = %+v", item)
	}
}

func TestLateNodeWorkPreservesReopenedTaskAndHistory(t *testing.T) {
	for _, start := range []struct {
		name string
		from Status
		to   Status
	}{
		{"return", InReview, InProgress},
		{"reopen", Done, Todo},
	} {
		t.Run(start.name, func(t *testing.T) {
			profile := t.TempDir()
			store := NewStore(profile)
			node, work := protocol.NodeID{1}, nodeTaskFixture()
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
				t.Fatal(err)
			}
			item := nodeTaskItem(t, store, 1)
			item, err := store.Deliver(item.ID, item.Revision, "Human delivery")
			if err != nil {
				t.Fatal(err)
			}
			if start.from == Done {
				item, err = store.Accept(item.ID, item.Revision, "Verified by user")
				if err != nil {
					t.Fatal(err)
				}
				item, err = store.Move(item.ID, item.Revision, start.to)
			} else {
				item, err = store.Return(item.ID, item.Revision, "Add a test")
			}
			if err != nil {
				t.Fatal(err)
			}
			item, err = store.SetProgress(item.ID, item.Revision, "User is checking the next steps")
			if err != nil {
				t.Fatal(err)
			}
			late := work
			late.State, late.Revision, late.Detail = protocol.ProjectTaskWorkNeedsInput, 2, "Late blocker"
			last := late
			last.State, last.Revision, last.Detail = protocol.ProjectTaskWorkSubmitted, 3, "Late delivery"
			if err := NewStore(profile).ImportNodeWork(node, []protocol.ProjectTaskWork{late, last}); err != nil {
				t.Fatal(err)
			}
			actual := nodeTaskItem(t, store, item.ID)
			want := item
			want.Revision, want.WorkRevision = item.Revision+2, last.Revision
			if actual != want || actual.Status != start.to {
				t.Fatalf("late report overrode human decision: got %+v, want %+v", actual, want)
			}
			history, err := store.History(item.ID)
			if err != nil || len(history) < 2 {
				t.Fatalf("history = %+v, %v", history, err)
			}
			if record := history[len(history)-1]; record.Kind != RecordNodeWork || record.WorkState != last.State || record.Text != last.Detail || record.Status != item.Status {
				t.Fatalf("late report was not retained in history: %+v", record)
			}
		})
	}
}

func TestReturnedNodeWorkAcceptsOnlyANewReportTurn(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	original, first := protocol.TurnID{10}, protocol.TurnID{11}
	work.Turn, work.ReportTurn, work.ReportTurnStartedAt = &original, &first, 100
	work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "First delivery"
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	item := nodeTaskItem(t, store, 1)
	if item.Status != InReview || item.WorkTurn != original || item.WorkDeliveryTurn != first {
		t.Fatalf("first delivery provenance = %+v", item)
	}
	returned, err := store.Return(item.ID, item.Revision, "Please modify the tests")
	if err != nil {
		t.Fatal(err)
	}
	history, err := store.History(item.ID)
	if err != nil || len(history) != 2 || history[1].Kind != RecordReturned || history[1].At <= 0 {
		t.Fatalf("return history = %+v, %v", history, err)
	}
	at := history[1].At
	returned, err = store.SetProgress(item.ID, returned.Revision, "Sent follow-up in the work session")
	if err != nil {
		t.Fatal(err)
	}
	stable := returned
	second := protocol.TurnID{12}
	reportedAt, nodeRevision := max(returned.UpdatedAt, at+1000), work.Revision
	report := func(state protocol.ProjectTaskWorkState, turn *protocol.TurnID, startedAt int64, detail string) Item {
		t.Helper()
		nodeRevision++
		update := work
		update.Revision, update.UpdatedAt, update.State, update.Detail = nodeRevision, reportedAt, state, detail
		update.ReportTurn, update.ReportTurnStartedAt = turn, startedAt
		if err := NewStore(profile).ImportNodeWork(node, []protocol.ProjectTaskWork{update}); err != nil {
			t.Fatal(err)
		}
		return nodeTaskItem(t, store, item.ID)
	}
	for _, tc := range []struct {
		name string
		turn *protocol.TurnID
		at   int64
	}{
		{"previous submitter", &first, at + 1},
		{"initial dispatch", &original, at + 1},
		{"old run reports late", new(protocol.TurnID{13}), at - 1},
		{"started at return", &second, at},
		{"missing turn provenance", nil, at + 1},
		{"missing start time", &second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := report(protocol.ProjectTaskWorkSubmitted, tc.turn, tc.at, "Late delivery")
			stable.Revision++
			stable.WorkRevision, stable.UpdatedAt = nodeRevision, reportedAt
			if got != stable {
				t.Fatalf("report overrode the return: got %+v, want %+v", got, stable)
			}
		})
	}
	resumed := report(protocol.ProjectTaskWorkNeedsInput, &second, at+1, "Which fixture should I use?")
	if resumed.Status != InProgress || resumed.ExecutionState != ExecutionStarted || resumed.NeedsInput != "Which fixture should I use?" ||
		resumed.Delivery != work.Detail || resumed.ReviewNote != returned.ReviewNote || resumed.WorkTurn != original || resumed.WorkDeliveryTurn != first {
		t.Fatalf("new turn did not resume work while retaining its prior review: %+v", resumed)
	}
	late := report(protocol.ProjectTaskWorkSubmitted, &first, at-1, "Old report after the new turn started")
	resumed.Revision, resumed.WorkRevision = late.Revision, late.WorkRevision
	if late != resumed {
		t.Fatalf("old run updated the card after it resumed: %+v", late)
	}
	redelivered := report(protocol.ProjectTaskWorkSubmitted, &second, at+1, "Revised tests and results")
	if redelivered.Status != InReview || redelivered.ExecutionState != ExecutionDelivered || redelivered.Delivery != "Revised tests and results" ||
		redelivered.NeedsInput != "" || redelivered.ReviewNote != "" || redelivered.WorkDeliveryTurn != second ||
		redelivered.WorkTurn != original || redelivered.WorkID != work.ID || redelivered.Assignment != *work.Session {
		t.Fatalf("redelivery = %+v", redelivered)
	}
	accepted, err := store.Accept(redelivered.ID, redelivered.Revision, "Verified the revision")
	if err != nil || accepted.Status != Done {
		t.Fatalf("accept redelivery = %+v, %v", accepted, err)
	}
	assertItems(t, NewStore(profile), accepted)
	bad := work
	bad.Revision, bad.Turn = nodeRevision+1, &second
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{bad}); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("changed original dispatch turn: %v", err)
	}
	assertItems(t, store, accepted)
	history, err = store.History(item.ID)
	if err != nil || len(history) < 2 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if lastReport := history[len(history)-2]; lastReport.Kind != RecordNodeWork || lastReport.ReportTurn != second || lastReport.ReportTurnStartedAt != at+1 || lastReport.Text != redelivered.Delivery {
		t.Fatalf("redelivery provenance was not saved: %+v", lastReport)
	}
}

func TestOnlyLatestReturnAuthorizesRedelivery(t *testing.T) {
	for _, key := range []string{"return", "drag instead of return", "drag after return", "reassign", "edit owner", "accept"} {
		t.Run(key, func(t *testing.T) {
			store := NewStore(t.TempDir())
			node, work := protocol.NodeID{1}, nodeTaskFixture()
			work.Turn, work.ReportTurn = new(protocol.TurnID{10}), new(protocol.TurnID{10})
			work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "First delivery"
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
				t.Fatal(err)
			}
			item := nodeTaskItem(t, store, 1)
			var err error
			if key == "drag instead of return" {
				item, err = store.Move(item.ID, item.Revision, InProgress)
			} else {
				item, err = store.Return(item.ID, item.Revision, "Needs revisions")
			}
			if err != nil {
				t.Fatal(err)
			}
			switch key {
			case "drag after return":
				item, err = store.Move(item.ID, item.Revision, Todo)
				if err == nil {
					item, err = store.Move(item.ID, item.Revision, InProgress)
				}
			case "reassign":
				item, err = store.Reassign(item.ID, item.Revision, "role:another")
			case "edit owner":
				item, err = store.Edit(item.ID, item.Revision, Draft{Title: item.Title, Project: item.Project, Owner: "self"})
			case "accept":
				item, err = store.Move(item.ID, item.Revision, InReview)
				if err == nil {
					item, err = store.Accept(item.ID, item.Revision, "Accepted original work")
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			work.Revision++
			work.ReportTurn, work.ReportTurnStartedAt = new(protocol.TurnID{11}), item.UpdatedAt+1
			work.Detail, work.UpdatedAt = "Second delivery", item.UpdatedAt+2
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
				t.Fatal(err)
			}
			got := nodeTaskItem(t, store, item.ID)
			if key == "return" {
				if got.Status != InReview || got.Delivery != work.Detail || got.WorkDeliveryTurn != *work.ReportTurn {
					t.Fatalf("new submission after return = %+v", got)
				}
				return
			}
			item.Revision, item.WorkRevision, item.UpdatedAt = item.Revision+1, work.Revision, work.UpdatedAt
			if got != item {
				t.Fatalf("report undid the last manual decision: got %+v, want %+v", got, item)
			}
		})
	}
}

func TestModelOwnerRequiresExplicitNodeExecution(t *testing.T) {
	store := NewStore(t.TempDir())
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	if _, err := store.Create(Draft{Title: "Manual task", Owner: OwnerModel}); err == nil {
		t.Fatal("manual draft invented a model executor")
	}
	work.ModelExecutor = true
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err == nil {
		t.Fatal("accepted conflicting model and role executors")
	}
	work.Role, work.State = nil, protocol.ProjectTaskWorkQueued
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	queued := nodeTaskItem(t, store, 1)
	if queued.Owner != OwnerModel || queued.WorkExecutor != OwnerModel || queued.Status != Todo || queued.ExecutionState != ExecutionQueued {
		t.Fatalf("queued model execution = %+v", queued)
	}
	work.State, work.Revision = protocol.ProjectTaskWorkInProgress, work.Revision+1
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	started := nodeTaskItem(t, store, queued.ID)
	if started.Owner != OwnerModel || started.WorkExecutor != OwnerModel || started.Status != InProgress || started.ExecutionState != ExecutionStarted {
		t.Fatalf("confirmed model execution = %+v", started)
	}
}

func TestStartIntentSeparatesOldAndNewManualDecisions(t *testing.T) {
	for _, moveAfterSending := range []bool{false, true} {
		name := "new start after reopening"
		if moveAfterSending {
			name = "reopen while start is pending"
		}
		t.Run(name, func(t *testing.T) {
			store := NewStore(t.TempDir())
			node, work := protocol.NodeID{1}, nodeTaskFixture()
			draft := Draft{Title: work.Title, Node: node, Project: work.Project, Owner: "role:" + work.Role.ID.String()}
			item, err := store.Create(draft)
			if err != nil {
				t.Fatal(err)
			}
			reopen := func(i Item) Item {
				t.Helper()
				closed, err := store.Move(i.ID, i.Revision, Done)
				if err != nil {
					t.Fatal(err)
				}
				opened, err := store.Move(closed.ID, closed.Revision, Todo)
				if err != nil {
					t.Fatal(err)
				}
				return opened
			}
			if !moveAfterSending {
				item = reopen(item)
			}
			item, err = store.BeginStart(item.ID, item.Revision, draft, work.ID, nodeTaskStart(node, work))
			if err != nil {
				t.Fatal(err)
			}
			want := InProgress
			if moveAfterSending {
				item = reopen(item)
				want = Todo
			}
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
				t.Fatal(err)
			}
			got := nodeTaskItem(t, store, item.ID)
			if got.Status != want || got.PendingStart != "" || got.Assignment != *work.Session {
				t.Fatalf("start result: status = %q, want %q; item = %+v", got.Status, want, got)
			}
		})
	}
}

func TestBeginAndClearStartRespectOriginalRequest(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	owner := "role:" + work.Role.ID.String()
	draft := Draft{Node: node, Project: work.Project, Owner: owner, Title: "Local task"}
	first, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	wrongReq := nodeTaskStart(node, work)
	wrongReq.Target = protocol.NodeID{2}
	if _, err := store.BeginStart(first.ID, first.Revision, draft, work.ID, wrongReq); err == nil {
		t.Fatal("accepted a request targeting a different Node")
	}
	wrongDraft := draft
	wrongDraft.Owner = "team:" + (protocol.TeamID{1}).String()
	if _, err := store.BeginStart(first.ID, first.Revision, wrongDraft, work.ID, nodeTaskStart(node, work)); err == nil {
		t.Fatal("accepted a request targeting the wrong recipient")
	}
	first, err = store.BeginStart(first.ID, first.Revision, draft, work.ID, nodeTaskStart(node, work))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginStart(second.ID, second.Revision, draft, work.ID, nodeTaskStart(node, work)); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("reserved the same task key for a second card: %v", err)
	}
	if err := NewStore(profile).ClearStart(first.ID, "different outcome"); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, first, second)
	if err := NewStore(profile).ClearStart(first.ID, first.PendingStart); err != nil {
		t.Fatal(err)
	}
	cleared := nodeTaskItem(t, store, first.ID)
	if cleared.PendingStart != "" || cleared.WorkID != (protocol.RequestID{}) || cleared.Owner != owner || cleared.Revision != first.Revision+1 {
		t.Fatalf("definitive failure did not release only the reservation: %+v", cleared)
	}
	work.ID, work.Project = protocol.RequestID{9}, protocol.ProjectID{7}
	draft.Project = work.Project
	retried, err := store.BeginStart(first.ID, cleared.Revision, draft, work.ID, nodeTaskStart(node, work))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearStart(first.ID, first.PendingStart); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, retried, second)
}

func TestProjectlessNodeTodoCanBindItsFirstProject(t *testing.T) {
	for _, path := range []string{"Bot dispatch", "Desktop start", "Desktop edit", "Desktop claim"} {
		t.Run(path, func(t *testing.T) {
			profile := t.TempDir()
			store := NewStore(profile)
			node, execution := protocol.NodeID{1}, nodeTaskFixture()
			execution.Source = new(protocol.SessionID{8})
			execution.State, execution.Revision = protocol.ProjectTaskWorkQueued, 3
			todo := execution
			todo.Project, todo.Worktree, todo.Session = protocol.ProjectID{}, protocol.WorktreeID{}, nil
			todo.State, todo.Revision = protocol.ProjectTaskWorkTodo, 1
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{todo}); err != nil {
				t.Fatal(err)
			}
			card := nodeTaskItem(t, store, 1)
			draft := Draft{Title: card.Title, Node: node, Project: execution.Project, Owner: card.Owner}
			var err error
			switch path {
			case "Desktop start":
				card, err = store.BeginStart(card.ID, card.Revision, draft, todo.ID, nodeTaskStart(node, execution))
			case "Desktop edit":
				card, err = store.Edit(card.ID, card.Revision, draft)
			case "Desktop claim":
				card, err = store.Claim(card.ID, card.Revision, execution.Project)
			}
			if err != nil {
				t.Fatal(err)
			}
			if path != "Bot dispatch" {
				if card.Project != execution.Project || card.WorkID != todo.ID || card.Assignment != (protocol.SessionID{}) {
					t.Fatalf("first project selection changed work identity: %+v", card)
				}
				other := execution
				other.Project = protocol.ProjectID{9}
				if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{other}); !errors.Is(err, ErrExecutionProjectLocked) {
					t.Fatalf("conflicting promotion = %v", err)
				}
				wrongDraft := draft
				wrongDraft.Project = other.Project
				if _, err := store.Edit(card.ID, card.Revision, wrongDraft); !errors.Is(err, ErrExecutionProjectLocked) {
					t.Fatalf("changed selected project = %v", err)
				}
				assertItems(t, store, card)
			}
			if path == "Desktop edit" {
				oldTodo := todo
				oldTodo.Revision++
				if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{oldTodo}); err != nil {
					t.Fatal(err)
				}
				card.Revision++
				card.WorkRevision = oldTodo.Revision
				assertItems(t, store, card)
			}
			// Replay the unassigned snapshot on both sides of the promotion.
			if err := NewStore(profile).ImportNodeWork(node, []protocol.ProjectTaskWork{todo, execution, todo}); err != nil {
				t.Fatal(err)
			}
			promoted := nodeTaskItem(t, store, card.ID)
			if promoted.Project != execution.Project || promoted.WorkID != todo.ID || promoted.WorkRevision != execution.Revision ||
				promoted.Assignment != *execution.Session || promoted.PendingStart != "" || promoted.Revision != card.Revision+1 {
				t.Fatalf("promotion did not preserve the original card: %+v", promoted)
			}
			if path != "Desktop claim" && (promoted.Status != Todo || promoted.ExecutionState != ExecutionQueued) {
				t.Fatalf("a queued run was treated as started: %+v", promoted)
			}
			draft.Project, draft.Owner = protocol.ProjectID{}, promoted.Owner
			if _, err := store.Edit(promoted.ID, promoted.Revision, draft); !errors.Is(err, ErrExecutionProjectLocked) {
				t.Fatalf("cleared the execution's project = %v", err)
			}
			assertItems(t, store, promoted)
		})
	}
}

func TestExistingExecutionCannotAcquireADifferentProject(t *testing.T) {
	for _, existingProject := range []protocol.ProjectID{{}, {9}} {
		t.Run(existingProject.String(), func(t *testing.T) {
			store := NewStore(t.TempDir())
			node, work := protocol.NodeID{1}, nodeTaskFixture()
			work.Source = new(protocol.SessionID{8})
			if err := store.ImportAssignments([]Assignment{{
				Node: node, Project: existingProject, Session: *work.Source, Child: *work.Session, Title: "Existing execution",
			}}); err != nil {
				t.Fatal(err)
			}
			card := nodeTaskItem(t, store, 1)
			if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); !errors.Is(err, ErrExecutionProjectLocked) {
				t.Fatalf("incompatible project on an existing execution = %v", err)
			}
			assertItems(t, store, card)
		})
	}
}

func TestBotTodoStableKeySurvivesFailedStartAndStaleTodo(t *testing.T) {
	store := NewStore(t.TempDir())
	node, work := protocol.NodeID{1}, nodeTaskFixture()
	child := work.Session
	work.Session, work.Source, work.State = nil, new(protocol.SessionID{8}), protocol.ProjectTaskWorkTodo
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	item := nodeTaskItem(t, store, 1)
	draft := Draft{Node: node, Project: work.Project, Owner: item.Owner}
	first, err := store.BeginStart(item.ID, item.Revision, draft, work.ID, nodeTaskStart(node, work))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ClearStart(first.ID, first.PendingStart); err != nil {
		t.Fatal(err)
	}
	item = nodeTaskItem(t, store, 1)
	if item.WorkID != work.ID || item.WorkRevision != work.Revision || item.PendingStart != "" {
		t.Fatalf("clearing a failed request discarded confirmed Bot work: %+v", item)
	}
	pending, err := store.BeginStart(item.ID, item.Revision, draft, work.ID, nodeTaskStart(node, work))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, pending)
	queued := work
	queued.Session, queued.State, queued.Revision = child, protocol.ProjectTaskWorkQueued, work.Revision+1
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{queued, work}); err != nil {
		t.Fatal(err)
	}
	item = nodeTaskItem(t, store, 1)
	if item.PendingStart != "" || item.Assignment != *child || item.Session != *work.Source || item.Status != Todo || item.ExecutionState != ExecutionQueued || item.Revision != pending.Revision+1 {
		t.Fatalf("queued Bot task was duplicated or overwritten by its old Todo: %+v", item)
	}
	assertItems(t, store, item)
}
