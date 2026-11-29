package assistant

import (
	"errors"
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
		Project: project, Title: "Check migration", Message: "Verify database migration", AcceptanceCriteria: "Report the outcome", Human: true,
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
