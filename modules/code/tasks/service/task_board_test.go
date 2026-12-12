package tasks

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestProjectTaskCardUsesBoardAndKeepsItsExecutionOnOwnerChange(t *testing.T) {
	profile := t.TempDir()
	board, bot := NewStore(profile), NewStore(profile)
	node, otherNode := protocol.NodeID{1}, protocol.NodeID{2}
	project, otherProject := protocol.ProjectID{3}, protocol.ProjectID{4}
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	ctx := t.Context()
	created, err := bot.CreateProjectTaskCard(ctx, node, protocol.CreateProjectTodoInput{
		Project: project, Title: "Check migration", Message: "Verify database migration", AcceptanceCriteria: []string{"Report the outcome"}, Human: true,
	})
	if err != nil || created.Status != Todo || created.Owner != "self" || created.Executor != "" || created.Work == (protocol.RequestID{}) {
		t.Fatalf("added card = %+v, %v", created, err)
	}
	original := nodeTaskItem(t, board, created.Item)
	if original.Assignment != (protocol.SessionID{}) || original.WorkRevision != 0 || original.PendingStart != "" {
		t.Fatalf("a card must not start execution: %+v", original)
	}
	if ok, err := bot.CheckProjectTaskStart(ctx, node, project, created.Work); err != nil || !ok {
		t.Fatalf("approved start cannot discover the card: %v, %v", ok, err)
	}
	if ok, err := bot.CheckProjectTaskStart(ctx, node, otherProject, created.Work); ok || !errors.Is(err, errProjectTaskUnavailable) {
		t.Fatalf("wrong project accepted the work ID: %v, %v", ok, err)
	}

	parent, child, turn := protocol.SessionID{6}, protocol.SessionID{7}, protocol.TurnID{8}
	work := protocol.ProjectTaskWork{
		ID: created.Work, Project: project, Role: &role, Title: created.Title, Message: created.Message,
		Source: &parent, Session: &child, Turn: &turn, State: protocol.ProjectTaskWorkInProgress, Revision: 1,
		CreatedAt: original.CreatedAt, UpdatedAt: original.UpdatedAt,
	}
	if err := board.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	before := nodeTaskItem(t, board, created.Item)
	wantExecutor := "role:" + role.ID.String()
	if before.WorkExecutor != wantExecutor || before.Owner != "self" || before.Assignment != child {
		t.Fatalf("projection did not reuse the card: %+v", before)
	}

	edit := protocol.AssignProjectTaskOwnerInput{Project: project, Item: before.ID, Revision: before.Revision, Role: &role}
	// Scope errors do not expose whether a task exists or its revision.
	wrong := edit
	wrong.Project, wrong.Revision = otherProject, 1
	if _, err := bot.AssignProjectTaskOwner(ctx, node, wrong); !errors.Is(err, errProjectTaskUnavailable) {
		t.Fatalf("cross-project edit returned %v", err)
	}
	if _, err := bot.AssignProjectTaskOwner(ctx, otherNode, edit); !errors.Is(err, errProjectTaskUnavailable) {
		t.Fatalf("cross-Node edit returned %v", err)
	}
	wrong.Project = project
	if _, err := bot.AssignProjectTaskOwner(ctx, node, wrong); !hasTaskBoardFault(err, protocol.ErrorCodeConflict) {
		t.Fatalf("stale revision returned %v", err)
	}
	wrong = edit
	wrong.Human = true
	if _, err := bot.AssignProjectTaskOwner(ctx, node, wrong); !hasTaskBoardFault(err, protocol.ErrorCodeInvalidRequest) {
		t.Fatalf("ambiguous recipient returned %v", err)
	}

	changed, err := bot.AssignProjectTaskOwner(ctx, node, edit)
	if err != nil || changed.Owner != wantExecutor || changed.Executor != wantExecutor || changed.Revision != before.Revision+1 {
		t.Fatalf("role assignment = %+v, %v", changed, err)
	}
	edit.Revision, edit.Role, edit.Human = changed.Revision, nil, true
	changed, err = bot.AssignProjectTaskOwner(ctx, node, edit)
	if err != nil || changed.Owner != "self" || changed.Executor != wantExecutor {
		t.Fatalf("human assignment = %+v, %v", changed, err)
	}
	after := nodeTaskItem(t, board, before.ID)
	want := before
	want.Revision, want.UpdatedAt = before.Revision+2, after.UpdatedAt
	if after != want {
		t.Fatalf("owner changes modified execution or other card fields: got %+v, want %+v", after, want)
	}
}

