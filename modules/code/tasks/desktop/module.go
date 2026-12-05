// Package desktop mounts Sailry Code's project-task domain (task cards,
// project charters, engineering feedback sources, task detail/timeline/feedback
// panel tabs, and Bot UI slots) onto Harness modules/bot and modules/projects.
package desktop

import (
	"sync"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// PageID is the Bot workspace page onto which Sailry Code mounts its task UI.
const PageID native.Page = bot.PageID

var (
	sharedViewsMu sync.Mutex
	sharedViews   = map[*service.Store]*boardView{}
)

// boardViewFor returns the shared boardView + router for store so BotOptions
// and Module share live view.Services, panel launchers, and dialog state.
func boardViewFor(store *service.Store) (*boardView, *taskLinkRouter) {
	if store == nil {
		bv := newBoardView(nil)
		return bv, newTaskLinkRouter(bv)
	}
	sharedViewsMu.Lock()
	defer sharedViewsMu.Unlock()
	if bv, ok := sharedViews[store]; ok && bv != nil {
		if bv.router == nil {
			bv.router = newTaskLinkRouter(bv)
		}
		return bv, bv.router
	}
	bv := newBoardView(store)
	router := newTaskLinkRouter(bv)
	sharedViews[store] = bv
	return bv, router
}

// BotOptions returns the Harness sdk/desktop/bot options that mount Sailry
// Code's project-task slots (sidebar badges, overview meta, linked task chips
// above chat, Tasks & Projects inspector tabs, Contact Profile task stats,
// starter prompts, and @project mentions) onto Harness's Bot & Group workspace.
func BotOptions(store *service.Store) []bot.Option {
	bv, _ := boardViewFor(store)
	return []bot.Option{
		bot.WithAssociationNamespace("sailry-code"),
		bot.WithProjectMentions(true),
		bot.WithOverviewMeta(bv.buildOverviewMeta),
		bot.WithSidebarItemDecorator(bv.decorateSidebarItem),
		bot.WithAboveChatSlot(bv.renderAboveChatChips),
		bot.WithInspectorSections(bv.buildInspectorSections),
		bot.WithProfileStats(bv.buildProfileStats),
		bot.WithPromptStarters(bv.buildPromptStarters),
	}
}

// Module registers Sailry Code's task panel resources (timeline, project
// feedback), link schemes (`sailry-task://`, `sailry-inbox://`,
// `sailry-session://`), and embedded locales on the Desktop assembly.
func Module(store *service.Store) native.Module {
	bv, router := boardViewFor(store)
	return func(assembly *native.Assembly) {
		router.register(assembly)
		registerTaskPanelResources(assembly, bv, router)
		assembly.RegisterMarkdownBlock("sailry-task-ask", func(c *ui.Context, node protocol.NodeID, code string) bool {
			return renderTaskAskBlock(c, bv, router, node, code)
		})
		assembly.Locales = append(assembly.Locales, Locales)
	}
}
