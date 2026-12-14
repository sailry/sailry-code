//go:build !sailry_no_ssh

package codehost

import (
	feature "github.com/sailry/sailry-code/modules/code/ssh/node"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendSSH(modules []node.Module) []node.Module { return append(modules, feature.Module()) }
