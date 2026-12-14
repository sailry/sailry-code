//go:build !(sailry_no_worktrees || sailry_no_git)

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/worktrees/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendWorktrees(modules []desktop.Module) []desktop.Module {
	return append(modules, feature.Register)
}
