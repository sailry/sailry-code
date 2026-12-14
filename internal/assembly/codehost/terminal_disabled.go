//go:build sailry_no_terminal

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendTerminal(modules []node.Module) []node.Module {
	return modules
}
