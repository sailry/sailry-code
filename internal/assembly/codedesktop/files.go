//go:build !sailry_no_files

package codedesktop

import (
	feature "github.com/sailry/sailry-code/modules/code/files/desktop"
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendFiles(modules []desktop.Module) []desktop.Module { return append(modules, feature.Register) }
