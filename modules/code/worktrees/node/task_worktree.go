package worktreesnode

import (
	"context"
	"errors"
	"strings"

	git "github.com/sailry/sailry-code/modules/code/git/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func prepareTaskWorktree(ctx context.Context, repo *git.Service, source native.ProjectWorktree, id protocol.WorktreeID, title string) (native.PreparedWorktree, error) {
	var empty native.PreparedWorktree
	base := source.Worktree.Path
	status, err := repo.Head(ctx, base)
	if err != nil {
		return empty, err
	}
	if status.Head == nil {
		return empty, errors.New("the project needs a Git commit before an isolated task can start")
	}
	head := *status.Head
	branch := taskWorktreeBranchName(title, id)
	path, err := repo.CreateManagedWorktree(ctx, base, source.Project.Path, id, protocol.CommandCreateManagedWorktreePayload{
		Project: source.Project.ID, Source: source.Worktree.ID, Branch: branch, ExpectedHead: head,
	})
	if err != nil {
		return empty, err
	}
	discard := func(ctx context.Context) error {
		if err := repo.RemoveWorktree(ctx, path, head, branch); err != nil {
			return err
		}
		current, err := repo.Head(ctx, base)
		if err != nil {
			return err
		}
		if current.Head == nil {
			return errors.New("could not verify the source worktree for branch cleanup")
		}
		return repo.DeleteBranch(ctx, base, protocol.CommandDeleteGitBranchPayload{
			Name: branch, Commit: head, ExpectedHead: *current.Head, ExpectedBranch: current.Branch,
		})
	}
	return native.PreparedWorktree{Path: path, Branch: branch, Discard: discard}, nil
}

func taskWorktreeBranchName(seed string, id protocol.WorktreeID) string {
	var slug strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(seed) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			slug.WriteRune(r)
			prevDash = false
		default:
			if slug.Len() > 0 && !prevDash {
				slug.WriteByte('-')
				prevDash = true
			}
		}
		if slug.Len() >= 28 {
			break
		}
	}
	cleanSlug := strings.Trim(slug.String(), "-")
	suffix := strings.ReplaceAll(id.String(), "-", "")
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	if suffix == "" {
		suffix = "work"
	}
	if cleanSlug == "" {
		return "task/" + suffix
	}
	return "task/" + cleanSlug + "-" + suffix
}
