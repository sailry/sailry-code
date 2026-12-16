package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type fakeWorktreeCommandHost struct {
	*workHost
	mainWT        protocol.WorktreeID
	taskWT        protocol.WorktreeID
	mainStatus    protocol.GitStatus
	taskStatus    protocol.GitStatus
	mergeErr      error
	commitOnError bool
	request       protocol.Request
	outcome       protocol.RequestOutcome
	ancestors     []string
	gitOperation  *string
	ancestryErr   error
	removeErr     error
	removed       bool
	onMerge       func()
	project       protocol.ProjectID
	remote        protocol.NodeID
	forwarded     []string
	commands      []string
}

func (h *fakeWorktreeCommandHost) MainWorktreeID(_ context.Context, _ protocol.ProjectID) (protocol.WorktreeID, error) {
	return h.mainWT, nil
}

func (h *fakeWorktreeCommandHost) ReadProjectCatalog(context.Context) (protocol.ProjectsCatalog, error) {
	page := protocol.ProjectsCatalog{Worktrees: []protocol.Worktree{{ID: h.mainWT, Project: &h.project, Main: true}}}
	if !h.removed {
		page.Worktrees = append(page.Worktrees, protocol.Worktree{ID: h.taskWT, Project: &h.project})
	}
	return page, nil
}

func (h *fakeWorktreeCommandHost) ForwardModuleCommand(ctx context.Context, peer protocol.NodeID, cmd protocol.Command) (protocol.Output, error) {
	if peer != h.remote {
		return protocol.Output{}, errors.New("wrong execution Node")
	}
	h.forwarded = append(h.forwarded, cmd.Kind)
	if cmd.Kind == "read_project_catalog" {
		page, err := h.ReadProjectCatalog(ctx)
		return protocol.Output{Kind: "project_catalog", Data: &page}, err
	}
	return h.workspaceCommand(cmd)
}

func (h *fakeWorktreeCommandHost) RunLocalWorkspaceCommand(_ context.Context, cmd protocol.Command) (protocol.Output, error) {
	h.commands = append(h.commands, cmd.Kind)
	return h.workspaceCommand(cmd)
}

func (h *fakeWorktreeCommandHost) RunWorkspaceRequest(ctx context.Context, request protocol.Request) (protocol.Output, error) {
	h.request = request
	var out protocol.Output
	var err error
	if request.Target == h.LocalNodeID() {
		out, err = h.RunLocalWorkspaceCommand(ctx, request.Command)
	} else {
		out, err = h.ForwardModuleCommand(ctx, request.Target, request.Command)
	}
	switch {
	case err == nil || h.commitOnError:
		h.outcome = protocol.RequestOutcome{Kind: "completed", Data: protocol.CompletedRequest{Ok: &out}}
	default:
		if failure, ok := errors.AsType[*protocol.Fault](err); ok {
			h.outcome = protocol.RequestOutcome{Kind: "completed", Data: protocol.CompletedRequest{Err: failure}}
		}
	}
	return out, err
}

func (h *fakeWorktreeCommandHost) InspectWorkspaceRequest(_ context.Context, request protocol.Request) (protocol.RequestOutcome, error) {
	if h.request.ID != request.ID || h.request.Version != request.Version || h.request.Target != request.Target ||
		*h.request.Command.Data.(*protocol.CommandMergeGitBranchPayload) != *request.Command.Data.(*protocol.CommandMergeGitBranchPayload) {
		return protocol.RequestOutcome{}, errors.New("inspection did not use the original request")
	}
	return h.outcome, nil
}

