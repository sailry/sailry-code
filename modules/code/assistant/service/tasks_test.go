package assistant

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestManualTaskPersistsWorkflowAndHistory(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	item, err := store.Create(Draft{
		Title: "  Check the release  ", Description: " Read the build logs.\nReport unexpected output. ",
		AcceptanceCriteria: []string{" Installation succeeds. "}, Owner: " self ", Target: "legacy target",
	})
	if err != nil {
		t.Fatal(err)
	}
	if item.Title != "Check the release" || item.Description != "Read the build logs.\nReport unexpected output." ||
		item.AcceptanceCriteria != "Installation succeeds." || item.Owner != "self" || item.Status != Todo {
		t.Fatalf("created task = %+v", item)
	}
	move := func(id, revision uint64) (Item, error) { return store.Move(id, revision, InProgress) }
	textAction := func(action func(uint64, uint64, string) (Item, error), text string) func(uint64, uint64) (Item, error) {
		return func(id, revision uint64) (Item, error) { return action(id, revision, text) }
	}
	steps := []struct {
		action         func(uint64, uint64) (Item, error)
		kind           TaskRecordKind
		status         Status
		text           string
		delivery, note string
	}{
		{move, RecordMoved, InProgress, "", "", ""},
		{textAction(store.SetProgress, "  Read the first log.  "), RecordProgress, InProgress, "Read the first log.", "", ""},
		{textAction(store.Reassign, "role:reviewer"), RecordReassigned, InProgress, "", "", ""},
		{textAction(store.Deliver, "First report"), RecordDelivered, InReview, "First report", "First report", ""},
		{textAction(store.Return, "Check installation"), RecordReturned, InProgress, "Check installation", "First report", "Check installation"},
		{textAction(store.Deliver, "Updated report"), RecordDelivered, InReview, "Updated report", "Updated report", ""},
		{textAction(store.Accept, "Verified"), RecordAccepted, Done, "Verified", "Updated report", "Verified"},
	}
	original := item
	for i, step := range steps {
		previous := item
		item, err = step.action(item.ID, item.Revision)
		if err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
		if item.ID != previous.ID || item.Revision != previous.Revision+1 || item.Status != step.status ||
			item.Delivery != step.delivery || item.ReviewNote != step.note || item.UpdatedAt < previous.UpdatedAt {
			t.Fatalf("step %d: item = %+v", i+1, item)
		}
		if _, err := step.action(item.ID, previous.Revision); !errors.Is(err, ErrRevisionConflict) {
			t.Fatalf("step %d: replay with stale revision = %v", i+1, err)
		}
	}
	if item.Owner != "role:reviewer" || item.Progress != "Read the first log." || item.Description != original.Description ||
		item.AcceptanceCriteria != original.AcceptanceCriteria || item.Target != original.Target || item.CreatedAt != original.CreatedAt {
		t.Fatalf("workflow lost task metadata: %+v", item)
	}
	if _, err := store.Return(item.ID, item.Revision, "already accepted"); err == nil {
		t.Fatal("returned an accepted task without reopening it")
	}
	other := NewStore(profile)
	assertItems(t, other, item)
	history, err := other.History(item.ID)
	if err != nil || len(history) != len(steps)+1 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if history[0].Kind != RecordCreated || history[0].Owner != "self" {
		t.Fatalf("creation record = %+v", history[0])
	}
	for i, step := range steps {
		record := history[i+1]
		if record.ItemID != item.ID || record.Revision != uint64(i+2) || record.Kind != step.kind || record.Text != step.text || record.At <= 0 {
			t.Fatalf("record %d = %+v", i+1, record)
		}
	}
}

