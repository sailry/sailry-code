//go:build !sailry_no_git

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/git/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendGit(modules []desktop.Module) []desktop.Module { return append(modules, feature.Register) }