func (h *fakeWorktreeCommandHost) workspaceCommand(cmd protocol.Command) (protocol.Output, error) {
	switch cmd.Kind {
	case "inspect_git":
		p := cmd.Data.(*protocol.CommandInspectGitPayload)
		if p.Worktree == h.taskWT {
			return protocol.Output{Kind: "git_status", Data: h.taskStatus}, nil
		}
		return protocol.Output{Kind: "git_status", Data: h.mainStatus}, nil
	case "merge_git_branch":
		p := cmd.Data.(*protocol.CommandMergeGitBranchPayload)
		if h.taskStatus.Branch == nil || *h.taskStatus.Branch != p.Name || h.taskStatus.Head == nil || *h.taskStatus.Head != p.Commit ||
			h.mainStatus.Branch == nil || *h.mainStatus.Branch != p.ExpectedBranch || *h.mainStatus.Head != p.ExpectedHead ||
			*h.mainStatus.IndexRevision != p.ExpectedIndex || p.Worktree != h.mainWT {
			return protocol.Output{}, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "Git references changed"}
		}
		if h.onMerge != nil {
			h.onMerge()
		}
		if h.mergeErr != nil && !h.commitOnError {
			return protocol.Output{}, h.mergeErr
		}
		if h.taskStatus.Head != nil {
			h.mainStatus.Head = h.taskStatus.Head
		}
		return protocol.Output{Kind: "git_merged"}, h.mergeErr
	case "resolve_git_revision":
		p := cmd.Data.(*protocol.CommandResolveGitRevisionPayload)
		if h.ancestryErr != nil {
			return protocol.Output{}, h.ancestryErr
		}
		if p.Worktree != h.mainWT || p.Revision != "refs/heads/"+*h.mainStatus.Branch || p.Contains == "" {
			return protocol.Output{}, errors.New("invalid target revision query")
		}
		contains := *h.mainStatus.Head == p.Contains || slices.Contains(h.ancestors, p.Contains)
		return protocol.Output{Kind: "git_revision", Data: protocol.OutputGitRevisionPayload{Commit: *h.mainStatus.Head, Contains: &contains}}, nil
	case "list_git_branches":
		return protocol.Output{Kind: "git_branches", Data: protocol.GitBranches{
			Kind: protocol.RepositoryKindReady, Current: h.mainStatus.Branch, Sync: protocol.GitSync{Operation: h.gitOperation},
		}}, nil
	case "remove_worktree":
		if h.removeErr != nil {
			return protocol.Output{}, h.removeErr
		}
		if h.removed {
			return protocol.Output{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "checkout already removed"}
		}
		p := cmd.Data.(*protocol.CommandRemoveWorktreePayload)
		if !cleanBranch(h.taskStatus) || *h.taskStatus.Head != p.ExpectedHead || *h.taskStatus.Branch != p.ExpectedBranch {
			return protocol.Output{}, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "checkout changed"}
		}
		h.removed = true
		return protocol.Output{Kind: "worktree_removed"}, nil
	case "delete_git_branch":
		return protocol.Output{Kind: "git_branch_deleted"}, nil
	default:
		return protocol.Output{}, nil
	}
}

func TestTaskMergeReconcilesOriginalAdmissionAfterSourceAdvances(t *testing.T) {
	for _, tc := range []struct{ name, outcome, command string }{
		{"fast forward", "completed", "accept"}, {"merge and later commit", "unknown", "accept"},
		{"definitive refusal", "completed", "return"}, {"never admitted", "not_admitted", "cancel"},
		{"interrupted before effect", "unknown", "return"}, {"request in flight", "admitted", "hold"},
		{"pending Git operation", "unknown", "hold"}, {"expired receipt", "unrecorded", "hold"},
		{"missing Git history", "unknown", "hold"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project, main, task := protocol.ProjectID{1}, protocol.WorktreeID{2}, protocol.WorktreeID{3}
			host, service, board := newWorktreeTestHost(t, project, main, task)
			host.remote = protocol.NodeID{9}
			host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("main"), Head: new("base"), IndexRevision: new("index")}
			host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("task/fix"), Head: new("reviewed")}
			_, card, _, err := board.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
				ID: protocol.RequestID{4}, Revision: 1, ExecutionNode: &host.remote, Project: project,
				Worktree: task, Branch: "task/fix", ManagedWorktree: true, Title: "Fix", State: protocol.ProjectTaskWorkSubmitted,
				DeliveryCommit: "reviewed",
				Session:        new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), Detail: "Ready for review", CreatedAt: 100, UpdatedAt: 100,
			}, "role:lead")
			if err != nil || card.Status != assistant.InReview {
				t.Fatalf("submitted card = %+v, %v", card, err)
			}
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
			host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "reply lost"}
			host.commitOnError = tc.command == "accept"
			if _, err := service.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
				t.Fatal("expected a lost reply")
			}
			host.mergeErr, host.commitOnError, host.forwarded = nil, false, nil
			host.taskStatus.Head = new("newer")
			host.outcome.Kind = tc.outcome
			switch tc.name {
			case "merge and later commit":
				host.mainStatus.Head = new("later")
				host.ancestors = []string{"reviewed", "merge"}
			case "pending Git operation":
				host.gitOperation = new("merge")
			case "missing Git history":
				host.ancestryErr = errors.New("Git object unavailable")
			}
			res, err := service.mergeTaskWorktree(ctx, host, card, card.Revision)
			if host.removed || slices.Contains(host.forwarded, "merge_git_branch") || len(host.commands) != 0 {
				t.Fatalf("recovery mutated the source or ran another merge: remote %v local %v", host.forwarded, host.commands)
			}
			if tc.command == "accept" {
				if err != nil || !res.Merged || res.WorktreeRemoved || res.Item.Status != assistant.Done {
					t.Fatalf("accepted result = %+v, %v", res, err)
				}
				return
			}
			if err == nil {
				t.Fatal("unmerged target was accepted")
			}
			if tc.command != "hold" {
				host.forwarded = nil
				if _, err := service.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil || len(host.forwarded) != 0 {
					t.Fatalf("same review admitted the new tip: %v, %v", err, host.forwarded)
				}
			}
			switch tc.command {
			case "hold":
				if _, err := board.Return(card.ID, card.Revision, "Retry"); err == nil {
					t.Fatal("unconfirmed merge allowed rework")
				}
				if _, err := board.Move(card.ID, card.Revision, assistant.Cancelled); err == nil {
					t.Fatal("unconfirmed merge allowed cancellation")
				}
			case "return":
				if next, err := board.Return(card.ID, card.Revision, "Review newer change"); err != nil || next.Status != assistant.InProgress {
					t.Fatalf("rework = %+v, %v", next, err)
				}
			case "cancel":
				if next, err := board.Move(card.ID, card.Revision, assistant.Cancelled); err != nil || next.Status != assistant.Cancelled {
					t.Fatalf("cancel = %+v, %v", next, err)
				}
			}
		})
	}
}

