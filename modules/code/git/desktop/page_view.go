package desktop

import (
	"slices"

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
	type target struct {
		path, scope string
		narrow      bool
	}
	selected := ui.NewMemo(func() target {
		b.status.Get()
		b.selection.Get()
		path := current()
		if path == allChanges {
			return target{path: path, narrow: narrow()}
		}
		return target{path: path, scope: pr.Git.Scope(), narrow: narrow()}
	})
	ui.Dynamic(func() {
		file := selected.Get()
		if file.path == allChanges {
			pr.combined(c, file.narrow)
			return
		}
		patch := b.patch(file.path)
		// A worktree inspection must still fetch the file. Only replace the
		// editor once the resulting visible patch or its actions change.
		body := ui.NewSignalFunc(diffBody{}, sameDiffBody)
		ui.WatchFunc(func() struct{} {
			b.status.Get()
			b.selection.Get()
			b.inspection.Get()
			return patch.Get()
		}, func(_, _ struct{}) {
			body.Set(pr.readDiffBody(file.path, file.scope))
		}, nil)
		ui.Dynamic(func() {
			body.Get()
			pr.renderDiff(c, file.path, file.narrow)
		})
	})
}

type diffBody struct {
	file             native.WorkspaceChange
	review, writable bool
}

func (pr *repository) changedFile(path string) *native.WorkspaceChange {
	if i, ok := pr.changeIndex[path]; ok && i < len(pr.Data.Changes) && pr.Data.Changes[i].Path == path {
		return &pr.Data.Changes[i]
	}
	for i := range pr.Data.Changes {
		if pr.Data.Changes[i].Path == path {
			return &pr.Data.Changes[i]
		}
	}
	return nil
}

func (pr *repository) readDiffBody(path, scope string) diffBody {
	if path == "" || pr.HasCapturedDiff(path) {
		return diffBody{}
	}
	pr.readVisibleDiff(path, scope)
	review := pr.host.TurnReview != nil && pr.host.TurnReview()
	if !review && (pr.gitVacant() || pr.live() && pr.liveState().Kind == "unborn") {
		return diffBody{}
	}
	if row := pr.changedFile(path); row != nil {
		return diffBody{*row, review, pr.gitWritable()}
	}
	return diffBody{}
}

func sameDiffBody(a, b diffBody) bool {
	// Empty, failed and captured views still follow their own notifications.
	x, y := a.file, b.file
	if x.Path == "" || x.Path != y.Path || a.review != b.review || a.writable != b.writable ||
		x.Diff != y.Diff || x.Added != y.Added || x.Removed != y.Removed {
		return false
	}
	if len(x.Hunks) == len(y.Hunks) && (len(x.Hunks) == 0 || &x.Hunks[0] == &y.Hunks[0]) {
		return true
	}
	return slices.EqualFunc(x.Hunks, y.Hunks, func(x, y native.WorkspaceHunk) bool {
		return x.Header == y.Header && slices.Equal(x.Lines, y.Lines)
	})
}
