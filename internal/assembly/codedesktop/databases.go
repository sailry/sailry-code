//go:build !sailry_no_databases

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/databases/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendDatabases(modules []desktop.Module) []desktop.Module {
	return append(modules, feature.Register)
}

const demoDatabase = true