func TestTaskMergeWorktreeMergesCleansUpAndHandlesConflict(t *testing.T) {
	proj := protocol.ProjectID{0x91}
	mainWT := protocol.WorktreeID{0x92}
	taskWT := protocol.WorktreeID{0x93}
	base, svc, store := newWorktreeTestHost(t, proj, mainWT, taskWT)
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), base, "")

	mainBranch, taskBranch := "main", "task/fix-auth-1234"
	mainHead, taskHead, idxRev := "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222", "idx-1"
	base.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: &idxRev}
	base.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &taskBranch, Head: &taskHead, IndexRevision: &idxRev}

	// Seed a managed worktree task in InReview.
	sess := protocol.SessionID{0x94}
	turn := protocol.TurnID{0x95}
	now := time.Now().UnixMilli()
	_, card, _, err := store.ImportNodeWorkDetailedWithOwner(base.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0x96}, Revision: 1, Project: proj, Worktree: taskWT,
		Branch: taskBranch, ManagedWorktree: true, Title: "Fix auth",
		State: protocol.ProjectTaskWorkInProgress, Session: &sess, Turn: &turn, CreatedAt: now, UpdatedAt: now,
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	call := func(rev uint64) (taskWorktreeMergeResult, error) {
		t.Helper()
		data, err := json.Marshal(map[string]uint64{"item": card.ID, "revision": rev})
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := svc.CallWithEvents(ctx, protocol.NodeID{}, protocol.RequestID{}, protocol.NativeModuleCall{
			Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "task_merge_worktree", Input: data,
		})
		var result taskWorktreeMergeResult
		if err == nil {
			err = json.Unmarshal(out, &result)
		}
		return result, err
	}
	if _, err := call(card.Revision); err == nil || len(base.commands) != 0 {
		t.Fatalf("merge before delivery = %v; workspace calls %v", err, base.commands)
	}
	card, err = svc.startOwnerTurnReview(ctx, base, card, "Fixed auth and added tests")
	if err != nil {
		t.Fatal(err)
	}
	card, _, err = store.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, "Fixed auth", assistant.OwnerActionMerge, "请确认合并。")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Merge conflict leaves task in InReview and does not remove worktree.
	base.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "merge conflict in auth.go"}
	if _, err := call(card.Revision); err == nil {
		t.Fatal("expected merge conflict error")
	}
	still, _, _ := store.Item(card.ID)
	if still.Status != assistant.InReview || !still.ManagedWorktree {
		t.Fatalf("conflict must leave task InReview with ManagedWorktree=true, got %+v", still)
	}

	// A lost reply after Git applied the commit must not accept a different
	// delivery, allow rework in flight, or remove the checkout before acceptance.
	base.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "response lost"}
	base.commitOnError = true
	base.onMerge = func() {
		if _, err := store.Return(card.ID, card.Revision, "competing rework"); err == nil {
			t.Error("rework raced with Git")
		}
	}
	base.commands = nil
	if _, err := call(card.Revision); err == nil || slices.Contains(base.commands, "remove_worktree") {
		t.Fatalf("uncertain merge = %v, calls %v", err, base.commands)
	}
	if _, err := store.Move(card.ID, card.Revision, assistant.Cancelled); err == nil {
		t.Fatal("pending Git receipt was discarded after the operation guard released")
	}
	base.commands = nil
	base.mergeErr = nil
	base.removeErr = &protocol.Fault{Code: protocol.ErrorCodeBusy, Message: "checkout has active resources"}
	res, err := call(card.Revision)
	if err != nil || !res.Merged || res.WorktreeRemoved || res.Item.Status != assistant.Done || !res.Item.ManagedWorktree || slices.Contains(base.commands, "merge_git_branch") {
		t.Fatalf("accepted after lost reply = %+v, %v; calls %v", res, err, base.commands)
	}
	base.commands = nil
	base.removeErr = nil
	// Model a crash after Git removed the checkout and before cleanup was
	// recorded. The next request must verify the checkout and finish the branch.
	base.removed = true
	res, err = call(card.Revision)
	if err != nil || !res.Merged || !res.WorktreeRemoved || res.TargetBranch != "main" || res.Item.ManagedWorktree || res.Item.Status != assistant.Done ||
		!slices.Equal(base.commands, []string{"remove_worktree", "inspect_git", "delete_git_branch"}) {
		t.Fatalf("retried cleanup = %+v, %v; calls %v", res, err, base.commands)
	}
	base.commands = nil
	replay, err := call(card.Revision)
	if err != nil || replay != res || len(base.commands) != 0 {
		t.Fatalf("completed replay = %+v, %v; calls %v", replay, err, base.commands)
	}
}