func TestManualStartRequiresPrimaryOwner(t *testing.T) {
	store := NewStore(t.TempDir())
	item, err := store.Create(Draft{Title: "Task", Target: "team:discussion"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Move(item.ID, item.Revision, InProgress); !errors.Is(err, ErrOwnerRequired) {
		t.Fatalf("start with a discussion recipient but no owner = %v", err)
	}
	if _, err := store.Reassign(item.ID, item.Revision, "role:"); err == nil {
		t.Fatal("accepted an invalid owner key")
	}
	assertItems(t, store, item)
	started, err := store.MoveOwned(item.ID, item.Revision, InProgress, "team:ops")
	if err != nil || started.Status != InProgress || started.Owner != "team:ops" || started.Revision != item.Revision+1 {
		t.Fatalf("manual start = %+v, %v", started, err)
	}
	if _, err := store.MoveOwned(started.ID, item.Revision, Todo, ""); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale owned move = %v", err)
	}
	if _, err := store.MoveOwned(started.ID, started.Revision, InProgress, ""); !errors.Is(err, ErrOwnerRequired) {
		t.Fatalf("clear owner via MoveOwned = %v", err)
	}
	if _, err := store.Reassign(started.ID, started.Revision, ""); !errors.Is(err, ErrOwnerRequired) {
		t.Fatalf("clear owner via Reassign = %v", err)
	}
	assertItems(t, store, started)
	stopped, err := store.MoveOwned(started.ID, started.Revision, Todo, "")
	if err != nil || stopped.Status != Todo || stopped.Owner != "" || stopped.Revision != started.Revision+1 {
		t.Fatalf("stop with unassign = %+v, %v", stopped, err)
	}
}

func TestTaskEditIsAtomicAndKeepsExecutionProject(t *testing.T) {
	store := NewStore(t.TempDir())
	a := Assignment{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Session: protocol.SessionID{3}, Child: protocol.SessionID{4}}
	item, err := store.Create(Draft{Title: "Initial", Node: a.Node, Target: "original"})
	if err != nil {
		t.Fatal(err)
	}
	draft := Draft{Title: " Edit ", Description: "More detail", AcceptanceCriteria: []string{"Checked"}, Owner: "self", Project: a.Project, Node: protocol.NodeID{9}}
	edited, err := store.Edit(item.ID, item.Revision, draft)
	if err != nil || edited.Revision != item.Revision+1 || edited.Title != "Edit" || edited.Description != draft.Description ||
		!slices.Equal(edited.AcceptanceCriteria.Items(), draft.AcceptanceCriteria) || edited.Owner != draft.Owner || edited.Project != a.Project ||
		edited.Node != a.Node || edited.Target != item.Target || edited.Status != Todo {
		t.Fatalf("edited = %+v, %v", edited, err)
	}
	linked, err := store.LinkAssignment(edited.ID, edited.Revision, a)
	if err != nil {
		t.Fatal(err)
	}
	started, err := store.Move(linked.ID, linked.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	draft.Title, draft.Project = "Unexpected update", protocol.ProjectID{8}
	if _, err := store.Edit(started.ID, started.Revision, draft); !errors.Is(err, ErrExecutionProjectLocked) {
		t.Fatalf("changed execution project: %v", err)
	}
	draft.Project, draft.Owner = a.Project, ""
	if _, err := store.Edit(started.ID, started.Revision, draft); !errors.Is(err, ErrOwnerRequired) {
		t.Fatalf("cleared the in-progress owner: %v", err)
	}
	assertItems(t, store, started)
	draft.Owner = "role:reviewer"
	if _, err := store.Edit(started.ID, started.Revision-1, draft); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale edit = %v", err)
	}
	got, err := store.Edit(started.ID, started.Revision, draft)
	if err != nil || got.Assignment != a.Child || got.Session != a.Session || got.Project != a.Project || got.Revision != started.Revision+1 || got.Owner != draft.Owner {
		t.Fatalf("reassigned while editing = %+v, %v", got, err)
	}
}

func TestLinkAssignmentRetainsCardAndReservesOldDispatch(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	a := Assignment{Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Session: protocol.SessionID{3}, Child: protocol.SessionID{4}, Title: "Dispatched work", Target: "role:executor"}
	original, err := store.Create(Draft{Title: "User task", Node: a.Node, Project: a.Project, Session: protocol.SessionID{5}, Target: "Original discussion", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := store.LinkAssignment(original.ID, original.Revision, a)
	if err != nil {
		t.Fatal(err)
	}
	want := original
	want.Revision, want.UpdatedAt = original.Revision+1, linked.UpdatedAt
	want.Session, want.Assignment, want.ExecutionState = a.Session, a.Child, ExecutionLinked
	if linked != want {
		t.Fatalf("linked = %+v; want %+v", linked, want)
	}
	if got, err := store.LinkAssignment(linked.ID, linked.Revision, a); err != nil || got != linked {
		t.Fatalf("replayed link = %+v, %v", got, err)
	}
	if err := NewStore(profile).ImportAssignments([]Assignment{a, a}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, store, linked)
	reassigned, err := store.Reassign(linked.ID, linked.Revision, "team:new-owner")
	if err != nil || reassigned.Assignment != a.Child {
		t.Fatalf("reassigned = %+v, %v", reassigned, err)
	}
	b := a
	b.Session, b.Child = protocol.SessionID{6}, protocol.SessionID{7}
	relinked, err := store.LinkAssignment(reassigned.ID, reassigned.Revision, b)
	if err != nil || relinked.Owner != "team:new-owner" || relinked.Assignment != b.Child || relinked.WorkExecutor != "" {
		t.Fatalf("relinked = %+v, %v", relinked, err)
	}
	if _, err := store.LinkAssignment(relinked.ID, relinked.Revision, a); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("retired link error = %v", err)
	}
	if err := NewStore(profile).ImportAssignments([]Assignment{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: 1, State: ExecutionStarted}); err != nil {
		t.Fatal(err)
	}
	assertItems(t, NewStore(profile), relinked)
	history, err := store.History(relinked.ID)
	if err != nil || len(history) != 4 {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if history[1].Kind != RecordExecutionLinked || history[1].PreviousSession != original.Session || history[1].Assignment != a.Child ||
		history[3].Kind != RecordExecutionLinked || history[3].PreviousAssignment != a.Child || history[3].Assignment != b.Child {
		t.Fatalf("linked execution history = %+v", history)
	}
	other, err := store.Create(Draft{Title: "Different task", Node: a.Node, Project: a.Project})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.LinkAssignment(other.ID, other.Revision, b); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("link to another card = %v", err)
	}
	if _, err := store.LinkAssignment(other.ID, other.Revision, a); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("link retired dispatch to another card = %v", err)
	}
	assertItems(t, store, relinked, other)
}

func TestExecutionStatesAreDistinctAndOrdered(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	a := Assignment{Node: protocol.NodeID{1}, Session: protocol.SessionID{2}, Child: protocol.SessionID{3}, Title: "Work"}
	if err := store.ImportAssignments([]Assignment{a}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("imported items = %+v, %v", items, err)
	}
	if _, err := store.Reassign(items[0].ID, items[0].Revision, "self"); err != nil {
		t.Fatal(err)
	}
	apply := func(sequence uint64, state ExecutionState, text string) Item {
		t.Helper()
		handle := NewStore(profile)
		if err := handle.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: sequence, State: state, Text: text}); err != nil {
			t.Fatal(err)
		}
		items, err := store.List()
		if err != nil || len(items) != 1 {
			t.Fatalf("items = %+v, %v", items, err)
		}
		return items[0]
	}
	if err := store.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: 9, State: ExecutionDelivered, Text: " \n "}); err == nil {
		t.Fatal("accepted an empty delivery")
	}
	started := apply(10, ExecutionStarted, "")
	if started.Status != InProgress || started.ExecutionState != ExecutionStarted {
		t.Fatalf("started = %+v", started)
	}
	ended := apply(12, ExecutionTurnEnded, "A routine reply")
	if ended.Status != InProgress || ended.ExecutionState != ExecutionTurnEnded || ended.Delivery != "" {
		t.Fatalf("single turn end = %+v", ended)
	}
	if got := apply(12, ExecutionDelivered, "Duplicate"); got != ended {
		t.Fatalf("duplicate event changed the task: %+v", got)
	}
	if got := apply(11, ExecutionStarted, "Stale"); got != ended {
		t.Fatalf("stale event changed the task: %+v", got)
	}
	if next := apply(13, ExecutionStarted, "Another turn"); next.Status != InProgress || next.ExecutionState != ExecutionStarted {
		t.Fatalf("next turn did not remain in progress: %+v", next)
	}
	delivered := apply(14, ExecutionDelivered, "  Explicit handoff.  ")
	if delivered.Status != InReview || delivered.ExecutionState != ExecutionDelivered || delivered.Delivery != "Explicit handoff." {
		t.Fatalf("explicit delivery = %+v", delivered)
	}
	if got := apply(15, ExecutionTurnEnded, "Another reply"); got != delivered {
		t.Fatalf("end event replaced the delivery: %+v", got)
	}
	history, err := store.History(delivered.ID)
	if err != nil {
		t.Fatal(err)
	}
	var observed []uint64
	for _, record := range history {
		if record.Kind == RecordExecutionEvent {
			observed = append(observed, record.Sequence)
		}
	}
	if want := []uint64{10, 12, 13, 14}; !slices.Equal(observed, want) {
		t.Fatalf("recorded events = %v; want %v", observed, want)
	}
}

