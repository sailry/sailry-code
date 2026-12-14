//go:build !sailry_no_bot && (sailry_no_tasks || sailry_no_projects)

package codedesktop

import (
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
)

func appendTasks(modules []desktop.Module) ([]desktop.Module, desktop.Module) {
	return modules, bot.Register(bot.WithSidebarEmbed(5))
}
