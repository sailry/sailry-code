package codehost

import (
	_ "embed"
	"slices"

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
		// Keep the same capability catalog even in an untagged developer build.
		Modules: slices.DeleteFunc(harness.SupplementalModules(), func(m node.Module) bool {
			return m.ID() == "ai-decision" || m.ID() == "ai-knowledge"
		}),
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
