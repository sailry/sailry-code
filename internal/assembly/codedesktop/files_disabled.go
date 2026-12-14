//go:build sailry_no_files

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendFiles(modules []desktop.Module) []desktop.Module { return modules }
