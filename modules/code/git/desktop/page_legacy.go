//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func render(c *ui.Context, _ *native.App, project *native.Project) {
	column := ui.Column(c.Key(native.Changes)).Grow(1).MinWidth(0).MinHeight(0)
	width := column.LayoutBounds().W
	column.Children(func() {
		workbench := viewOf(project)
		project.ActionDialog(c)
		workbench.renderDiff(c, project.Git.Change(), native.NarrowDiff(width))
		workbench.GitDialogs(c)
	})
}

func details(c *ui.Context, app *native.App, project *native.Project) {
	reveal := app.RevealResourceFile()
	ui.Column(c.Key(native.Changes)).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		viewOf(project).GitRepository(c, true, false, project.Git.Show, reveal)
	})
}
