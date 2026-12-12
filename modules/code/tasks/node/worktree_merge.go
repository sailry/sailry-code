package tasksnode

import (
	"context"
	"errors"
	"fmt"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func mergeBranchCommand(r assistant.TaskMerge) protocol.Command {
	return protocol.Command{Kind: "merge_git_branch", Data: &protocol.CommandMergeGitBranchPayload{
		Worktree: r.Target, Name: r.Branch, Commit: r.Commit, ExpectedBranch: r.TargetBranch,
		ExpectedHead: r.ExpectedHead, ExpectedIndex: r.ExpectedIndex,
	}}
}

var errActiveTargetOperation = errors.New("the main worktree has an active Git operation")

func mergeNeedsReview() error {
	return &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "the reviewed checkout changed. Return the task for a new review or cancel it"}
}

func missingReviewCommit() error {
	return &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "this delivery has no recorded clean commit. Return the task and submit its worktree for review again"}
}

func mergeOutcomeUnknown() error {
	return &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "the original Git merge is awaiting confirmation"}
}

func (s *BoardService) applyReviewedMerge(ctx context.Context, host native.Host, w taskWorkspace, item assistant.Item, r assistant.TaskMerge, auto bool) (assistant.TaskMerge, error) {
	if r.NeedsReview {
		return r, mergeNeedsReview()
	}
	runner, ok := host.(native.WorkspaceRequestHost)
	if !ok {
		return r, &protocol.Fault{Code: protocol.ErrorCodeNotConfigured, Message: "workspace request recovery is unavailable"}
	}
	node := item.ExecutionNode
	if node == (protocol.NodeID{}) {
		node = host.LocalNodeID()
	}
	if r == (assistant.TaskMerge{}) {
		pinned, target, err := w.prepareMerge(ctx, item, item.ReviewCommit)
		if err != nil {
			return r, err
		}
		r = pinned
		r.Automatic = auto
		r.ExpectedHead, r.ExpectedIndex = *target.Head, *target.IndexRevision
		request := protocol.NewRequest(node, mergeBranchCommand(r))
		r.RequestID, r.RequestVersion = request.ID, request.Version
		if err := s.pinReviewedMerge(ctx, host, item, r); err != nil {
			return r, mapStoreErr(err)
		}
		if r.Commit == r.ExpectedHead {
			return r, nil
		}
		err = s.submitReviewedMerge(ctx, runner, w, item.ID, r, request)
		if err == nil || !auto {
			return r, err
		}
		// A lost response may hide a successful merge. Inspect the original
		// admission under this guard before asking the owner for a decision.
		if pending, lookupErr := s.store.TaskMerge(item.ID); lookupErr != nil || pending != r {
			return r, err
		}
	}
	if r.Revision != item.Revision || r.Source != item.Worktree || r.Branch != item.Branch {
		return r, mapStoreErr(assistant.ErrRevisionConflict)
	}
	request := protocol.Request{Target: node, Version: r.RequestVersion, ID: r.RequestID, Command: mergeBranchCommand(r)}
	outcome := protocol.RequestOutcome{Kind: "unrecorded"}
	if r.RequestID != (protocol.RequestID{}) {
		var err error
		outcome, err = runner.InspectWorkspaceRequest(ctx, request)
		if err != nil {
			return r, err
		}
	}
	if outcome.Kind == "admitted" {
		return r, mergeOutcomeUnknown()
	}
	// Resolve the named target on the executor even when the task branch moved
	// or its checkout disappeared. A merge commit can contain the reviewed tip
	// through either parent.
	revision, err := workspaceResult[protocol.OutputGitRevisionPayload](w.run(ctx, protocol.Command{
		Kind: "resolve_git_revision", Data: &protocol.CommandResolveGitRevisionPayload{
			Worktree: r.Target, Revision: "refs/heads/" + r.TargetBranch, Contains: r.Commit,
		},
	}))
	if err != nil {
		return r, err
	}
	if revision.Commit == r.Commit || revision.Contains != nil && *revision.Contains {
		return r, nil
	}
	if revision.Commit == "" || revision.Contains == nil {
		return r, mergeOutcomeUnknown()
	}
	switch outcome.Kind {
	case "not_admitted":
		// Recovery may release the card for an owner decision. Only a fresh,
		// explicit owner retry may submit the original command again.
		if auto {
			reason := &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "the executor did not admit the merge request"}
			return r, s.releaseUnmerged(ctx, w, item.ID, r, reason, false)
		}
		// Only the original command may be sent. The executor checks its frozen
		// source commit, target HEAD, branch and index again on admission.
		source, err := w.inspect(ctx, r.Source)
		if err != nil {
			return r, err
		}
		if cleanBranch(source) && *source.Branch == r.Branch && *source.Head == r.Commit {
			return r, s.submitReviewedMerge(ctx, runner, w, item.ID, r, request)
		}
	case "completed":
		value, err := workspaceResult[protocol.CompletedRequest](protocol.Output{Data: outcome.Data}, nil)
		if err != nil || (value.Ok == nil) == (value.Err == nil) {
			return r, mergeOutcomeUnknown()
		}
		if value.Err != nil {
			return r, s.releaseUnmerged(ctx, w, item.ID, r, value.Err, value.Err.Code == protocol.ErrorCodeOutcomeUnknown)
		}
		// The recorded merge succeeded, but its target history was rewritten.
	case "unknown":
		// The executor closed this admission on restart. A Git operation left
		// in progress still needs to settle before the card can be released.
	default:
		return r, mergeOutcomeUnknown()
	}
	return r, s.releaseUnmerged(ctx, w, item.ID, r, mergeNeedsReview(), outcome.Kind == "unknown")
}

