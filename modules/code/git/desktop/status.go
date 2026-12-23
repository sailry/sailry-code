package desktop

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *repository) refreshExplicit() {
	// The new snapshot covers all invalidations received before this click.
	p.stopTimer()
	p.pending, p.watchBackoff = false, 0
	if p.cancelSnapshot != nil {
		p.cancelSnapshot()
		p.cancelSnapshot, p.snapshotContext = nil, nil
		for key := range p.loading {
			if snapshotRead(key) {
				delete(p.loading, key)
			}
		}
		p.view.log.Loading = false
	}
	clear(p.readReported)
	if p.host.PublishInspectionNotice != nil {
		p.host.PublishInspectionNotice("")
	}
	p.readGit()
}

func (p *repository) readGit() {
	if p.host.RefreshLocations != nil {
		p.host.RefreshLocations()
	}
	for key := range p.failedReads {
		if strings.HasPrefix(key, "git-") || strings.HasPrefix(key, "diff/") || strings.HasPrefix(key, "hunks/") {
			delete(p.failedReads, key)
		}
	}
	p.diffs = map[string]bool{}
	// A background recheck must not replace the last error with a spinner.
	if p.readReported["git-status"] == "" {
		p.changed(gitInspector)
	}
	p.inspectGit()
}
func (p *repository) inspectGit() {
	p.readResult("git-status", codecmd.MustCommand("git", "inspect_git", true, protocol.CommandInspectGitPayload{Worktree: p.host.Worktree}), func(c *ui.Context, out protocol.Output) error {
		value, ok := codecmd.Decode[protocol.GitStatus](out)
		if !ok {
			return errors.New("inspect_git returned an invalid status")
		}
		// Set the interval before publishing. A synchronous branch read
		// can resume a pending watch before the status callback returns.
		p.watchBackoff = 0
		if value.Truncated && !p.mutationDuringRead {
			// A large worktree can take longer to scan than the watch
			// interval. Leave room for two scan durations (at most
			// three seconds) after it finishes, keeping one trailing
			// read even if writes continue throughout the scan.
			elapsed := time.Since(p.gitLastRead)
			p.watchBackoff = elapsed + min(2*elapsed, 3*time.Second)
		}
		p.status = value
		p.summary = summarizeChanges(value)
		p.host.PublishStatus(value, true)
		p.projectStatus(value)
		if value.Kind != protocol.RepositoryKindDirectory {
			p.logDirty = true
			p.changed(gitLog)
			p.readGitBranches()
		} else {
			p.resetGitHistory()
			p.Data.Repo = native.WorkspaceRepository{}
		}
		return nil
	}, func(*ui.Context, error) {
		p.status = protocol.GitStatus{}
		p.summary = nil
		p.host.PublishStatus(protocol.GitStatus{}, false)
		p.SetGitState(native.GitState{})
	})
}
func (p *repository) readGitBranches() {
	p.read("git-branches", codecmd.MustCommand("git", "list_git_branches", true, protocol.CommandListGitBranchesPayload{Worktree: p.host.Worktree}), func(c *ui.Context, out protocol.Output) {
		if value, ok := codecmd.Decode[protocol.GitBranches](out); ok {
			p.branches = value
			p.projectBranches(c, value)
		}
	})
}

// Leaving a review must not turn a pending or failed inspection into a
// writable repository by projecting a zero status.
func (p *repository) resetChanges() {
	defer p.changed(gitChanges)
	if p.status.Kind != "" {
		p.projectStatus(p.status)
	}
}