func newWorktreeTestHost(t *testing.T, proj protocol.ProjectID, mainWT, taskWT protocol.WorktreeID) (*fakeWorktreeCommandHost, *BoardService, *assistant.Store) {
	t.Helper()
	base, svc, store := newWorkHost(t, map[protocol.ProjectID]string{proj: "Aula"})
	return &fakeWorktreeCommandHost{
		workHost: base,
		project:  proj,
		mainWT:   mainWT,
		taskWT:   taskWT,
	}, svc, store
}

func TestRemoteTaskMergeUsesOnlyExecutorAndPinsBranch(t *testing.T) {
	project, main, task := protocol.ProjectID{1}, protocol.WorktreeID{2}, protocol.WorktreeID{3}
	host, svc, s := newWorktreeTestHost(t, project, main, task)
	host.remote = protocol.NodeID{9}
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("main"), Head: new("base"), IndexRevision: new("index")}
	host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("task/fix"), Head: new("tip")}
	_, card, _, err := s.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{4}, Revision: 1, ExecutionNode: &host.remote, Project: project,
		Worktree: task, Branch: "task/fix", ManagedWorktree: true, Title: "Fix auth", State: protocol.ProjectTaskWorkInProgress,
		Session: new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), CreatedAt: 100, UpdatedAt: 100,
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	card, err = svc.startOwnerTurnReview(ctx, host, card, "Ready for review")
	if err != nil {
		t.Fatal(err)
	}
	card, _, err = s.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, "Ready", assistant.OwnerActionMerge, "Review the change.")
	if err != nil {
		t.Fatal(err)
	}
	host.taskStatus.Branch = new("another-branch")
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil || slices.Contains(host.forwarded, "merge_git_branch") {
		t.Fatalf("changed task branch = %v; calls %v", err, host.forwarded)
	}
	host.taskStatus.Branch = new(card.Branch)
	res, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision)
	if err != nil || !res.Merged || !res.WorktreeRemoved || !slices.Contains(host.forwarded, "merge_git_branch") || len(host.commands) != 0 {
		t.Fatalf("remote merge = %+v, %v; remote %v; local %v", res, err, host.forwarded, host.commands)
	}
}