func (s *BoardService) submitReviewedMerge(ctx context.Context, runner native.WorkspaceRequestHost, w taskWorkspace, id uint64, r assistant.TaskMerge, request protocol.Request) error {
	output, err := runner.RunWorkspaceRequest(ctx, request)
	if err == nil {
		if output.Kind != "git_merged" {
			return mergeOutcomeUnknown()
		}
		return nil
	}
	if f, ok := errors.AsType[*protocol.Fault](err); ok {
		switch f.Code {
		case protocol.ErrorCodeConflict, protocol.ErrorCodeRevisionConflict, protocol.ErrorCodeInvalidRequest,
			protocol.ErrorCodeBusy, protocol.ErrorCodePermissionDenied, protocol.ErrorCodeNotConfigured, protocol.ErrorCodeNotFound:
			return s.releaseUnmerged(ctx, w, id, r, err, false)
		}
	}
	return err
}

func (s *BoardService) releaseUnmerged(ctx context.Context, w taskWorkspace, id uint64, r assistant.TaskMerge, reason error, uncertain bool) error {
	branches, err := workspaceResult[protocol.GitBranches](w.run(ctx, protocol.Command{
		Kind: "list_git_branches", Data: &protocol.CommandListGitBranchesPayload{Worktree: r.Target},
	}))
	if err != nil {
		return errors.Join(reason, err)
	}
	// A branch, HEAD and freshly observed index do not establish ownership
	// of an active merge. Never abort the user's operation from the board.
	if branches.Kind != protocol.RepositoryKindReady || (branches.Sync.Operation != nil && uncertain) {
		return errors.Join(reason, mergeOutcomeUnknown())
	}
	source, err := w.inspect(ctx, r.Source)
	if err != nil {
		if fault, ok := errors.AsType[*protocol.Fault](err); !ok || fault.Code != protocol.ErrorCodeNotFound {
			return errors.Join(reason, err)
		}
	}
	if !cleanBranch(source) || *source.Head != r.Commit || *source.Branch != r.Branch {
		r.NeedsReview = true
		return errors.Join(mergeNeedsReview(), s.store.SetTaskMerge(ctx, id, r))
	}
	if branches.Sync.Operation != nil {
		// An active target is an owner decision, not a source rework request.
		reason = fmt.Errorf("%w: %w", errActiveTargetOperation, reason)
	}
	return errors.Join(reason, s.store.SetTaskMerge(ctx, id, assistant.TaskMerge{}))
}
