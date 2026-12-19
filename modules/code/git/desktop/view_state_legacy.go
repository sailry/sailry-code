//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func (pr *repository) gitEmpty(c *ui.Context, details bool) bool {
	state := pr.liveState()
	if !pr.live() {
		return false
	}
	if !state.Known {
		if label := pr.readReported["git-status"]; label != "" && pr.failedReads["git-status"] {
			kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, label)}).Grow(1).Justify(ui.Center)
			return true
		}
		ui.Column(c).Grow(1).Center().Children(func() { kit.Loader(c, 20) })
		return true
	}
	if state.Kind != "directory" && (state.Kind != "unborn" || details) {
		return false
	}
	key := "git_unborn_title"
	if state.Kind == "directory" {
		key = "git_directory_title"
	}
	if len(state.Repositories) > 0 {
		key = "git_repositories"
	}
	// The details column has the button; the main area only says so.
	var initialize func()
	if state.Kind == "directory" && details {
		initialize = func() {
			label := i18n.T(c, "git_initialize")
			kit.Primary(c.Key("initialize"), label, false).Children(func() { ui.Text(c, label).FontSize(kit.RowFont) }).OnClick(func() { pr.dispatch(c, native.GitAction{Kind: "git_initialize"}) })
		}
	}
	ui.Column(c.Key("git-empty")).Grow(1).Center().Padding(16).Gap(12).Children(func() {
		result := kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, key, "count", len(state.Repositories))}
		if len(state.Repositories) == 0 {
			result.Extra = initialize
		}
		kit.Result(c, result)
		if len(state.Repositories) > 0 {
			ui.Column(c.Key("repositories")).FillWidth().MaxWidth(384).Border(1, theme.Of(c).Border).Radius(theme.Of(c).Radius).Children(func() {
				for index, name := range state.Repositories {
					ui.Row(c.Key(index)).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.Folder).FontSize(kit.RowFont).Shrink(0)
						ui.Text(c, name).FontSize(kit.RowFont).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
					})
				}
			})
			if initialize != nil {
				initialize()
			}
		}
	})
	return true
}
