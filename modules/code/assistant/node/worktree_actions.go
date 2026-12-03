package assistantnode

import (
	"context"
	"fmt"
	"slices"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type taskWorktreeMergeResult struct {
	Merged          bool           `json:"merged"`
	Branch          string         `json:"branch"`
	TargetBranch    string         `json:"target_branch"`
	WorktreeRemoved bool           `json:"worktree_removed"`
	Item            assistant.Item `json:"item"`
}

func (s *BoardService) acceptReviewedTask(ctx context.Context, host native.Host, before assistant.Item, revision uint64, note string) (assistant.Item, error) {
	if before.Revision != revision && before.Status != assistant.Done {
		return assistant.Item{}, mapStoreErr(assistant.ErrRevisionConflict)
	}
	// The merge receipt also recognizes a replay of the owner's original
	// revision after acceptance, even if checkout cleanup is still pending.
	if before.RequestedReviewAction() == assistant.OwnerActionMerge || before.Status == assistant.Done && before.Revision != revision {
		merged, err := s.mergeTaskWorktree(ctx, host, before, revision)
		return merged.Item, err
	}
	item, delta, err := s.store.AcceptWithDelta(before.ID, revision, note)
	if err != nil {
		return assistant.Item{}, mapStoreErr(err)
	}
	if item.Revision != before.Revision {
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
		s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Accepted", item.ReviewNote, false)
	}
	return item, nil
}

// The card is desktop-owned. Checkout IDs and Git effects belong to the
// execution Node, including when the controller shares a project with it.
type taskWorkspace struct {
	main    func(context.Context, protocol.ProjectID) (protocol.WorktreeID, error)
	run     func(context.Context, protocol.Command) (protocol.Output, error)
	catalog func(context.Context) (protocol.ProjectsCatalog, error)
}

func taskWorkspaceFor(host native.Host, item assistant.Item) (taskWorkspace, error) {
	if item.ExecutionNode == (protocol.NodeID{}) || item.ExecutionNode == host.LocalNodeID() {
		ws, ok := host.(native.WorkspaceCommandHost)
		if !ok {
			return taskWorkspace{}, permissionDenied("workspace commands are unavailable")
		}
		return taskWorkspace{ws.MainWorktreeID, ws.RunLocalWorkspaceCommand, host.ReadProjectCatalog}, nil
	}
	run := func(ctx context.Context, cmd protocol.Command) (protocol.Output, error) {
		return host.ForwardModuleCommand(ctx, item.ExecutionNode, cmd)
	}
	catalog := func(ctx context.Context) (protocol.ProjectsCatalog, error) {
		return workspaceResult[protocol.ProjectsCatalog](run(ctx, protocol.Command{Kind: "read_project_catalog"}))
	}
	main := func(ctx context.Context, project protocol.ProjectID) (protocol.WorktreeID, error) {
		page, err := catalog(ctx)
		if err != nil {
			return protocol.WorktreeID{}, err
		}
		for _, tree := range page.Worktrees {
			if tree.Main && tree.Project != nil && *tree.Project == project {
				return tree.ID, nil
			}
		}
		return protocol.WorktreeID{}, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "project main worktree is unavailable"}
	}
	return taskWorkspace{main, run, catalog}, nil
}

func workspaceResult[T any](out protocol.Output, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	switch value := out.Data.(type) {
	case T:
		return value, nil
	case *T:
		if value != nil {
			return *value, nil
		}
	}
	return zero, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unexpected workspace command response"}
}

func (w taskWorkspace) inspect(ctx context.Context, id protocol.WorktreeID) (protocol.GitStatus, error) {
	return workspaceResult[protocol.GitStatus](w.run(ctx, protocol.Command{
		Kind: "inspect_git", Data: &protocol.CommandInspectGitPayload{Worktree: id, Fresh: true},
	}))
}

func cleanBranch(status protocol.GitStatus) bool {
	return status.Branch != nil && status.CleanBranchCommit(*status.Branch) != ""
}