func TestProjectTaskCardKeepsWorkIDAfterFailedBoardStart(t *testing.T) {
	board, ctx := NewStore(t.TempDir()), t.Context()
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	role := protocol.RoleReference{ID: [16]byte{3}, Revision: 1}
	card, err := board.CreateProjectTaskCard(ctx, node, protocol.CreateProjectTodoInput{Project: project, Title: "Task", Message: "Brief"})
	if err != nil {
		t.Fatal(err)
	}
	work := protocol.ProjectTaskWork{ID: card.Work, Project: project, Worktree: protocol.WorktreeID{4}, Role: &role, Title: card.Title, Message: card.Message}
	pending, err := board.BeginStart(card.Item, card.Revision, Draft{Node: node, Project: project, Owner: "role:" + role.ID.String()}, card.Work, nodeTaskStart(node, work))
	if err != nil || pending.PendingStart == "" {
		t.Fatalf("could not reserve start: %+v, %v", pending, err)
	}
	if err := board.ClearStart(card.Item, pending.PendingStart); err != nil {
		t.Fatal(err)
	}
	if ok, err := board.CheckProjectTaskStart(ctx, node, project, card.Work); err != nil || !ok {
		t.Fatalf("failed start lost the original work ID: %v, %v", ok, err)
	}
}

func TestReadProjectTaskCardsScopesIDsAndPagination(t *testing.T) {
	board := NewStore(t.TempDir())
	ctx := t.Context()
	node, otherNode := protocol.NodeID{1}, protocol.NodeID{2}
	project, otherProject := protocol.ProjectID{3}, protocol.ProjectID{4}
	create := func(node protocol.NodeID, project protocol.ProjectID) Item {
		t.Helper()
		item, err := board.Create(Draft{Node: node, Project: project, Title: "Task"})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	older := create(node, project)
	other := create(node, otherProject)
	create(otherNode, project)
	newer := create(node, project)
	one := uint16(1)
	in := protocol.ReadProjectTaskInput{Project: &project, Limit: &one}
	page, err := board.ReadProjectTaskCards(ctx, node, in)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].Item != newer.ID || page.NextBefore == nil {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	in.Before = page.NextBefore
	page, err = board.ReadProjectTaskCards(ctx, node, in)
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].Item != older.ID || page.NextBefore != nil {
		t.Fatalf("second page = %+v, %v", page, err)
	}
	in = protocol.ReadProjectTaskInput{Project: &project, Item: &other.ID}
	if _, err := board.ReadProjectTaskCards(ctx, node, in); !errors.Is(err, errProjectTaskUnavailable) {
		t.Fatalf("cross-project task read returned %v", err)
	}
}

