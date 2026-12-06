package gitnode

import (
	"context"
	"encoding/json"

	git "github.com/sailry/sailry-code/modules/code/git/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.ModuleServiceProvider = (*module)(nil)

type gitModuleService struct {
	mod    *module
	repo   *git.Service
	cancel context.CancelFunc
}

var _ native.ProfileModuleService = (*gitModuleService)(nil)

func (m *module) OpenModuleService(ctx context.Context, profilePath string) (native.ModuleService, error) {
	m.mu.Lock()
	shared := m.repo
	m.mu.Unlock()
	if shared != nil {
		return &gitModuleService{mod: m, repo: shared}, nil
	}
	host, _, ok := native.ModuleCallEnvironment(ctx)
	var env []string
	if ok && host != nil {
		env = host.TerminalEnvironment()
	}
	svcCtx, cancel := context.WithCancel(ctx)
	repo := git.NewService(svcCtx, git.Options{
		Environment: env,
		Profile:     profilePath,
	})
	return &gitModuleService{mod: m, repo: repo, cancel: cancel}, nil
}

func (s *gitModuleService) service() *git.Service {
	if s.mod != nil {
		s.mod.mu.Lock()
		shared := s.mod.repo
		s.mod.mu.Unlock()
		if shared != nil {
			return shared
		}
	}
	return s.repo
}

func (*gitModuleService) AllowProfileScope() bool { return true }

func (s *gitModuleService) Close() error {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
	return nil
}

func decodeGitInput[T any](raw json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "invalid git module input"}
	}
	return v, nil
}

func marshalModuleOutput(value any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, err
	}
	if value == nil {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(value)
}

func (s *gitModuleService) Call(ctx context.Context, _ protocol.NodeID, _ protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "git host is unavailable"}
	}
	var target struct {
		Worktree protocol.WorktreeID `json:"worktree"`
	}
	if err := json.Unmarshal(call.Input, &target); err != nil || target.Worktree == (protocol.WorktreeID{}) {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "git action requires a worktree"}
	}
	root, err := host.WorkspaceRoot(ctx, target.Worktree, false)
	if err != nil {
		return nil, err
	}
	switch call.Action {
	case "inspect_git":
		in, err := decodeGitInput[protocol.CommandInspectGitPayload](call.Input)
		if err != nil {
			return nil, err
		}
		if in.Fresh {
			return marshalModuleOutput(s.service().FreshStatus(ctx, root))
		}
		return marshalModuleOutput(s.service().Status(ctx, root))
	case "read_git_head":
		return marshalModuleOutput(s.service().Head(ctx, root))
	case "read_git_diff":
		in, err := decodeGitInput[protocol.CommandReadGitDiffPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Diff(ctx, root, in.Path, in.Scope))
	case "read_git_log":
		in, err := decodeGitInput[protocol.CommandReadGitLogPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Log(ctx, root, in))
	case "read_git_commit":
		in, err := decodeGitInput[protocol.CommandReadGitCommitPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Commit(ctx, root, in.Commit))
	case "read_git_show":
		in, err := decodeGitInput[protocol.CommandReadGitShowPayload](call.Input)
		if err != nil {
			return nil, err
		}
		out, err := s.service().Show(ctx, root, in)
		return marshalModuleOutput(out.Data, err)
	case "read_git_blame":
		in, err := decodeGitInput[protocol.CommandReadGitBlamePayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Blame(ctx, root, in))
	case "list_git_branches":
		return marshalModuleOutput(s.service().Branches(ctx, root))
	case "resolve_git_revision":
		in, err := decodeGitInput[protocol.CommandResolveGitRevisionPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().InspectRevision(ctx, root, in))
	case "read_git_stash":
		in, err := decodeGitInput[protocol.CommandReadGitStashPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().StashDiff(ctx, root, in.Commit))
	case "read_git_output":
		return marshalModuleOutput(protocol.OutputGitOutputPayload{Text: s.service().Output(root)}, nil)
	case "list_git_remote_tags":
		in, err := decodeGitInput[protocol.CommandListGitRemoteTagsPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().RemoteTags(ctx, root, in.Remote))
	case "list_git_changes":
		in, err := decodeGitInput[protocol.CommandListGitChangesPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Changes(ctx, root, in))
	case "read_git_change":
		in, err := decodeGitInput[protocol.CommandReadGitChangePayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Change(ctx, root, in))
	case "read_git_context":
		in, err := decodeGitInput[protocol.CommandReadGitContextPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().Context(ctx, root, in))
	case "apply_git_hunk":
		in, err := decodeGitInput[protocol.CommandApplyGitHunkPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().ApplyHunk(ctx, root, in))
	case "update_git_index":
		in, err := decodeGitInput[protocol.CommandUpdateGitIndexPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().UpdateIndex(ctx, root, in))
	case "create_git_commit":
		in, err := decodeGitInput[protocol.CommandCreateGitCommitPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().CreateCommit(ctx, root, in))
	case "create_git_branch":
		in, err := decodeGitInput[protocol.CommandCreateGitBranchPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().CreateBranch(ctx, root, in.Name, in.Commit))
	case "rename_git_branch":
		in, err := decodeGitInput[protocol.CommandRenameGitBranchPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().RenameBranch(ctx, root, in.Name, in.NewName, in.Commit))
	case "delete_git_branch":
		in, err := decodeGitInput[protocol.CommandDeleteGitBranchPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(protocol.OutputGitBranchDeletedPayload{Name: in.Name}, s.service().DeleteBranch(ctx, root, in))
	case "switch_git_branch":
		in, err := decodeGitInput[protocol.CommandSwitchGitBranchPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().SwitchBranch(ctx, root, in))
	case "merge_git_branch":
		in, err := decodeGitInput[protocol.CommandMergeGitBranchPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(s.service().MergeBranch(ctx, root, in))
	case "run_git_action":
		in, err := decodeGitInput[protocol.CommandRunGitActionPayload](call.Input)
		if err != nil {
			return nil, err
		}
		return marshalModuleOutput(nil, s.service().Action(ctx, root, in))
	default:
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "unknown git action"}
	}
}
