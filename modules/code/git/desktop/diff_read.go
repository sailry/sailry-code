package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *repository) readDiff(relative, scope string) {
	if relative == "" || relative == ":changes" {
		return
	}
	if p.host.TurnReview() {
		if p.Project.Git.UsesFileDiff(relative) {
			p.host.ReadFile(relative)
			p.host.ReadCheckpointHunks(relative)
		}
		return
	}
	key := scope + "/" + relative
	if p.diffs[key] {
		p.projectDiff(relative, scope, p.diffContents[key], p.manualDiffs[key].diff)
		if p.Project.Git.UsesFileDiff(relative) && !p.manualDiffs[key].diff.Binary {
			p.host.ReadFile(relative)
		}
		return
	}
	value := protocol.GitDiffScope(scope)
	if value == "" {
		value = protocol.GitDiffScopeAll
	}
	captured := workspaceGitDiff{index: p.status.IndexRevision, head: p.status.Head, branch: p.status.Branch}
	p.read("diff/"+key, codecmd.MustCommand("git", "read_git_diff", true, protocol.CommandReadGitDiffPayload{Worktree: p.host.Worktree, Path: relative, Scope: value}), func(c *ui.Context, out protocol.Output) {
		diff, ok := codecmd.Decode[protocol.GitDiff](out)
		if !ok || p.host.TurnReview() || !p.usesDiff(relative) {
			return
		}
		p.diffs[key] = true
		if p.manualDiffs == nil {
			p.manualDiffs = map[string]workspaceGitDiff{}
		}
		captured.diff = diff
		p.manualDiffs[key] = captured
		if p.diffContents == nil {
			p.diffContents = map[string][]native.WorkspaceHunk{}
		}
		p.diffContents[key] = native.ParseDiff(diff.Text)
		p.projectDiff(relative, scope, p.diffContents[key], diff)
		p.diffChanged(relative)
		// An individual text diff compares the captured file revision when
		// applying a hunk. The combined view and binary files need no body.
		if !diff.Binary && p.Project.Git.UsesFileDiff(relative) {
			p.host.ReadFile(relative)
		}
		p.host.ReadCheckpointHunks(relative)
	})
}
func (p *repository) projectDiff(relative, scope string, hunks []native.WorkspaceHunk, source protocol.GitDiff) {
	row, ok := p.changeIndex[relative]
	if p.changeIndex == nil {
		// A preview or a restored workspace can have changes before its first status read.
		for i := range p.Data.Changes {
			if p.Data.Changes[i].Path == relative {
				row, ok = i, true
				break
			}
		}
	}
	if ok && row < len(p.Data.Changes) && p.Data.Changes[row].Path == relative {
		p.Data.Changes[row].Hunks = hunks
		p.Data.Changes[row].Diff = native.WorkspaceDiffState{Scope: scope, Binary: source.Binary, Partial: source.Truncated, Size: source.Size}
	}
}