func TestReadProjectTaskCardsAfterFinishedItemRemoval(t *testing.T) {
	board := NewStore(t.TempDir())
	ctx := t.Context()
	node, project := protocol.NodeID{1}, protocol.ProjectID{2}
	var items []Item
	for _, title := range []string{"Archived", "In progress", "Newest"} {
		item, err := board.Create(Draft{Node: node, Project: project, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	if _, err := board.Move(items[0].ID, items[0].Revision, Cancelled); err != nil {
		t.Fatal(err)
	}
	if _, _, err := board.DeleteFinishedItems([]uint64{items[0].ID}); err != nil {
		t.Fatal(err)
	}
	read := func(id *uint64, before *string) (ProjectTaskCards, error) {
		limit := uint16(1)
		return board.ReadProjectTaskCards(ctx, node, protocol.ReadProjectTaskInput{
			Project: &project, Item: id, Before: before, Limit: &limit,
		})
	}
	if _, err := read(&items[0].ID, nil); !errors.Is(err, errProjectTaskUnavailable) {
		t.Errorf("deleted card returned %v", err)
	}
	card, err := read(&items[1].ID, nil)
	if err != nil || len(card.Tasks) != 1 || card.Tasks[0].Item != items[1].ID {
		t.Errorf("remaining card = %+v, %v", card, err)
	}
	first, err := read(nil, nil)
	if err != nil || len(first.Tasks) != 1 || first.Tasks[0].Item != items[2].ID || first.NextBefore == nil {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := read(nil, first.NextBefore)
	if err != nil || len(second.Tasks) != 1 || second.Tasks[0].Item != items[1].ID || second.NextBefore != nil {
		t.Errorf("next page = %+v, %v", second, err)
	}
}

func hasTaskBoardFault(err error, code protocol.ErrorCode) bool {
	var fault *protocol.Fault
	return errors.As(err, &fault) && fault.Code == code
}

func TestContactExecutorUsesConfirmedDispatchIdentity(t *testing.T) {
	owner, executor := "role:current-owner", "team:original-executor"
	for _, tc := range []struct {
		item Item
		want string
	}{
		{Item{Owner: owner}, owner},
		{Item{Owner: owner, Assignment: protocol.SessionID{1}, WorkExecutor: executor}, executor},
		// Linked legacy conversations can lack a confirmed executor. The owner
		// label may already have changed since dispatch.
		{Item{Owner: owner, Assignment: protocol.SessionID{1}}, ""},
	} {
		if got := tc.item.ContactExecutor(); got != tc.want {
			t.Errorf("contact for %+v = %q, want %q", tc.item, got, tc.want)
		}
	}
}

func TestReopenCancelledCardRetiresOldWorkAndSyncsCleanly(t *testing.T) {
	profile := t.TempDir()
	store := NewStore(profile)
	ctx := t.Context()
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	source := protocol.SessionID{3}
	child1, child2 := protocol.SessionID{4}, protocol.SessionID{5}
	turn1, turn2 := protocol.TurnID{6}, protocol.TurnID{7}
	work1ID, work2ID := protocol.RequestID{8}, protocol.RequestID{9}
	role := protocol.RoleReference{ID: [16]byte{10}, Revision: 1}

	work1Rev1 := protocol.ProjectTaskWork{
		ID: work1ID, Revision: 1, Project: project, Title: "Audit project", Message: "Audit",
		Source: &source, Session: &child1, Turn: &turn1, Role: &role,
		Worktree: protocol.WorktreeID{11}, Branch: "task/old", ManagedWorktree: true,
		State: protocol.ProjectTaskWorkQueued, CreatedAt: 100, UpdatedAt: 100,
	}
	work1Rev2 := work1Rev1
	work1Rev2.Revision = 2
	work1Rev2.State = protocol.ProjectTaskWorkInProgress
	work1Rev2.Detail = "Scanning"
	work1Rev2.UpdatedAt = 200

	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work1Rev1, work1Rev2}); err != nil {
		t.Fatalf("initial ImportNodeWork: %v", err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("List = (%d, %v), want 1", len(items), err)
	}
	cancelled, err := store.Move(items[0].ID, items[0].Revision, Cancelled)
	if err != nil || cancelled.Status != Cancelled {
		t.Fatalf("Move(Cancelled) = (%+v, %v)", cancelled, err)
	}

	// Passing the retired work ID explicitly returns a recoverable invalid_request.
	if _, err := store.CheckProjectTaskCardStart(ctx, node, project, cancelled.ID, cancelled.Revision, &work1ID); !hasTaskBoardFault(err, protocol.ErrorCodeInvalidRequest) {
		t.Fatalf("CheckProjectTaskCardStart(with old task) = %v, want invalid_request", err)
	}
	// Omitting task ID allows reopening onto a fresh execution work.
	boundID, err := store.CheckProjectTaskCardStart(ctx, node, project, cancelled.ID, cancelled.Revision, nil)
	if err != nil || boundID != (protocol.RequestID{}) {
		t.Fatalf("CheckProjectTaskCardStart(reopen) = (%v, %v), want (zero, nil)", boundID, err)
	}

	work2Rev1 := protocol.ProjectTaskWork{
		ID: work2ID, Revision: 1, Project: project, Title: "Audit project", Message: "Audit again",
		Source: &source, Session: &child2, Turn: &turn2, Role: &role,
		Worktree: protocol.WorktreeID{12}, Branch: "task/restarted", ManagedWorktree: true,
		State: protocol.ProjectTaskWorkQueued, CreatedAt: 300, UpdatedAt: 300,
	}
	changed, err := store.BindProjectTaskCardStart(ctx, node, project, cancelled.ID, cancelled.Revision, work2Rev1)
	if err != nil || !changed {
		t.Fatalf("BindProjectTaskCardStart(reopen) = (%v, %v), want (true, nil)", changed, err)
	}

	// Reload from disk (bypassing cache) and import BOTH retired work1 and active work2.
	storeLockFor(filepath.Join(profile, storeFilename)).hasCache = false
	reloaded := NewStore(profile)
	work2Rev2 := work2Rev1
	work2Rev2.Revision = 2
	work2Rev2.State = protocol.ProjectTaskWorkSubmitted
	work2Rev2.Detail = "Audit complete"
	work2Rev2.UpdatedAt = 400

	if err := reloaded.ImportNodeWork(node, []protocol.ProjectTaskWork{work1Rev2, work2Rev2}); err != nil {
		t.Fatalf("ImportNodeWork with retired + active work failed: %v", err)
	}
	items, err = reloaded.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("List after reopen sync = (%d, %v), want 1 (no duplicate card)", len(items), err)
	}
	got := items[0]
	if got.WorkID != work2ID || got.Assignment != child2 || got.WorkRevision != 2 || got.Status != InReview || got.Delivery != "Audit complete" {
		t.Fatalf("reopened item = %+v, want work2/child2/rev2/InReview", got)
	}
	if got.Worktree != work2Rev1.Worktree || got.Branch != work2Rev1.Branch || !got.ManagedWorktree {
		t.Fatalf("reopened checkout = %v %q managed=%t", got.Worktree, got.Branch, got.ManagedWorktree)
	}
	if changed, err := reloaded.BindProjectTaskCardStart(ctx, node, project, got.ID, cancelled.Revision, work2Rev1); err != nil || changed {
		t.Fatalf("replayed binding = %t, %v", changed, err)
	}

	// Integrity check: an unrelated work ID still cannot hijack the retired child session.
	hijack := work1Rev2
	hijack.ID = protocol.RequestID{99}
	if err := reloaded.ImportNodeWork(node, []protocol.ProjectTaskWork{hijack}); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("hijack retired child = %v, want ErrAssignmentConflict", err)
	}
	// Integrity check: retired work ID still cannot switch to a different session.
	mutated := work1Rev2
	otherChild := protocol.SessionID{99}
	mutated.Session = &otherChild
	if err := reloaded.ImportNodeWork(node, []protocol.ProjectTaskWork{mutated}); !errors.Is(err, ErrAssignmentConflict) {
		t.Fatalf("mutated retired work = %v, want ErrAssignmentConflict", err)
	}
}

func TestStoreHealsReopenedCardWithStaleWorkRevisionAndExecutionState(t *testing.T) {
	profile := t.TempDir()
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	source := protocol.SessionID{3}
	child1, child2 := protocol.SessionID{4}, protocol.SessionID{5}
	turn2 := protocol.TurnID{7}
	work1ID, work2ID := protocol.RequestID{8}, protocol.RequestID{9}
	role := protocol.RoleReference{ID: [16]byte{10}, Revision: 1}

	// Simulate an existing on-disk card left with the new WorkID but stale
	// WorkRevision/ExecutionState and empty Assignment.
	raw, err := json.Marshal(storeData{
		Version: storeVersion,
		Items: []Item{{
			ID: 1, Revision: 4, Title: "Audit project", Status: InProgress,
			Node: node, Project: project, Session: source,
			WorkID: work2ID, WorkRevision: 2, ExecutionState: ExecutionStarted,
			Worktree: protocol.WorktreeID{11}, Branch: "task/retired", ManagedWorktree: true,
		}},
		Records: []TaskRecord{
			{ItemID: 1, Revision: 1, Kind: RecordNodeWork, Status: Todo, Session: source, Assignment: child1, WorkID: work1ID, WorkRevision: 1},
			{ItemID: 1, Revision: 2, Kind: RecordNodeWork, Status: InProgress, Session: source, Assignment: child1, WorkID: work1ID, WorkRevision: 2},
			{ItemID: 1, Revision: 3, Kind: RecordReturned, Status: InProgress},
			{ItemID: 1, Revision: 4, Kind: RecordMoved, Status: Cancelled},
		},
	})
	if err != nil {
		t.Fatalf("marshal fixture: %v", err)
	}
	if err := os.WriteFile(filepath.Join(profile, storeFilename), raw, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	store := NewStore(profile)
	work1 := protocol.ProjectTaskWork{
		ID: work1ID, Revision: 2, Project: project, Title: "Audit project", Message: "Old",
		Source: &source, Session: &child1, Role: &role,
		State: protocol.ProjectTaskWorkInProgress, CreatedAt: 100, UpdatedAt: 200,
	}
	work2 := protocol.ProjectTaskWork{
		ID: work2ID, Revision: 1, Project: project, Title: "Audit project", Message: "New",
		Source: &source, Session: &child2, Turn: &turn2, Role: &role, Worktree: protocol.WorktreeID{12},
		State: protocol.ProjectTaskWorkQueued, CreatedAt: 300, UpdatedAt: 300,
	}
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work1, work2}); err != nil {
		t.Fatalf("ImportNodeWork healing failed: %v", err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("List = (%d, %v), want 1", len(items), err)
	}
	if items[0].WorkID != work2ID || items[0].Assignment != child2 || items[0].WorkRevision != 1 {
		t.Fatalf("healed item = %+v, want work2/child2/rev1", items[0])
	}
	if items[0].Worktree != work2.Worktree || items[0].ManagedWorktree || items[0].Branch != "" {
		t.Fatalf("main checkout retained the retired binding: %+v", items[0])
	}
}
func TestCardStartGuardAndStaleReceipt(t *testing.T) {
	s := NewStore(t.TempDir())
	ctx := t.Context()
	n, p := protocol.NodeID{1}, protocol.ProjectID{2}
	card, err := s.CreateProjectTaskCard(ctx, n, protocol.CreateProjectTodoInput{Project: p, Title: "Review", Message: "Read project"})
	if err != nil {
		t.Fatal(err)
	}
	fenced, release, err := s.GuardTask(ctx, card.Item)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := s.Move(card.Item, card.Revision, Cancelled); err == nil {
		t.Fatal("cancellation interleaved with the admitted start")
	}
	if _, err := s.Create(Draft{Title: "Independent task", Node: n}); err != nil {
		t.Fatalf("guard blocked another task: %v", err)
	}
	if _, err := s.CheckProjectTaskCardStart(fenced, n, p, card.Item, card.Revision, &card.Work); err != nil {
		t.Fatal(err)
	}
	release()
	cancelled, err := s.Move(card.Item, card.Revision, Cancelled)
	if err != nil {
		t.Fatal(err)
	}
	w := protocol.ProjectTaskWork{ID: card.Work, Revision: 1, Project: p, Title: card.Title, Message: card.Message, Session: new(protocol.SessionID{3}), Turn: new(protocol.TurnID{4}), State: protocol.ProjectTaskWorkQueued, CreatedAt: 100, UpdatedAt: 100}
	changed, err := s.BindProjectTaskCardStart(ctx, n, p, card.Item, card.Revision, w)
	if changed || err == nil {
		t.Fatalf("stale dispatch changed the card: %v, %v", changed, err)
	}
	after, _, err := s.Item(card.Item)
	if err != nil || after != cancelled {
		t.Fatalf("cancelled card = %+v, %v", after, err)
	}
}

func TestCommittedBoardStartBindsOriginalCardDuringRecovery(t *testing.T) {
	s := NewStore(t.TempDir())
	n, p := protocol.NodeID{1}, protocol.ProjectID{2}
	card, err := s.Create(Draft{Node: n, Project: p, Title: "Manual card"})
	if err != nil {
		t.Fatal(err)
	}
	work := nodeTaskFixture()
	work.Project = p
	work.BoardItem, work.BoardRevision = card.ID, card.Revision
	// The Node has committed the session, but the original caller has not yet
	// written the board binding. A report can be the first observed receipt.
	_, bound, effect, err := s.ImportNodeWorkDetailedWithOwner(n, work, "role:reviewer")
	if err != nil || !effect.Changed || bound.ID != card.ID || bound.Title != card.Title || bound.Assignment != *work.Session || bound.WorkID != work.ID {
		t.Fatalf("recovered card = %+v, %+v, %v", bound, effect, err)
	}
	changed, err := s.BindProjectTaskCardStart(t.Context(), n, p, card.ID, card.Revision, work)
	if err != nil || changed {
		t.Fatalf("caller replay changed the recovered binding: %t, %v", changed, err)
	}
	items, err := s.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("recovery created another card: %+v, %v", items, err)
	}
}

func TestExplicitReviewWithoutQuestionAndPendingDelivery(t *testing.T) {
	card := Item{Status: InReview, Owner: "role:desk"}
	if card.NeedsOwnerReview() {
		t.Fatal("implicit desk review leaked to owner")
	}
	for _, action := range []string{OwnerActionMerge, OwnerActionConfirm, OwnerActionReply} {
		card.OwnerAction = action
		card.PreReviewStatus = PreReviewPending
		if card.NeedsOwnerReview() {
			t.Fatal("review still pending")
		}
		card.PreReviewStatus = PreReviewPassed
		if !card.NeedsOwnerReview() || card.RequestedReviewAction() != action {
			t.Fatalf("missing action %q", action)
		}
	}
	card.Status, card.PendingDelivery, card.OwnerAction = Done, "new delivery", OwnerActionMerge
	if !card.NeedsOwnerReview() || card.RequestedReviewAction() != OwnerActionConfirm {
		t.Fatal("pending delivery inherited an old merge")
	}
}
