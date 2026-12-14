//go:build sailry_no_databases

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendDatabases(modules []node.Module) []node.Module { return modules }