func TestExecutionDoesNotTreatDiscussionTargetAsAnOwner(t *testing.T) {
	store := NewStore(t.TempDir())
	a := Assignment{Node: protocol.NodeID{1}, Session: protocol.SessionID{2}, Child: protocol.SessionID{3}, Title: "Work", Target: "group:00112233445566778899aabbccddeeff"}
	if err := store.ImportAssignments([]Assignment{a}); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: 1, State: ExecutionStarted}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	item := items[0]
	if item.Owner != "" || item.Status != Todo || item.ExecutionState != ExecutionStarted || item.Target != a.Target {
		t.Fatalf("an observed run used the coordination target as an owner: %+v", item)
	}
}

func TestExecutionForNodeWorkWithoutSourceSession(t *testing.T) {
	store := NewStore(t.TempDir())
	item := Item{
		ID: 1, Revision: 2, Title: "Desktop task", Status: Todo, Owner: "self",
		Node: protocol.NodeID{1}, Project: protocol.ProjectID{2}, Assignment: protocol.SessionID{3},
		WorkID: protocol.RequestID{4}, WorkRevision: 1, ExecutionState: ExecutionLinked,
	}
	fixture, err := json.Marshal(storeData{Version: storeVersion, Items: []Item{item}, Records: []TaskRecord{
		{ItemID: item.ID, Revision: 1, Kind: RecordStartIntent},
		{ItemID: item.ID, Revision: 2, Kind: RecordNodeWork, Assignment: item.Assignment},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.path, fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	event := ExecutionEvent{Node: item.Node, Child: item.Assignment, Sequence: 1, State: ExecutionStarted}
	if err := store.ApplyExecutionEvent(event); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if got := items[0]; got.Status != InProgress || got.WorkID != item.WorkID || got.Session != (protocol.SessionID{}) || got.Revision != item.Revision+1 {
		t.Fatalf("started source-less Node work = %+v", got)
	}
}

func TestLateExecutionCannotReverseManualReturn(t *testing.T) {
	profile := t.TempDir()
	desktop, node := NewStore(profile), NewStore(profile)
	a := Assignment{Node: protocol.NodeID{1}, Session: protocol.SessionID{2}, Child: protocol.SessionID{3}}
	item, err := desktop.Create(Draft{Title: "Work", Owner: "self"})
	if err != nil {
		t.Fatal(err)
	}
	item, err = desktop.LinkAssignment(item.ID, item.Revision, a)
	if err != nil {
		t.Fatal(err)
	}
	if err := node.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: 1, State: ExecutionStarted}); err != nil {
		t.Fatal(err)
	}
	if _, err := desktop.SetProgress(item.ID, item.Revision, "stale write"); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("manual write after node change = %v", err)
	}
	items, err := desktop.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	delivered, err := desktop.Deliver(items[0].ID, items[0].Revision, "User delivery")
	if err != nil {
		t.Fatal(err)
	}
	returned, err := desktop.Return(delivered.ID, delivered.Revision, "Still missing the tests")
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(profile)
	if err := reopened.ApplyExecutionEvent(ExecutionEvent{Node: a.Node, Child: a.Child, Sequence: 2, State: ExecutionDelivered, Text: "Late automatic delivery"}); err != nil {
		t.Fatal(err)
	}
	items, err = desktop.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	got := items[0]
	if got.Status != returned.Status || got.Delivery != returned.Delivery || got.ReviewNote != returned.ReviewNote {
		t.Fatalf("late execution reversed the return: got %+v; returned %+v", got, returned)
	}
}
