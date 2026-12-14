package codehost

import (
	_ "embed"

	"github.com/sailry/sailry-code/internal/product"

	node "github.com/sailry/sailry-harness/sdk/native/node/api"
	"github.com/sailry/sailry-harness/sdk/native/node/harness"
)

//go:embed system-prompt.txt
var systemPrompt string

func Assembly() node.Assembly {
	product.RegisterPortraits()
	assembly := node.Assembly{
		SystemPrompt:    systemPrompt,
		BundledDefaults: defaultPlugins(),
		Modules:         harness.SupplementalModules(),
	}
	modules := appendBotAndTasks(assembly.Modules)
	modules = appendProjects(modules)
	modules = appendGit(modules)
	modules = appendWorktrees(modules)
	modules = appendDatabases(modules)
	modules = appendSSH(modules)
	assembly.Modules = appendTerminal(modules)
	return assembly
}