func (w taskWorkspace) taskBranchCommit(ctx context.Context, item assistant.Item) (string, error) {
	source, err := w.inspect(ctx, item.Worktree)
	if err != nil {
		return "", err
	}
	if commit := source.CleanBranchCommit(item.Branch); commit != "" {
		return commit, nil
	}
	return "", &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "commit or clean the task worktree and switch to its assigned branch before review"}
}

func captureReviewCommit(ctx context.Context, host native.Host, item assistant.Item) (string, error) {
	if !item.ManagedWorktree {
		return "", nil
	}
	w, err := taskWorkspaceFor(host, item)
	if err != nil {
		return "", err
	}
	return w.taskBranchCommit(ctx, item)
}

func (w taskWorkspace) prepareMerge(ctx context.Context, item assistant.Item, expectedCommit string) (assistant.TaskMerge, protocol.GitStatus, error) {
	var empty assistant.TaskMerge
	var target protocol.GitStatus
	main, err := w.main(ctx, item.Project)
	if err != nil {
		return empty, target, err
	}
	if main == item.Worktree || main == (protocol.WorktreeID{}) {
		return empty, target, invalidCall("task worktree must be separate from the project main worktree")
	}
	commit, err := w.taskBranchCommit(ctx, item)
	if err != nil {
		return empty, target, err
	}
	if expectedCommit != "" && commit != expectedCommit {
		return empty, target, mergeNeedsReview()
	}
	target, err = w.inspect(ctx, main)
	if err != nil {
		return empty, target, err
	}
	if !cleanBranch(target) || target.IndexRevision == nil || *target.IndexRevision == "" || *target.Branch == item.Branch {
		return empty, target, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "the project main worktree must be clean and on a separate branch"}
	}
	return assistant.TaskMerge{Revision: item.Revision, Source: item.Worktree, Target: main, Branch: item.Branch, Commit: commit, TargetBranch: *target.Branch}, target, nil
}

// Interrupted cleanup is complete only after the executor confirms that both
// the original checkout and its branch are gone. A moved branch is preserved.
func (s *BoardService) cleanTaskWorktree(ctx context.Context, w taskWorkspace, item assistant.Item, receipt assistant.TaskMerge) bool {
	_, err := w.run(ctx, protocol.Command{Kind: "remove_worktree", Data: &protocol.CommandRemoveWorktreePayload{
		Worktree: receipt.Source, ExpectedHead: receipt.Commit, ExpectedBranch: receipt.Branch,
	}})
	if err != nil {
		page, err := w.catalog(ctx)
		if err != nil || !slices.ContainsFunc(page.Worktrees, func(t protocol.Worktree) bool {
			return t.ID == receipt.Target && t.Main && t.Project != nil && *t.Project == item.Project
		}) || slices.ContainsFunc(page.Worktrees, func(t protocol.Worktree) bool { return t.ID == receipt.Source }) {
			return false
		}
	}
	target, err := w.inspect(ctx, receipt.Target)
	if err != nil || target.Head == nil || target.Branch == nil || *target.Branch != receipt.TargetBranch {
		return false
	}
	_, err = w.run(ctx, protocol.Command{Kind: "delete_git_branch", Data: &protocol.CommandDeleteGitBranchPayload{
		Worktree: receipt.Target, Name: receipt.Branch, Commit: receipt.Commit, ExpectedHead: *target.Head, ExpectedBranch: target.Branch,
	}})
	if err != nil {
		branches, err := workspaceResult[protocol.GitBranches](w.run(ctx, protocol.Command{Kind: "list_git_branches", Data: &protocol.CommandListGitBranchesPayload{Worktree: receipt.Target}}))
		if err != nil || branches.Kind != protocol.RepositoryKindReady || branches.Truncated || branches.OmittedNames != 0 ||
			slices.ContainsFunc(branches.Entries, func(b protocol.GitBranch) bool { return !b.Remote && b.Name == receipt.Branch }) {
			return false
		}
	}
	return s.store.MarkWorktreeCleaned(ctx, item.ID, receipt.Source) == nil
}

