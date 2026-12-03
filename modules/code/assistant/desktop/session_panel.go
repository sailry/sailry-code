package desktop

import (
	"cmp"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const sessionPanelKind = "assistant-session"

// openSessionPanel shows a task's execution session as a tab of the right
// panel, beside the chat it was opened from: the owner reads, answers and
// approves there without leaving the chat. Its subagents open as their own
// panel tabs. Without a panel the session opens as a page.
func (p *workbench) openSessionPanel(c *ui.Context, node protocol.NodeID, session protocol.SessionID) {
	if session == (protocol.SessionID{}) {
		return
	}
	if node == (protocol.NodeID{}) {
		node = p.services.Node
	}
	title, name := "", ""
	var project protocol.ProjectID
	var worktree protocol.WorktreeID
	for _, item := range p.items {
		if item.Assignment == session && cmp.Or(item.ExecutionNode, item.Node) == node {
			title, name = item.Title, item.ExecutionName
			project, worktree = item.Project, item.Worktree
			break
		}
	}
	if !p.canViewProcess(c, node, name) {
		return
	}
	if p.services.SessionExists != nil {
		if exists, known := p.services.SessionExists(node, session); known && !exists {
			if p.services.OpenDraftAt != nil {
				p.services.OpenDraftAt(node, project, worktree)
			} else if p.services.OpenSession != nil {
				p.services.OpenSession(node, protocol.SessionID{})
			}
			return
		}
	}
	visible := p.visible != nil && p.visible()
	if !visible || p.services.OpenPanelTab == nil || p.services.MountConversation == nil {
		if p.services.OpenSession != nil {
			p.services.OpenSession(node, session)
		}
		return
	}
	title = cmp.Or(title, i18n.T(c, "assistant_session_tab"))
	openFull := i18n.T(c, "assistant_session_open_page")
	tabKey := "session/" + node.String() + "/" + session.String()
	ok := p.services.OpenPanelTab(view.PanelTabSpec{
		Kind: sessionPanelKind, Key: tabKey,
		Title: title, Icon: viewProcessIcon,
		Render: func(c *ui.Context) { p.renderSessionPanel(c, node, session, openFull) },
		OnClose: func() {
			if p.openSessionTabs != nil {
				delete(p.openSessionTabs, tabKey)
			}
		},
	})
	if ok {
		if p.openSessionTabs == nil {
			p.openSessionTabs = make(map[string]bool)
		}
		p.openSessionTabs[tabKey] = true
	}
}

func (p *workbench) closeSessionTabs() {
	tabs := p.openSessionTabs
	p.openSessionTabs = nil
	for key := range tabs {
		if p.services.ClosePanelTab != nil {
			p.services.ClosePanelTab(sessionPanelKind, key)
		}
	}
}

func (p *workbench) renderSessionPanel(c *ui.Context, node protocol.NodeID, session protocol.SessionID, openFull string) {
	pal := theme.Of(c)
	body := ui.Column(c.Key("session-panel-" + session.String())).Fill().MinWidth(0).MinHeight(0)
	body.Children(func() {
		live := ui.Column(c.Key("live")).Fill().MinWidth(0).MinHeight(0)
		mounted := ui.Local(live, "assistant-session-panel", func() view.Conversation {
			return p.services.MountConversation(view.ConversationSpec{
				Node:    node,
				Session: session,
				CanSend: func() bool { return p.data.connected },
			})
		})
		if mounted.Close != nil {
			live.OnUnmount(mounted.Close)
		}
		live.Children(func() {
			current := session
			if mounted.SelectedSession != nil {
				current = mounted.SelectedSession()
			}
			if current != (protocol.SessionID{}) && p.services.OpenSession != nil {
				ui.Row(c.Key("bar")).FillWidth().Shrink(0).Padding(6, 8, 0, 8).AlignItems(ui.Center).Children(func() {
					ui.Box(c.Key("gap")).Grow(1)
					kit.IconButton(c.Key("open-page"), icons.Maximize, openFull, 28, false).
						TextColor(pal.HeadingInk()).OnClick(func() { p.services.OpenSession(node, current) })
				})
			}
			if mounted.Render == nil {
				activityNotice(c, nil, i18n.T(c, "assistant_unavailable"))
				return
			}
			mounted.Render(c)
		})
	})
}
