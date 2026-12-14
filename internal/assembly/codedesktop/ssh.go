//go:build !sailry_no_ssh

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/ssh/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendSSH(modules []desktop.Module) []desktop.Module { return append(modules, feature.Register) }

const demoSSH = true
