package desktop

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	gitIndex        = "index"
	gitCommit       = "commit"
	gitSwitch       = "switch"
	gitMerge        = "merge"
	gitDelete       = "delete"
	gitCreate       = "branch_create"
	gitRename       = "branch_rename"
	gitOperation    = "action"
	workspaceAction = "workspace"
)

type repository struct {
	*native.Project
	view    repositoryView
	signals *gitSignals
	host    native.GitWorkspaceHost
	status  protocol.GitStatus

	summary              *native.WorkspaceChanges
	branches             protocol.GitBranches
	logCursor            *protocol.GitLogCursor
	logCommits           map[string]struct{}
	logDirty             bool
	diffs                map[string]bool
	changeIndex          map[string]int
	diffContents         map[string][]native.WorkspaceHunk
	manualDiffs          map[string]workspaceGitDiff
	loading, failedReads map[string]bool
	readContext          context.Context
	cancel               context.CancelFunc
	snapshotContext      context.Context
	cancelSnapshot       context.CancelFunc
	unwatch              func()
	gitLastRead          time.Time
	watchBackoff         time.Duration
	gitRefreshTimer      *time.Timer
	initialized, pending bool
	mutationDuringRead   bool
	running              int
	mutations            map[string]*gitMutation
	readReported         map[string]string
}

func mount(project *native.Project, host native.GitWorkspaceHost) native.GitWorkspaceBinding {
	p := &repository{Project: project, view: newView(), host: host, loading: map[string]bool{}, failedReads: map[string]bool{}, diffs: map[string]bool{}}
	return native.GitWorkspaceBinding{
		State: p, Frame: p.frame, Inspect: p.inspectGit, Refresh: p.refreshExplicit, Release: p.release,
		Prune: p.prune, ResetChanges: p.resetChanges, ReadDiff: p.readDiff,
		Initialize: p.initialize, HasPending: func() bool { return len(p.mutations) != 0 },
		Checkout: p.checkoutControl,

		Changes: p.changeSummary,
	}
}

func (p *repository) scope() context.Context {
	if p.readContext == nil {
		p.readContext, p.cancel = context.WithCancel(p.host.Context)
	}
	return p.readContext
}

func (p *repository) read(key string, command protocol.Command, done func(*ui.Context, protocol.Output), failed ...func(*ui.Context, error)) {
	p.readResult(key, command, func(c *ui.Context, out protocol.Output) error {
		done(c, out)
		return nil
	}, failed...)
}

// Only reads of the current working tree are superseded by an explicit
// refresh. Keep the watcher and user-initiated document reads alive.
func snapshotRead(key string) bool {
	return key == "git-status" || key == "git-branches" || key == "git-log" || strings.HasPrefix(key, "diff/")
}

func (p *repository) readResult(key string, command protocol.Command, done func(*ui.Context, protocol.Output) error, failed ...func(*ui.Context, error)) {
	if p.host.Read == nil || p.loading[key] || p.failedReads[key] {
		return
	}
	ctx := p.scope()
	if snapshotRead(key) {
		if p.snapshotContext == nil {
			p.snapshotContext, p.cancelSnapshot = context.WithCancel(ctx)
		}
		ctx = p.snapshotContext
	}
	p.loading[key] = true
	if key == "git-status" {
		p.gitLastRead = time.Now()
		p.mutationDuringRead = false
	}
	p.host.Read(ctx, command, func(c *ui.Context, out protocol.Output, err error) {
		if ctx.Err() != nil {
			return
		}
		delete(p.loading, key)
		if err == nil {
			err = done(c, out)
		}
		if err != nil {
			p.failedReads[key] = true
			for _, run := range failed {
				run(c, err)
			}
		}
		_, action, _ := codecmd.ActionOf(command)
		previous := p.readReported[key]
		p.reportRead(c, key, action, err)
		if key == "git-status" {
			if previous != "" && previous == p.readReported[key] {
				// Let the first change test recovery promptly. Only slow down
				// subsequent watch pulses while the same error remains visible.
				// A quiet repository never schedules a retry on its own.
				p.gitLastRead = time.Now()
				p.watchBackoff = min(30*time.Second, max(5*time.Second, 2*p.watchBackoff))
			} else {
				if err != nil {
					p.watchBackoff = 0
				}
				p.changed(gitChanges)
			}
		}
		if p.pending && snapshotRead(key) {
			p.resumeWatch()
		}
	})
}

