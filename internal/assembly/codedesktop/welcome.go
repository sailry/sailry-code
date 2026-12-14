//go:build !sailry_no_welcome

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/welcome/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendWelcome(modules []desktop.Module) []desktop.Module {
	return append(modules, feature.Register)
}