func (p *repository) projectStatus(value protocol.GitStatus) {
	conflicts := map[string]bool{}
	for _, entry := range value.Entries {
		if entry.Conflicted {
			conflicts[entry.Path] = true
		}
	}
	p.SetGitState(native.GitState{Known: true, Kind: string(value.Kind), Repositories: append([]string(nil), value.Repositories...), Conflicts: conflicts, Head: value.Head != nil, HeadMessage: workspaceString(p.branches.Sync.HeadMessage)})
	if p.host.TurnReview() {
		return
	}
	old := p.Data.Changes
	p.changeIndex = make(map[string]int, len(value.Entries))
	p.Data.Changes = make([]native.WorkspaceChange, 0, len(value.Entries))
	for _, entry := range value.Entries {
		change := native.WorkspaceChange{Path: entry.Path, Staged: workspaceChange(entry.Staged), Unstaged: workspaceChange(entry.Unstaged), Untracked: entry.Untracked, Added: int(entry.Diff.Additions), Removed: int(entry.Diff.Deletions)}
		if entry.Conflicted {
			// An unmerged path is a change still to be staged.
			change.Unstaged = "U"
		}
		change.Status = change.Unstaged
		if change.Status == "" {
			change.Status = change.Staged
		}
		if entry.Untracked {
			change.Status = "A"
		}
		p.changeIndex[entry.Path] = len(p.Data.Changes)
		p.Data.Changes = append(p.Data.Changes, change)
	}
	for i := range old {
		if row, ok := p.changeIndex[old[i].Path]; ok {
			// Keep the metadata and hunks of the same patch until its read settles.
			p.Data.Changes[row].Hunks = old[i].Hunks
			p.Data.Changes[row].Diff = old[i].Diff
		}
	}
	for path := range p.view.diffOpen {
		if _, ok := p.changeIndex[path]; !ok {
			delete(p.view.diffOpen, path)
		}
	}
	if value.Branch != nil {
		p.Data.Repo.Branch = *value.Branch
	} else {
		p.Data.Repo.Branch = ""
	}
	if p.Project.Git.Change() == "" && len(p.Data.Changes) > 0 {
		// The change a host shows first. Its diff opens with the host: a
		// status read opens no tab, and a closed diff stays closed.
		p.Project.Git.First(p.Data.Changes[0].Path)
	}
}
func workspaceChange(kind *protocol.GitChangeKind) string {
	if kind == nil {
		return ""
	}
	switch *kind {
	case protocol.GitChangeKindAdded:
		return "A"
	case protocol.GitChangeKindDeleted:
		return "D"
	case protocol.GitChangeKindRenamed:
		return "R"
	case protocol.GitChangeKindTypeChanged:
		return "T"
	}
	return "M"
}
func (p *repository) projectBranches(c *ui.Context, value protocol.GitBranches) {
	p.SetGitHeadMessage(workspaceString(value.Sync.HeadMessage))
	repo := &p.Data.Repo
	repo.Branches = nil
	repo.Remotes = nil
	repo.Tags = nil
	repo.Stashes = nil
	if value.Current != nil {
		repo.Branch = *value.Current
	} else {
		repo.Branch = ""
	}
	if value.Sync.Upstream != nil {
		repo.Upstream = *value.Sync.Upstream
	} else {
		repo.Upstream = ""
	}
	for _, branch := range value.Entries {
		repo.Branches = append(repo.Branches, native.WorkspaceBranch{Name: branch.Name, Commit: branch.Commit, Remote: branch.Remote, Current: branch.Current, Tracking: value.Sync.Tracking[branch.Name]})
	}
	names := []string{}
	for name := range value.Sync.RemoteUrls {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		repo.Remotes = append(repo.Remotes, native.WorkspaceRemote{Name: name, URL: value.Sync.RemoteUrls[name]})
	}
	for _, tag := range value.Sync.Tags {
		repo.Tags = append(repo.Tags, tag.Name)
	}
	for _, stash := range value.Sync.Stashes {
		repo.Stashes = append(repo.Stashes, stash.Message)
	}
	stashes := []string{}
	for _, stash := range value.Sync.Stashes {
		stashes = append(stashes, stash.Commit)
	}
	tags := map[string]string{}
	for _, tag := range value.Sync.Tags {
		tags[tag.Name] = tag.Commit
	}
	p.view.stashIDs, p.view.tagIDs = stashes, tags
	p.view.operation = value.Sync.Operation != nil
	if pk := &p.view.picker; pk.open {
		switch pk.key {
		case "git_manage_branches":
			pk.items = p.menus(c).management()
		case "git_checkout":
			pk.items = p.menus(c).checkout()
		}
	}
	p.changed(gitRefs)
}