func (p *repository) frame(invalidated bool) {
	if p.host.Observe == nil {
		return
	}
	ctx := p.scope()
	if p.unwatch == nil {
		p.unwatch, _ = p.host.Observe(ctx, func() {
			if ctx.Err() == nil {
				p.pending = true
				p.resumeWatch()
			}
		})
	}
	if !p.initialized {
		p.initialized = true
		p.pending = false
		p.readGit()
		return
	}
	// A completed workspace mutation is stronger evidence than a watch
	// pulse. Give it the normal refresh interval even after failures.
	if invalidated && p.loading["git-status"] {
		p.mutationDuringRead = true
	}
	if invalidated && p.watchBackoff > 0 {
		p.stopTimer()
		p.watchBackoff = 0
	}
	p.pending = p.pending || invalidated
	if !p.pending || p.loading["git-status"] || p.loading["git-branches"] || p.loading["git-log"] {
		return
	}
	// Coalesce watch pulses without deferring an explicit refresh.
	remaining := max(750*time.Millisecond, p.watchBackoff) - time.Since(p.gitLastRead)
	if remaining > 0 {
		if p.gitRefreshTimer == nil {
			var timer *time.Timer
			timer = time.AfterFunc(remaining, func() {
				p.host.Post(func(*ui.Context) {
					if ctx.Err() == nil && p.gitRefreshTimer == timer {
						p.gitRefreshTimer = nil
						p.resumeWatch()
					}
				})
			})
			p.gitRefreshTimer = timer
		}
		return
	}
	p.stopTimer()
	p.pending = false
	p.readGit()
}

func (p *repository) stopTimer() {
	if p.gitRefreshTimer != nil {
		p.gitRefreshTimer.Stop()
		p.gitRefreshTimer = nil
	}
}

func (p *repository) release() {
	if p.cancel != nil {
		p.cancel()
		p.cancel, p.readContext = nil, nil
		p.cancelSnapshot, p.snapshotContext = nil, nil
	}
	if p.unwatch != nil {
		p.unwatch()
		p.unwatch = nil
	}
	p.stopTimer()
	p.watchBackoff = 0
	p.initialized, p.pending = false, false
	clear(p.loading)
	clear(p.failedReads)
	p.resetGitHistory()
	clear(p.view.expanded)
	clear(p.view.diffOpen)
	p.view.chord, p.view.second = false, false
	p.view.picker, p.view.confirm = picker{}, confirm{}
	p.changed(gitDialogs)
	clear(p.readReported)
	if p.host.PublishInspectionNotice != nil {
		p.host.PublishInspectionNotice("")
	}
	clear(p.diffs)
	p.changeIndex = nil
	clear(p.diffContents)
	clear(p.manualDiffs)
	if !p.host.TurnReview() {
		for i := range p.Data.Changes {
			p.Data.Changes[i].Hunks = nil
			p.Data.Changes[i].Diff = native.WorkspaceDiffState{}
		}
	}
}

// The combined view only owns patches for paths still in the status list.
func (p *repository) usesDiff(path string) bool {
	if _, changed := p.changeIndex[path]; p.changeIndex != nil && !changed {
		return p.Git.UsesFileDiff(path)
	}
	return p.Git.UsesDiff(path)
}

func (p *repository) prune() {
	var released map[string]bool
	for key := range p.diffContents {
		_, relative, _ := strings.Cut(key, "/")
		if p.usesDiff(relative) {
			continue
		}
		delete(p.diffs, key)
		delete(p.manualDiffs, key)
		delete(p.diffContents, key)
		delete(p.failedReads, "diff/"+key)
		if released == nil {
			released = make(map[string]bool)
		}
		released[relative] = true
	}
	if len(released) != 0 && !p.host.TurnReview() {
		for i := range p.Data.Changes {
			if released[p.Data.Changes[i].Path] {
				p.Data.Changes[i].Hunks = nil
				p.Data.Changes[i].Diff = native.WorkspaceDiffState{}
			}
		}
	}
}

func (p *repository) initialize(done func(bool)) {
	p.mutateNamed(workspaceAction, p.gitCommand(p.status, protocol.GitAction{Kind: "initialize"}), func(c *ui.Context, out protocol.Output) {
		ok := out.Kind != ""
		if ok {
			if p.readContext != nil {
				p.readGit()
			}
			kit.Toast(c, kit.Done, i18n.T(c, "workspace_completed"))
		}
		done(ok)
	})
}

func (p *repository) workspaceError(c *ui.Context, code protocol.ErrorCode, message string) {
	p.host.Report(c, &protocol.Fault{Code: code, Message: message})
}

func (p *repository) hunk(c *ui.Context, relative string, index int, action string) {
	if action == "keep" {
		return
	}
	for _, change := range p.Data.Changes {
		if change.Path == relative && index >= 0 && index < len(change.Hunks) {
			displayed := change.Hunks[index]
			if p.host.ApplyCheckpointHunk(c, relative, displayed, action) {
				return
			}
			p.manualGitHunk(c, relative, displayed, action)
			return
		}
	}
	p.workspaceError(c, protocol.ErrorCodeRevisionConflict, "hunk source is not loaded")
}
