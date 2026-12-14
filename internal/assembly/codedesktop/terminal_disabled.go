//go:build sailry_no_terminal

package codedesktop

import (
	"github.com/sailry/sailry-harness/sdk/desktop"
)

func appendTerminal(modules []desktop.Module) []desktop.Module {
	return modules
}
