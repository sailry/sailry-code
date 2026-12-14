//go:build !(sailry_no_worktrees || sailry_no_git)

package codehost

import (
	feature "github.com/sailry/sailry-code/modules/code/worktrees/node"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendWorktrees(modules []node.Module) []node.Module { return append(modules, feature.Module()) }
