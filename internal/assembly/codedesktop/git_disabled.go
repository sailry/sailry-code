//go:build sailry_no_git

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendGit(modules []desktop.Module) []desktop.Module { return modules }
