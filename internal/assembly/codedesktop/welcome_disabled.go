//go:build sailry_no_welcome

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendWelcome(modules []desktop.Module) []desktop.Module { return modules }