func TestOwnerAcceptanceUsesRequestedAction(t *testing.T) {
	for _, entry := range []string{"card_accept", "accept_task", "owner IM", "ordinary confirmation"} {
		t.Run(entry, func(t *testing.T) {
			project, main, tree := protocol.ProjectID{1}, protocol.WorktreeID{2}, protocol.WorktreeID{3}
			host, svc, store := newWorktreeTestHost(t, project, main, tree)
			host.remote = protocol.NodeID{9}
			host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("main"), Head: new("base"), IndexRevision: new("index")}
			host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("task/fix"), Head: new("reviewed")}
			_, card, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
				ID: protocol.NewRequestID(), Revision: 2, ExecutionNode: &host.remote, Project: project,
				Worktree: tree, Branch: "task/fix", ManagedWorktree: true, Title: "Fix", State: protocol.ProjectTaskWorkSubmitted,
				DeliveryCommit: "reviewed",
				Session:        new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), Detail: "Ready to review",
			}, "role:lead")
			if err != nil {
				t.Fatal(err)
			}
			action := assistant.OwnerActionMerge
			if entry == "ordinary confirmation" {
				action = assistant.OwnerActionConfirm
			}
			card, _, err = store.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, "Ready", action, "Approve the delivery")
			if err != nil {
				t.Fatal(err)
			}
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
			input, _ := json.Marshal(map[string]any{"item": card.ID, "revision": card.Revision, "note": "Reviewed"})
			call := func() error {
				t.Helper()
				switch entry {
				case "accept_task":
					tool, err := buildAcceptTaskTool(catalogSpec(t, "accept_task"), host, svc, &native.AgentInvocation{}, protocol.ProjectID{})
					if err != nil {
						t.Fatal(err)
					}
					res := tool.Execute(ctx, native.ToolRequest{ID: "owner-accept", Arguments: input})
					if res.Error || res.Failure != nil {
						return errors.New("tool reported failed acceptance")
					}
				case "owner IM":
					handled, _, changed, err := executeIMReviewCandidate(ctx, host, svc, card, ownerIMCommand{Kind: imActionAccept})
					if err != nil {
						return err
					}
					if !handled || !changed {
						return errors.New("IM reported failed acceptance")
					}
				default:
					out, err := svc.Call(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
						Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "card_accept", Input: input,
					})
					if err != nil {
						return err
					}
					var accepted assistant.Item
					if err := json.Unmarshal(out, &accepted); err != nil || accepted.ID != card.ID || accepted.Status != assistant.Done {
						t.Fatalf("card_accept returned %+v, %v", accepted, err)
					}
				}
				return nil
			}
			if entry == "ordinary confirmation" {
				if err := call(); err != nil || len(host.forwarded) != 0 || len(host.commands) != 0 {
					t.Fatalf("ordinary acceptance used Git: %v, %v, %v", err, host.forwarded, host.commands)
				}
				return
			}
			if entry == "card_accept" {
				host.user = protocol.User{ID: protocol.UserID{8}, State: "active"}
				if err := call(); !faultIs(err, protocol.ErrorCodePermissionDenied) || len(host.forwarded) != 0 || len(host.commands) != 0 {
					t.Fatalf("another user reached the reviewed Git request: %v", err)
				}
				host.user = protocol.User{ID: protocol.UserID{1}, Local: true}
			}
			if entry == "accept_task" {
				inv := &native.AgentInvocation{}
				inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: leadEventOrigin().Label}
				tool, err := buildAcceptTaskTool(catalogSpec(t, "accept_task"), host, svc, inv, protocol.ProjectID{})
				if err != nil {
					t.Fatal(err)
				}
				if err := tool.Prepare(ctx, native.ToolRequest{ID: "background", Arguments: input}); !faultIs(err, protocol.ErrorCodePermissionDenied) {
					t.Fatalf("background turn could approve a Git merge: %v", err)
				}
			}
			if _, err := store.Accept(card.ID, card.Revision, "Plain board update"); err == nil {
				t.Fatal("store accepted a merge decision without its receipt")
			}
			host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "merge conflict"}
			if err := call(); err == nil {
				t.Fatal("conflicting merge was accepted")
			}
			pending, _, err := store.Item(card.ID)
			if err != nil || pending != card || host.removed || !slices.Contains(host.forwarded, "merge_git_branch") {
				t.Fatalf("failed admission changed card or checkout: %+v, %v, %v", pending, host.forwarded, err)
			}
			host.mergeErr = nil
			host.removeErr = errors.New("checkout in use")
			if err := call(); err != nil {
				t.Fatal(err)
			}
			accepted, _, err := store.Item(card.ID)
			if err != nil || accepted.Status != assistant.Done || !accepted.ManagedWorktree || len(host.commands) != 0 ||
				*host.mainStatus.Head != "reviewed" || !strings.Contains(accepted.ReviewNote, "Merged task/fix into main") {
				t.Fatalf("accepted card and Git results disagree: %+v, %v", accepted, err)
			}
			if entry == "card_accept" {
				host.forwarded, host.removeErr = nil, nil
				if err := call(); err != nil || !host.removed || slices.Contains(host.forwarded, "merge_git_branch") {
					t.Fatalf("retry of the original card revision: %v, %v", host.forwarded, err)
				}
			}
		})
	}
}

