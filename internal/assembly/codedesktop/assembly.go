// Package codedesktop selects the native pages shipped with Sailry Code.
package codedesktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/product"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	files "github.com/sailry/sailry-code/modules/code/files/desktop"
	git "github.com/sailry/sailry-code/modules/code/git/desktop"
	ssh "github.com/sailry/sailry-code/modules/code/ssh/desktop"
	tasksdesktop "github.com/sailry/sailry-code/modules/code/tasks/desktop"
	terminal "github.com/sailry/sailry-code/modules/code/terminal/desktop"
	welcome "github.com/sailry/sailry-code/modules/code/welcome/desktop"
	worktrees "github.com/sailry/sailry-code/modules/code/worktrees/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/projects"
)

func Assembly() desktop.Assembly {
	return ForProfile("")
}

// ForProfile assembles the native pages for a desktop profile. Task data flows
// exclusively through the Node's native tasks module RPC boundary.
func ForProfile(_ string) desktop.Assembly {
	product.RegisterPortraits()
	board := tasksdesktop.NewBoard()
	modules := []desktop.Module{
		projects.Register, welcome.Register,
		tasksdesktop.Module(board),
		databases.Register, ssh.Register, files.Register,
		git.Register, worktrees.Register, terminal.Register,
	}
	all := make([]desktop.Module, 0, len(modules)+len(harness.Modules())+2)
	all = append(all, modules...)
	all = append(all, harness.Modules()...)
	botOpts := append(tasksdesktop.BotOptions(board), bot.WithSidebarEmbed(5))
	all = append(all, bot.Register(botOpts...), desktop.DefaultPage(native.ConversationPage))
	return desktop.Assemble(all...)
}

// ComposerPlaceholder provides Sailry Code's default composer placeholder for
// main conversations, localized by the active UI locale.
func ComposerPlaceholder(c *ui.Context) string {
	return i18n.T(c, "tasks_composer_placeholder")
}
