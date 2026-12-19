package desktop

import (
	"github.com/egoist/mygo/ui"

	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
)

func Page() native.NativePage {
	return native.NativePage{
		Page:                native.GitPage,
		Feature:             native.Feature{ID: "page:git", Icon: icons.Network, Label: "git", DefaultPinned: true, LegacyPackage: "git"},
		Usage:               native.UsagePageGit,
		Resource:            native.Changes,
		CheckpointHistory:   true,
		ReplacesLegacyViews: true,
		BindWorkspace:       mount,
		Render: func(c *ui.Context, app *native.App) {
			app.RenderResource(c, func(project *native.Project) { render(c, app, project) })
		},
		RenderDetails: details,
		BindKeys:      func(c *ui.Context, project *native.Project, scope ui.Element) { viewOf(project).GitKeys(c, scope) },
	}
}
