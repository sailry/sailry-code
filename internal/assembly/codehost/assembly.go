package codehost

import (
	_ "embed"
	"slices"

	"github.com/sailry/sailry-code/internal/product"

	databasesnode "github.com/sailry/sailry-code/modules/code/databases/node"
	gitnode "github.com/sailry/sailry-code/modules/code/git/node"
	sshnode "github.com/sailry/sailry-code/modules/code/ssh/node"
	tasksnode "github.com/sailry/sailry-code/modules/code/tasks/node"
	terminalnode "github.com/sailry/sailry-code/modules/code/terminal/node"
	worktreesnode "github.com/sailry/sailry-code/modules/code/worktrees/node"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	"github.com/sailry/sailry-harness/sdk/native/node"
	projectsnode "github.com/sailry/sailry-harness/sdk/native/projects"
)

//go:embed system-prompt.txt
var systemPrompt string

func Assembly() node.Assembly {
	product.RegisterPortraits()
	assembly := node.HarnessAssembly()
	assembly.SystemPrompt = systemPrompt
	assembly.BundledDefaults = defaultPlugins()
	// Replace Harness's default Bot module with Sailry Code's task-hooked Bot module.
	assembly.Modules = slices.DeleteFunc(assembly.Modules, func(m node.Module) bool {
		return m != nil && m.ID() == bot.ModuleID
	})
	assembly.Modules = append(assembly.Modules,
		tasksnode.Module(),
		bot.Module(tasksnode.BotOptions()...),
		projectsnode.Module(),
		gitWithLegacyIndexCleanup{gitnode.Module()},
		worktreesnode.Module(),
		databasesnode.Module(),
		sshnode.Module(),
		terminalnode.Module(),
	)
	return assembly
}
