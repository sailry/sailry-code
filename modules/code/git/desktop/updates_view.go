package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

// Signals belong to a checkout, not to any one page, panel or overlay. Only
// mounted diff bodies subscribe to patches, and only to their own path.
type gitSignals struct {
	status, inspection, refs, log, operations, selection, dialogs *ui.Signal[struct{}]
	view                                                          *ui.Signal[int]
	commit                                                        *ui.Signal[string]
	tall                                                          *ui.Signal[bool]
	options                                                       *ui.Signal[commitOptions]
	nav                                                           *ui.Signal[changeNav]
	selectedCommit                                                *ui.Signal[string]
	patches                                                       map[string]*patchSignal
}

type commitOptions struct{ amend, signoff, skip bool }
type patchSignal struct {
	refs     int
	revision *ui.Signal[struct{}]
}

func revision() *ui.Signal[struct{}] { return ui.NewSignal(struct{}{}).OwnedWrite() }

func (p *repository) bindings() *gitSignals {
	if p.signals == nil {
		v := &p.view
		v.list, v.history = *ui.NewScrollState(), *ui.NewScrollState()
		p.signals = &gitSignals{
			status: revision(), inspection: revision(), refs: revision(), log: revision(), operations: revision(), selection: revision(), dialogs: revision(),
			view: ui.NewSignal(v.view), commit: ui.NewSignal(v.commit), tall: ui.NewSignal(v.tall), nav: ui.NewSignal(v.nav),
			options: ui.NewSignal(commitOptions{v.amend, v.signoff, v.skip}), selectedCommit: ui.NewSignal(v.commitID),
			patches: make(map[string]*patchSignal),
		}
	}
	return p.signals
}

// ObserveGitRefs lets an open worktree menu follow the branch read that
// completes after the repository status made the trigger available.
func (p *repository) ObserveGitRefs() { p.bindings().refs.Get() }

func (p *repository) changed(update gitUpdate) {
	b := p.signals
	if b == nil {
		return
	}
	v := &p.view
	if update&gitChanges != 0 {
		b.status.Notify()
	}
	if update&gitInspector != 0 {
		b.inspection.Notify()
	}
	if update&gitRefs != 0 {
		b.refs.Notify()
	}
	if update&gitLog != 0 {
		b.log.Notify()
	}
	if update&gitOperations != 0 {
		b.operations.Notify()
	}
	if update&gitSelection != 0 {
		b.selection.Notify()
	}
	if update&gitCommitSelection != 0 {
		b.selectedCommit.Set(v.commitID)
	}
	if update&gitNavigation != 0 {
		b.nav.Set(v.nav)
		b.view.Set(v.view)
	}
	if update&gitDraft != 0 {
		b.commit.Set(v.commit)
		b.options.Set(commitOptions{v.amend, v.signoff, v.skip})
		b.tall.Set(v.tall)
	}
	if update&gitDialogs != 0 {
		b.dialogs.Notify()
	}
}

func (b *gitSignals) patch(path string) *ui.Signal[struct{}] {
	state := b.patches[path]
	if state == nil {
		state = &patchSignal{revision: revision()}
		b.patches[path] = state
	}
	state.refs++
	ui.OnCleanup(func() {
		state.refs--
		if state.refs == 0 {
			delete(b.patches, path)
		}
	})
	return state.revision
}

func (p *repository) diffChanged(path string) {
	if p.signals != nil {
		if patch := p.signals.patches[path]; patch != nil {
			patch.revision.Notify()
		}
	}
}

// The host can project a checkpoint, close a tab, or settle a saved hunk
// without issuing a Git command. These notifications do not start a refresh.
func (p *repository) GitReviewChanged()          { p.changed(gitChanges) }
func (p *repository) GitSelectionChanged()       { p.changed(gitSelection) }
func (p *repository) GitDiffChanged(path string) { p.diffChanged(path) }

// The host snapshots this value on status publication. Only mounted Git
// views subscribe to status, never the enclosing conversation or overview.
func (p *repository) changeSummary() *native.WorkspaceChanges {
	return p.summary
}

// No frame loop drains the watch queue in the retained host. The observer,
// completion and timer all run on the UI thread and use the same throttle.
func (p *repository) resumeWatch() {
	if p.initialized && p.pending {
		p.frame(false)
	}
}
