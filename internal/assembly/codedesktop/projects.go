//go:build !sailry_no_projects

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
	feature "github.com/sailry/sailry-harness/sdk/desktop/projects"
)

func appendProjects(modules []desktop.Module) []desktop.Module {
	return append(modules, feature.Register)
}
