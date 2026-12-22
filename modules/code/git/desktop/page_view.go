package desktop

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func render(c *ui.Context, app *native.App, project *native.Project) {
	column := ui.Column().Key(native.Changes).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
	size := column.Size()
	column.Children(func() {
		pr := viewOf(project)
		// Shell tab selection can change without a Git action. Only publish a
		// change when the active diff or its scope actually changes.
		ui.Watch(func() [2]string {
			app.Observe()
			return [2]string{project.Git.Change(), project.Git.Scope()}
		}, func(_, _ [2]string) { pr.GitSelectionChanged() })
		project.ActionDialog(c)
		narrow := ui.NewMemo(func() bool { return native.NarrowDiff(size.Get().Width) })
		pr.document(c, project.Git.Change, narrow.Get)
		pr.GitDialogs(c)
	})
}

func details(c *ui.Context, app *native.App, project *native.Project) {
	reveal := app.RevealResourceFile()
	if show := reveal; show != nil {
		reveal = func(path string) { show(path); app.Notify() }
	}
	ui.Column().Key(native.Changes).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
		viewOf(project).GitRepository(c, true, false, func(path string) { project.Git.Show(path); app.Notify() }, reveal)
	})
}

func renderPanel(c *ui.Context, state *native.PanelState, tab native.PanelTab) {
	project := state.GitProject()
	if project == nil {
		kit.Result(c, kit.ResultProps{Icon: icons.Network, Title: i18n.T(c, "resource_project_empty")}).Style(s.Grow(1), s.Justify(s.Center))
		return
	}
	pr := viewOf(project)
	box := ui.Column().Key("git").Style(s.Grow(1), s.MinHeight(0))
	pr.GitKeys(c, box)
	owns := state.OwnsResource(tab)
	var reveal func(string)
	if state.RegisteredResource(native.Files) {
		reveal = func(path string) { state.Show(native.PanelTab{Kind: native.Files, ID: path}) }
	}
	box.Children(func() {
		native.WorkspacePair(c, "changes", &pr.view.side, gitLeast,
			func(narrow bool) {
				// Captured documents belong to this tab, not to the current worktree
				// selection. Mount their file list inside the pair's layout scope.
				if !pr.RenderCapturedDiff(c, tab.ID, narrow) {
					pr.document(c, func() string { return tab.ID }, func() bool { return narrow })
				}
			},
			func(stacked bool) {
				pr.GitRepository(c, owns, stacked, func(path string) { state.Show(native.PanelTab{Kind: native.Changes, ID: path}) }, reveal)
			})
	})
	if owns {
		pr.GitDialogs(c)
	}
}

func (pr *repository) document(c *ui.Context, current func() string, narrow func() bool) {
	b := pr.bindings()
	// Re-selecting the combined view must not replace its individual editors.
	combined := ui.NewMemo(func() bool {
		b.status.Get()
		b.selection.Get()
		return current() == allChanges
	})
	ui.Dynamic(func() {
		if combined.Get() {
			pr.combined(c, narrow())
			return
		}
		b.status.Get()
		b.selection.Get()
		path, compact := current(), narrow()
		patch := b.patch(path)
		ui.Dynamic(func() {
			patch.Get()
			b.inspection.Get()
			pr.renderDiff(c, path, compact)
		})
	})
}
