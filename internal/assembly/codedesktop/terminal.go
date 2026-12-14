//go:build !sailry_no_terminal

package codedesktop

import (
	terminal "github.com/sailry/sailry-code/modules/code/terminal/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop"
)

func appendTerminal(modules []desktop.Module) []desktop.Module {
	return append(modules, terminal.Register)
}
