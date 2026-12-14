//go:build sailry_no_projects

package codedesktop

import (
	desktop "github.com/sailry/sailry-harness/sdk/desktop"
)

func appendProjects(modules []desktop.Module) []desktop.Module { return modules }
