// Package codedesktop selects the native pages shipped with Sailry Code.
package codedesktop

import (
	"github.com/sailry/sailry-code/internal/product"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	files "github.com/sailry/sailry-code/modules/code/files/desktop"
	git "github.com/sailry/sailry-code/modules/code/git/desktop"
	ssh "github.com/sailry/sailry-code/modules/code/ssh/desktop"
	terminal "github.com/sailry/sailry-code/modules/code/terminal/desktop"
	worktrees "github.com/sailry/sailry-code/modules/code/worktrees/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/harness"
)

func Assembly() desktop.Assembly {
	return ForProfile("")
}

// ForProfile assembles the same pages with the live desktop's local work-item store.
func ForProfile(profile string) desktop.Assembly {
	product.RegisterPortraits()
	var items *workitems.Store
	if profile != "" {
		items = workitems.NewStore(profile)
	}
	modules := []desktop.Module{
		assistant.Module(items), databases.Register, ssh.Register, files.Register,
		git.Register, worktrees.Register, terminal.Register,
	}
	return desktop.Assemble(append(modules, harness.Modules()...)...)
}
