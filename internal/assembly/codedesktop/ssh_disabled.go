//go:build sailry_no_ssh

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendSSH(modules []desktop.Module) []desktop.Module { return modules }

const demoSSH = false
