//go:build !(sailry_no_tasks || sailry_no_bot || sailry_no_projects)

package codedesktop

import (
	"github.com/egoist/mygo/ui"
	tasks "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
)

const LongTasks = true

// Share the board with Bot while keeping its original registration order.
func appendTasks(modules []desktop.Module) ([]desktop.Module, desktop.Module) {
	board := tasks.NewBoard()
	opts := append(tasks.BotOptions(board), bot.WithSidebarEmbed(5))
	return append(modules, tasks.Module(board)), bot.Register(opts...)
}

func ComposerPlaceholder(c *ui.Context) string {
	return i18n.T(c, "tasks_composer_placeholder")
}
