package tasksnode

import (
	"context"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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
		if err == nil && merged.Item.Status == assistant.Done {
			s.finalizeCompletedTaskFollowUps(ctx, host, merged.Item)
		}
		return merged.Item, err
	}
	if before.Status != assistant.Done {
		if _, err := s.validateAcceptance(ctx, host, before); err != nil {
			return assistant.Item{}, mapStoreErr(err)
		}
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
	if item.Status == assistant.Done {
		s.finalizeCompletedTaskFollowUps(ctx, host, item)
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

// cleanTargetBranch checks that the merge target worktree is on a named branch
// with no staged or unstaged changes to tracked files. Unrelated untracked
// files (e.g. local go.work or scratch files) do not block merge; Git itself
// safely aborts if an untracked file collides with an incoming merged path.
func cleanTargetBranch(status protocol.GitStatus) bool {
	if status.Kind != protocol.RepositoryKindReady || status.Branch == nil || *status.Branch == "" ||
		status.Head == nil || status.Truncated || status.OmittedPaths != 0 {
		return false
	}
	for _, entry := range status.Entries {
		if !entry.Untracked || entry.Staged != nil || entry.Unstaged != nil {
			return false
		}
	}
	return true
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
	if target.Branch != nil && *target.Branch == item.Branch {
		return empty, target, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "cannot merge task branch into itself; switch the project main worktree to another branch"}
	}
	if !cleanTargetBranch(target) || target.IndexRevision == nil || *target.IndexRevision == "" {
		return empty, target, &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "the project main worktree has uncommitted changes or is not on a branch; commit or stash local changes before merging"}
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
// Only reclaim a clean checkout whose commit is already contained in the
// project's main branch (without requiring main itself to be clean or pinned
// to the exact same commit).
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
	main, err := w.main(ctx, item.Project)
	if err != nil || main == (protocol.WorktreeID{}) || main == item.Worktree {
		return false
	}
	commit, err := w.taskBranchCommit(ctx, item)
	if err != nil {
		return false
	}
	target, err := w.inspect(ctx, main)
	if err != nil || target.Branch == nil || *target.Branch == "" || *target.Branch == item.Branch || target.Head == nil || *target.Head == "" {
		return false
	}
	if commit != *target.Head {
		rev, rerr := workspaceResult[protocol.OutputGitRevisionPayload](w.run(ctx, protocol.Command{
			Kind: "resolve_git_revision",
			Data: &protocol.CommandResolveGitRevisionPayload{
				Worktree: main, Revision: "refs/heads/" + *target.Branch, Contains: commit,
			},
		}))
		if rerr != nil || rev.Commit == "" || rev.Commit != *target.Head || rev.Contains == nil || !*rev.Contains {
			return false
		}
	}
	receipt := assistant.TaskMerge{
		Revision:     item.Revision,
		Source:       item.Worktree,
		Target:       main,
		Branch:       item.Branch,
		Commit:       commit,
		TargetBranch: *target.Branch,
	}
	return s.cleanTaskWorktree(ctx, w, item, receipt)
}

// A missing checkout is not evidence of a merge. Only accept an externally
// cleaned delivery when its pinned commit is reachable from the executor's
// actual project main branch. Persist the proof as an ordinary merge receipt.
func (w taskWorkspace) externallyMerged(ctx context.Context, item assistant.Item) (assistant.TaskMerge, error) {
	var empty assistant.TaskMerge
	page, err := w.catalog(ctx)
	if err != nil {
		return empty, err
	}
	if slices.ContainsFunc(page.Worktrees, func(t protocol.Worktree) bool { return t.ID == item.Worktree }) {
		return empty, nil
	}
	for _, main := range page.Worktrees {
		if !main.Main || main.Project == nil || *main.Project != item.Project {
			continue
		}
		target, err := w.inspect(ctx, main.ID)
		if err != nil {
			return empty, err
		}
		if !cleanTargetBranch(target) || target.IndexRevision == nil || *target.IndexRevision == "" || *target.Branch == item.Branch || item.ReviewCommit == "" {
			return empty, mergeNeedsReview()
		}
		branch, head, index := *target.Branch, *target.Head, *target.IndexRevision
		rev, err := workspaceResult[protocol.OutputGitRevisionPayload](w.run(ctx, protocol.Command{Kind: "resolve_git_revision", Data: &protocol.CommandResolveGitRevisionPayload{Worktree: main.ID, Revision: "refs/heads/" + *target.Branch, Contains: item.ReviewCommit}}))
		if err != nil {
			return empty, err
		}
		if rev.Commit == "" || rev.Commit != head || (rev.Commit != item.ReviewCommit && (rev.Contains == nil || !*rev.Contains)) {
			return empty, mergeNeedsReview()
		}
		after, err := w.inspect(ctx, main.ID)
		if err != nil {
			return empty, err
		}
		if !cleanTargetBranch(after) || *after.Branch != branch || *after.Head != head || after.IndexRevision == nil || *after.IndexRevision != index {
			return empty, mergeNeedsReview()
		}
		return assistant.TaskMerge{Revision: item.Revision, Source: item.Worktree, Target: main.ID, Branch: item.Branch, Commit: item.ReviewCommit, TargetBranch: branch, ExpectedHead: head, ExpectedIndex: index}, nil
	}
	return empty, mergeNeedsReview()
}

func (s *BoardService) finalizeCompletedTaskFollowUps(ctx context.Context, host native.Host, completed assistant.Item) []uint64 {
	if s == nil || s.store == nil || completed.Status != assistant.Done {
		return nil
	}
	var resolved []uint64
	owner, ok := taskHasDeskOwner(completed)
	if !ok {
		return nil
	}
	for _, oldID := range completed.Resolves.Slice() {
		other, found, err := s.store.Item(oldID)
		if err != nil || !found || other.ID == completed.ID || other.Project != completed.Project || other.Node != completed.Node || other.Finished() || other.Status == assistant.InReview || other.NeedsOwnerAction() || other.ManagedWorktree {
			continue
		}
		if key, ok := taskHasDeskOwner(other); !ok || owner != key {
			continue
		}
		note := fmt.Sprintf("Resolved by #T-%d", completed.ID)
		done, delta, err := s.store.ResolveLinkedWithDelta(ctx, completed, other.ID, other.Revision, note, false)
		if err != nil {
			continue
		}
		resolved = append(resolved, other.ID)
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		removeNeedsInputSchedulesForItem(ctx, host, other.ID, "")
		s.emitFeedback(ctx, done, protocol.TaskFeedbackAccepted, "Resolved", note, false)
	}
	// Retry cleanup for any already-Done sibling task whose temporary managed
	// worktree removal previously failed due to a transient lock or restart.
	if completed.Project != (protocol.ProjectID{}) {
		if items, err := s.store.List(); err == nil {
			for _, other := range items {
				if other.ID == completed.ID || other.Project != completed.Project || other.Status != assistant.Done ||
					!other.ManagedWorktree || other.Worktree == (protocol.WorktreeID{}) || strings.TrimSpace(other.Branch) == "" {
					continue
				}
				if receipt, rerr := s.store.TaskMerge(other.ID); rerr == nil && receipt.Accepted && receipt.Source == other.Worktree && receipt.Branch == other.Branch {
					if w, werr := taskWorkspaceFor(host, other); werr == nil {
						s.cleanTaskWorktree(ctx, w, other, receipt)
					}
				} else {
					s.cleanupManagedWorktreeBestEffort(ctx, host, other)
				}
			}
		}
	}
	return resolved
}

// A review session cannot grant itself write access. Check both the execution
// session and the current authority bound to the original dispatch.
func (s *BoardService) canAutoMergeWorkspace(ctx context.Context, host native.Host, item assistant.Item) bool {
	if s == nil || s.store == nil || host == nil || !item.ManagedWorktree || item.Worktree == (protocol.WorktreeID{}) ||
		item.Branch == "" || item.ReviewCommit == "" || item.Assignment == (protocol.SessionID{}) ||
		item.Status != assistant.InReview || item.NeedsPeerReview() || item.NeedsInput != "" || item.OwnerAsk != "" {
		return false
	}
	charter, _, err := s.store.ReadProjectSettings(item.Project)
	if err != nil || !item.HasDeliveryProof(assistant.AcceptanceRuleHash(charter.AcceptanceCommands)) {
		return false
	}
	if _, ok := host.(native.WorkspaceRequestHost); !ok {
		return false
	}
	return s.hasAutoMergePermission(ctx, host, item)
}

func (s *BoardService) hasAutoMergePermission(ctx context.Context, host native.Host, item assistant.Item) bool {
	execution, err := host.ReadSession(ctx, item.Assignment)
	if err != nil || execution.ID != item.Assignment || execution.Archived || execution.Config.Permission != protocol.PermissionFull {
		return false
	}
	permission, err := s.boundTaskPermission(ctx, host, item)
	return err == nil && permission == protocol.PermissionFull
}

// Git preflight can outlive a session or authority change. Recheck before
// admitting a new automatic merge, leaving existing receipts recoverable.
func (s *BoardService) pinReviewedMerge(ctx context.Context, host native.Host, item assistant.Item, receipt assistant.TaskMerge) error {
	if receipt.Automatic && !s.hasAutoMergePermission(ctx, host, item) {
		return permissionDenied("automatic merge authorization changed during review")
	}
	return s.store.SetTaskMerge(ctx, item.ID, receipt)
}

func (s *BoardService) mergeTaskWorktree(ctx context.Context, host native.Host, before assistant.Item, revision uint64) (taskWorktreeMergeResult, error) {
	return s.mergeTaskWorktreeWithOptions(ctx, host, before, revision, true, false)
}

func (s *BoardService) mergeTaskWorktreeWithOptions(ctx context.Context, host native.Host, before assistant.Item, revision uint64, postAlert, preReview bool) (taskWorktreeMergeResult, error) {
	return s.mergeTaskWorktreePinned(ctx, host, before, revision, postAlert, preReview, nil)
}

// A recovery pass can only reconcile the observed receipt. Never start a
// new merge if a concurrent action has already changed or released it.
func (s *BoardService) mergeTaskWorktreePinned(ctx context.Context, host native.Host, before assistant.Item, revision uint64, postAlert, preReview bool, pinned *assistant.TaskMerge) (taskWorktreeMergeResult, error) {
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
	if pinned != nil && *pinned != receipt {
		return result, mapStoreErr(assistant.ErrRevisionConflict)
	}
	accepted := receipt.Accepted && receipt.Revision == revision && item.Status == assistant.Done
	inReviewOrPreReview := item.Status == assistant.InReview || (preReview && item.PendingMergeDelivery())
	if !accepted && (item.Revision != revision || !inReviewOrPreReview || !item.ManagedWorktree || item.Worktree == (protocol.WorktreeID{}) || item.Branch == "") {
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
		if receipt == (assistant.TaskMerge{}) {
			if checked, err := s.validateAcceptance(ctx, host, item); err != nil {
				if checked.Revision != item.Revision {
					result.Item = checked
				}
				return result, mapStoreErr(err)
			}
			if preReview && !item.HasDeliveryProof(item.Acceptance.RuleHash) {
				return result, mapStoreErr(assistant.ErrAcceptanceRequired)
			}
			receipt, err = w.externallyMerged(ctx, item)
			if err != nil {
				return result, err
			}
			if receipt != (assistant.TaskMerge{}) {
				receipt.Automatic = preReview
				err = s.pinReviewedMerge(ctx, host, item, receipt)
			} else {
				receipt, err = s.applyReviewedMerge(ctx, host, w, item, receipt, preReview)
			}
		} else if receipt.RequestID == (protocol.RequestID{}) {
			// No local merge request exists. On restart re-prove the external
			// merge against the same named main branch before accepting it.
			var proof assistant.TaskMerge
			proof, err = w.externallyMerged(ctx, item)
			if err == nil && (proof.Target != receipt.Target || proof.TargetBranch != receipt.TargetBranch || proof.Commit != receipt.Commit || proof.Revision != receipt.Revision || proof.Source != receipt.Source || proof.Branch != receipt.Branch) {
				err = mergeNeedsReview()
			}
		} else {
			receipt, err = s.applyReviewedMerge(ctx, host, w, item, receipt, preReview)
		}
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
		if postAlert {
			s.postSignedTaskAlert(ctx, item, fmt.Sprintf("merged:%d:%s", item.ID, receipt.Branch), fmt.Sprintf("[#T-%d](sailry-task://%d) %s.", item.ID, item.ID, note))
		}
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
