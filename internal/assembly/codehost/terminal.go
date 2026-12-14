//go:build !sailry_no_terminal

package codehost

import (
	terminal "github.com/sailry/sailry-code/modules/code/terminal/node"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendTerminal(modules []node.Module) []node.Module {
	return append(modules, terminal.Module())
}
