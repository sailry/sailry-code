//go:build sailry_no_bot

package codedesktop

import (
	"github.com/sailry/sailry-harness/sdk/desktop"
)

func appendTasks(modules []desktop.Module) ([]desktop.Module, desktop.Module) { return modules, nil }
