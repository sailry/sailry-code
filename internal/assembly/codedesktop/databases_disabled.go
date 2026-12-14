//go:build sailry_no_databases

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendDatabases(modules []desktop.Module) []desktop.Module { return modules }

const demoDatabase = false
