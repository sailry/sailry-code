//go:build !sailry_no_projects

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
	feature "github.com/sailry/sailry-harness/sdk/native/projects"
)

func appendProjects(modules []node.Module) []node.Module {
	return append(modules, feature.Module())
}
