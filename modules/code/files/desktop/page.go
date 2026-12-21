package desktop

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func Page() native.NativePage {
	return native.NativePage{
		Page: native.FilesPage,
		Feature: native.Feature{
			ID: string(native.FilesPage), Icon: native.FilesIcon, Label: "files_page", DefaultPinned: true, LegacyPackage: "files",
		},
		Usage:               native.UsagePageFiles,
		Resource:            native.Files,
		ReplacesLegacyViews: true,
		LegacyWorkspace:     "files-workspace",
		Render: func(c *ui.Context, app *native.App) {
			app.RenderResource(c, func(project *native.Project) {
				ui.Column().Key(native.Files).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
					project.ActionDialog(c)
					tree := treeFor(project)
					active := ui.NewSignal("").OwnedWrite()
					tree.listen(func() { active.Set(project.Files.File()) })
					ui.WatchFunc(func() string {
						app.Observe()
						return project.Files.File()
					}, func(path, _ string) { active.Set(path) }, nil)
					ui.DynamicOn(active.Get, func(path string) { project.FileEditor(c, path, true) })
				})
			})
		},
		RenderDetails: func(c *ui.Context, app *native.App, project *native.Project) {
			ui.Column().Key(native.Files).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				// Standalone previews have neither drafts nor a directory revision.
				if project.Actions != nil || project.FileDirectory.Revision != nil {
					tree := treeFor(project)
					// A shell notification need not mean the listing changed.
					type directoryState struct {
						revision uint64
						drafts   []string
					}
					ui.WatchFunc(func() directoryState {
						app.Observe()
						state := directoryState{drafts: project.Unsaved()}
						if revision := project.FileDirectory.Revision; revision != nil {
							state.revision = revision()
						}
						return state
					}, func(_, _ directoryState) { tree.RefreshFiles() }, func(a, b directoryState) bool {
						return a.revision == b.revision && slices.Equal(a.drafts, b.drafts)
					})
				}
				renderTree(project, c, true, project.Files.Show)
			})
		},
	}
}
