//go:build sailry_no_bot

package codehost

import (
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendBotAndTasks(modules []node.Module) []node.Module { return modules }
