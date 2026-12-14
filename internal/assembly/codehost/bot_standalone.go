//go:build !sailry_no_bot && (sailry_no_tasks || sailry_no_projects)

package codehost

import (
	"github.com/sailry/sailry-harness/sdk/native/bot"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendBotAndTasks(modules []node.Module) []node.Module { return append(modules, bot.Module()) }
