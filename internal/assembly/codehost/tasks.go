//go:build !(sailry_no_tasks || sailry_no_bot || sailry_no_projects)

package codehost

import (
	tasks "github.com/sailry/sailry-code/modules/code/tasks/node"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	node "github.com/sailry/sailry-harness/sdk/native/node/api"
)

func appendBotAndTasks(modules []node.Module) []node.Module {
	return append(modules, tasks.Module(), bot.Module(tasks.BotOptions()...))
}
