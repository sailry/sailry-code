//go:build !sailry_no_databases

package codehost

import (
	feature "github.com/sailry/sailry-code/modules/code/databases/node"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendDatabases(modules []node.Module) []node.Module { return append(modules, feature.Module()) }
