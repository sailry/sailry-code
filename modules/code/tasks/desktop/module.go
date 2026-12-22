// Package desktop mounts Sailry Code's project-task domain (task cards,
// project charters, engineering feedback sources, task detail/timeline/feedback
// panel tabs, and Bot UI slots) onto Harness modules/bot and modules/projects.
package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/bot"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// PageID is the Bot workspace page onto which Sailry Code mounts its task UI.
const PageID native.Page = bot.PageID

// Board is an opaque shared UI state handle connecting Module and BotOptions
// without touching profile storage on disk.
type Board struct {
	view   *boardView
	router *taskLinkRouter
}

// NewBoard creates a shared RPC-backed Board handle for one Desktop assembly.
func NewBoard() *Board {
	bv := newBoardView()
	router := newTaskLinkRouter(bv)
	bv.router = router
	return &Board{view: bv, router: router}
}

func resolveBoard(board *Board) (*boardView, *taskLinkRouter) {
	if board == nil || board.view == nil {
		b := NewBoard()
		return b.view, b.router
	}
	if board.router == nil {
		board.router = newTaskLinkRouter(board.view)
		board.view.router = board.router
	}
	return board.view, board.router
}

// BotOptions returns the Harness sdk/desktop/bot options that mount Sailry
// Code's project-task slots (sidebar badges, overview meta, linked task chips
// above chat, task inspector sections, Contact Profile task stats,
// starter prompts, and @project mentions) onto Harness's Bot & Group workspace.
func BotOptions(board *Board) []bot.Option {
	bv, _ := resolveBoard(board)
	return []bot.Option{
		bot.WithAssociationNamespace("sailry-code"),
		bot.WithProjectMentions(true),
		bot.WithOverviewMeta(bv.buildOverviewMeta),
		bot.WithSidebarItemDecorator(bv.decorateSidebarItem),
		bot.WithAboveChatSlotOn(bv.aboveChatKey, bv.renderAboveChatChips),
		bot.WithInspectorSections(bv.buildInspectorSections),
		bot.WithInspectorChannels(true),
		bot.WithOpenInspectorOnSelect(true),
		bot.WithProfileStats(bv.buildProfileStats),
		bot.WithPromptStarters(bv.buildPromptStarters),
	}
}

// Module registers Sailry Code's task panel resources (timeline, project
// feedback), link schemes (`sailry-task://`, `sailry-inbox://`,
// `sailry-session://`), and embedded locales on the Desktop assembly.
func Module(board *Board) native.Module {
	bv, router := resolveBoard(board)
	return func(assembly *native.Assembly) {
		router.register(assembly)
		assembly.ProjectWorkflows = append(assembly.ProjectWorkflows, bv.deliveryCheckMenu)
		assembly.WorkspacePages = append(assembly.WorkspacePages, intakePage(bv))
		registerTaskPanelResources(assembly, bv, router)
		assembly.RegisterMarkdownBlock("sailry-task-ask", func(c *ui.Context, node protocol.NodeID, code string) bool {
			return renderTaskAskBlock(c, bv, router, node, code)
		})
		assembly.RegisterMarkdownBlock("report", func(c *ui.Context, node protocol.NodeID, code string) bool {
			return renderLeadReportBlock(c, code, router.markdownProps(c, node))
		})
		assembly.Locales = append(assembly.Locales, Locales)
	}
}