func TestPrepareMergeAllowsUntrackedFilesOnMainButBlocksTrackedChanges(t *testing.T) {
	project, mainWT, taskWT := protocol.ProjectID{11}, protocol.WorktreeID{12}, protocol.WorktreeID{13}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	host.mainStatus = protocol.GitStatus{
		Kind:          protocol.RepositoryKindReady,
		Branch:        new("main"),
		Head:          new("base"),
		IndexRevision: new("idx"),
		Entries: []protocol.GitEntry{
			{Path: "go.work", Untracked: true},
			{Path: ".claude/settings.local.json", Untracked: true},
		},
	}
	host.taskStatus = protocol.GitStatus{
		Kind:   protocol.RepositoryKindReady,
		Branch: new("task/fix"),
		Head:   new("tip"),
	}
	_, card, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: project,
		Worktree: taskWT, Branch: "task/fix", ManagedWorktree: true, Title: "Fix", State: protocol.ProjectTaskWorkSubmitted,
		DeliveryCommit: "tip",
		Session:        new(protocol.SessionID{15}), Turn: new(protocol.TurnID{16}), Detail: "Done",
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	card, _, err = store.CompletePreReviewOutcomeWithDelta(card.ID, card.Revision, "Done", assistant.OwnerActionMerge, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")

	// 1. Source task worktree with untracked files must still fail clean check (no data loss).
	host.taskStatus.Entries = []protocol.GitEntry{{Path: "leftover.tmp", Untracked: true}}
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
		t.Fatal("expected merge to fail when source task worktree has untracked files")
	}
	host.taskStatus.Entries = nil

	// 2. Main worktree with tracked modification must still block merge.
	mod := protocol.GitChangeKindModified
	host.mainStatus.Entries = append(host.mainStatus.Entries, protocol.GitEntry{Path: "README.md", Unstaged: &mod})
	if _, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision); err == nil {
		t.Fatal("expected merge to fail when main worktree has tracked unstaged changes")
	}

	// 3. Main worktree with ONLY untracked files must allow merge and cleanup cleanly.
	host.mainStatus.Entries = []protocol.GitEntry{
		{Path: "go.work", Untracked: true},
		{Path: ".claude/settings.local.json", Untracked: true},
	}
	res, err := svc.mergeTaskWorktree(ctx, host, card, card.Revision)
	if err != nil || !res.Merged || !res.WorktreeRemoved || res.Item.Status != assistant.Done {
		t.Fatalf("merge with untracked files on main = (%+v, %v), want merged & cleaned", res, err)
	}
}

func TestCleanupManagedWorktreeBestEffortAllowsDirtyMainAndAdvancedHead(t *testing.T) {
	project := protocol.ProjectID{22}
	mainWT, taskWT := protocol.WorktreeID{23}, protocol.WorktreeID{24}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	mod := protocol.GitChangeKindModified
	host.mainStatus = protocol.GitStatus{
		Kind:          protocol.RepositoryKindReady,
		Branch:        new("main"),
		Head:          new("main-newer"),
		IndexRevision: new("idx-dirty"),
		Entries:       []protocol.GitEntry{{Path: "README.md", Unstaged: &mod}},
	}
	host.taskStatus = protocol.GitStatus{
		Kind:   protocol.RepositoryKindReady,
		Branch: new("task/cancelled"),
		Head:   new("base-commit"),
	}
	host.ancestors = []string{"base-commit"}

	_, card, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: project,
		Worktree: taskWT, Branch: "task/cancelled", ManagedWorktree: true, Title: "Cancelled", State: protocol.ProjectTaskWorkSubmitted,
		Session: new(protocol.SessionID{25}), Turn: new(protocol.TurnID{26}), Detail: "Stopped",
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	card, _, err = store.CancelWithDelta(card.ID, card.Revision, "cancelled by owner")
	if err != nil {
		t.Fatal(err)
	}
	ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
	if !svc.cleanupManagedWorktreeBestEffort(ctx, host, card) {
		t.Fatal("expected cleanupManagedWorktreeBestEffort to reclaim clean ancestor worktree even when main is dirty and advanced")
	}
	if !host.removed || !slices.Contains(host.commands, "delete_git_branch") {
		t.Fatalf("expected worktree removed and branch deleted, got removed=%v commands=%v", host.removed, host.commands)
	}
}
