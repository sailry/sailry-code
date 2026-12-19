//go:build mygo1

package desktop

import (
	s "github.com/egoist/mygo/style"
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
			kit.Result(c, kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, label)}).Style(s.Grow(1), s.Justify(s.Center))
			return true
		}
		ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() { kit.Loader(c, 20) })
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
			kit.Primary(c, label, false).Key("initialize").Children(func() { ui.Text(label).Style(s.FontSize(kit.RowFont)) }).OnClick(func() { pr.dispatch(c, native.GitAction{Kind: "git_initialize"}) })
		}
	}
	ui.Column().Key("git-empty").Style(s.Grow(1), s.Justify(s.Center), s.Align(s.Center), s.Padding(16), s.Gap(12)).Children(func() {
		result := kit.ResultProps{Icon: icons.GitBranch, Title: i18n.T(c, key, "count", len(state.Repositories))}
		if len(state.Repositories) == 0 {
			result.Extra = initialize
		}
		kit.Result(c, result)
		if len(state.Repositories) > 0 {
			ui.Column().Key("repositories").Style(s.Width(s.Fill), s.MaxWidth(384), s.BorderWidth(1), s.BorderColor(func() s.Color { return theme.Of(c).Border }), s.Radius(func() float32 { return theme.Of(c).Radius })).Children(func() {
				for index, name := range state.Repositories {
					ui.Row().Key(index).Style(s.Padding(8, 12), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Icon(icons.Folder).Style(s.FontSize(kit.RowFont), s.Shrink(0))
						ui.Text(name).Style(s.FontSize(kit.RowFont), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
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