// A cancelled or automatically accepted task can still have committed work.
// Only reclaim a clean, unchanged checkout at the same commit as its target.
func (s *BoardService) cleanupManagedWorktreeBestEffort(ctx context.Context, host native.Host, before assistant.Item) bool {
	if !before.ManagedWorktree {
		return false
	}
	ctx, release, err := s.store.GuardTask(ctx, before.ID)
	if err != nil {
		return false
	}
	defer release()
	item, found, err := s.store.Item(before.ID)
	if err != nil || !found || !item.Finished() || !item.ManagedWorktree || item.Worktree != before.Worktree || item.Branch != before.Branch {
		return false
	}
	w, err := taskWorkspaceFor(host, item)
	if err != nil {
		return false
	}
	receipt, target, err := w.prepareMerge(ctx, item, "")
	return err == nil && receipt.Commit == *target.Head && s.cleanTaskWorktree(ctx, w, item, receipt)
}

func (s *BoardService) mergeTaskWorktree(ctx context.Context, host native.Host, before assistant.Item, revision uint64) (taskWorktreeMergeResult, error) {
	var result taskWorktreeMergeResult
	ctx, release, err := s.store.GuardTask(ctx, before.ID)
	if err != nil {
		return result, mapStoreErr(err)
	}
	defer release()
	item, found, err := s.store.Item(before.ID)
	if err != nil {
		return result, err
	}
	if !found || item.Node != before.Node || item.ExecutionNode != before.ExecutionNode || item.Project != before.Project {
		return result, mapStoreErr(assistant.ErrRevisionConflict)
	}
	receipt, err := s.store.TaskMerge(item.ID)
	if err != nil {
		return result, err
	}
	accepted := receipt.Accepted && receipt.Revision == revision && item.Status == assistant.Done
	if !accepted && (item.Revision != revision || item.Status != assistant.InReview || !item.ManagedWorktree || item.Worktree == (protocol.WorktreeID{}) || item.Branch == "") {
		return result, mapStoreErr(assistant.ErrRevisionConflict)
	}
	if accepted && !item.ManagedWorktree {
		return taskWorktreeMergeResult{true, receipt.Branch, receipt.TargetBranch, true, item}, nil
	}
	if receipt == (assistant.TaskMerge{}) && item.ReviewCommit == "" {
		return result, missingReviewCommit()
	}
	w, err := taskWorkspaceFor(host, item)
	if err != nil {
		return result, err
	}
	if !accepted {
		receipt, err = s.applyReviewedMerge(ctx, host, w, item, receipt)
		if err != nil {
			return result, err
		}
		note := fmt.Sprintf("Merged %s into %s", receipt.Branch, receipt.TargetBranch)
		var delta assistant.InboxTransition
		item, delta, err = s.store.AcceptTaskMerge(ctx, item.ID, revision, note)
		if err != nil {
			return result, mapStoreErr(err)
		}
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		removeNeedsInputSchedulesForItem(ctx, host, item.ID, "")
		s.emitFeedback(ctx, item, protocol.TaskFeedbackAccepted, "Merged", note, false)
		s.postSignedTaskAlert(ctx, item, fmt.Sprintf("merged:%d:%s", item.ID, receipt.Branch), fmt.Sprintf("[#T-%d](sailry-task://%d) %s.", item.ID, item.ID, note))
	}
	removed := item.Worktree == receipt.Source && item.Branch == receipt.Branch && s.cleanTaskWorktree(ctx, w, item, receipt)
	if removed {
		item, _, err = s.store.Item(before.ID)
		if err != nil {
			return result, err
		}
	}
	return taskWorktreeMergeResult{true, receipt.Branch, receipt.TargetBranch, removed, item}, nil
}
