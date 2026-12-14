//go:build sailry_no_ssh

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendSSH(modules []node.Module) []node.Module { return modules }
