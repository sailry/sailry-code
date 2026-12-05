package worktreesnode

import (
	"context"
	"encoding/json"

	git "github.com/sailry/sailry-code/modules/code/git/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

var _ native.ModuleServiceProvider = (*module)(nil)

type worktreesModuleService struct {
	mod    *module
	repo   *git.Service
	cancel context.CancelFunc
}

var _ native.ProfileModuleService = (*worktreesModuleService)(nil)

func (m *module) OpenModuleService(ctx context.Context, profilePath string) (native.ModuleService, error) {
	m.mu.Lock()
	shared := m.repo
	m.mu.Unlock()
	if shared != nil {
		return &worktreesModuleService{mod: m, repo: shared}, nil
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
	return &worktreesModuleService{mod: m, repo: repo, cancel: cancel}, nil
}

func (s *worktreesModuleService) service() *git.Service {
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

func (*worktreesModuleService) AllowProfileScope() bool { return true }

func (s *worktreesModuleService) Close() error {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (s *worktreesModuleService) Call(ctx context.Context, _ protocol.NodeID, _ protocol.RequestID, call protocol.NativeModuleCall) (json.RawMessage, error) {
	host, _, ok := native.ModuleCallEnvironment(ctx)
	if !ok || host == nil {
		return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "worktrees host is unavailable"}
	}
	switch call.Action {
	case "list_worktrees":
		var in struct {
			Worktree protocol.WorktreeID `json:"worktree"`
		}
		if err := json.Unmarshal(call.Input, &in); err != nil || in.Worktree == (protocol.WorktreeID{}) {
			return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "list_worktrees requires a worktree"}
		}
		root, err := host.WorkspaceRoot(ctx, in.Worktree, false)
		if err != nil {
			return nil, err
		}
		value, err := s.service().ListWorktrees(ctx, root)
		if err != nil {
			return nil, err
		}
		return json.Marshal(value)
	default:
		return nil, &protocol.Fault{Code: protocol.ErrorCodeInvalidRequest, Message: "unknown worktrees action"}
	}
}
