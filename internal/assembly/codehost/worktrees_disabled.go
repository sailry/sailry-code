//go:build sailry_no_worktrees || sailry_no_git

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendWorktrees(modules []node.Module) []node.Module { return modules }
