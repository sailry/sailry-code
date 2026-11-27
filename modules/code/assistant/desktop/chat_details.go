package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// revealChat unfolds the details column once per opened chat, whichever path
// opened it: a recipient row, an activity, another page's session link or a
// new group chat.
func (p *workbench) revealChat() {
	if p.board || p.revealed || p.projection.Identity.Key == "" {
		return
	}
	p.revealed = true
	if p.services.RevealDetails != nil {
		p.services.RevealDetails()
	}
}

// closeChat leaves the board alone in the workspace. The recipient stays the
// choice for the next open; the next projection releases the idle mount
// (drafts and unresolved admissions stay with the window) and the pinned
// activity.
func (p *workbench) closeChat() {
	if p.closed || p.board {
		return
	}
	p.board, p.revealed, p.opened = true, false, nil
	p.chatLifetime++
	p.openedActivity = activityTarget{}
	p.checkedLegacy = protocol.RequestID{}
	p.invalidate()
}

// renderDetailsFrame wraps whatever the details column shows for the chat.
// The shell gives no fold notification, so the frame's unmount while the page
// stays active and visible is the signal: folding the column, or a window too
// narrow for it, closes the chat. Leaving the page unmounts it too; that keeps
// the chat as the intent to restore (hide), and a frame from an earlier
// lifetime never closes the chat opened after it. Switching recipients or
// opening an activity keeps the same frame.
func (p *workbench) renderDetailsFrame(c *ui.Context, draw func(*ui.Context)) {
	frame := ui.Column(c.Key("assistant-chat")).Fill().MinWidth(0).MinHeight(0)
	lifetime := ui.Local(frame, "chat-lifetime", func() uint64 { return p.chatLifetime })
	frame.OnUnmount(func() {
		if *lifetime == p.chatLifetime && p.active && !p.closed && p.visible() {
			p.closeChat()
		}
	}).Children(func() { draw(c) })
}

// renderChat is the selected recipient's native conversation with the work
// items linked to its session above it.
func (p *workbench) renderChat(c *ui.Context, a screenActions) {
	s := p.projection
	if s.Conversation.Render == nil {
		if !p.loaded && s.Error == "" {
			ui.Column(c.Key("chat-loading")).Fill().Center().Children(func() { kit.Loader(c, metricsOf(c).mark) })
			return
		}
		activityNotice(c.Key("chat-unavailable"), nil, i18n.T(c, "assistant_unavailable"))
		return
	}
	renderReferences(c, s.Linked, a.Locate)
	ui.Column(c.Key("conv")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() { s.Conversation.Render(c) })
}

// renderChatHeader names the chat's recipient, then its activity menu and the
// native conversation's own controls (new session, history).
func (p *workbench) renderChatHeader(c *ui.Context, scope service.Scope, a screenActions) {
	s, m := p.projection, metricsOf(c)
	ui.Row(c.Key("chat-head")).Grow(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("who")).Grow(1).Shrink(1).MinWidth(0).Children(func() { renderTitle(c, s, a) })
		ui.Row(c.Key("chat-actions")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
			renderActivityMenu(c, s, a)
			if header := s.Conversation.Header; header != nil && p.active && p.visible() && !p.board && p.scope() == scope {
				header(c.Key(scope), "")
			}
		})
	})
}

// chatActivityGroups are the groups the header's menu offers; follow-ups and
// other history stay on the board.
var chatActivityGroups = [...]activityGroup{activityWaiting, activityRunning, activityResults}

// renderActivityMenu lists the chat's waiting, running and finished work,
// grouped and separated in that order. Without any there is no entry point.
func renderActivityMenu(c *ui.Context, s screen, a screenActions) {
	total := 0
	for _, group := range chatActivityGroups {
		total += s.ActivityCounts[group]
	}
	if total == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	waiting := s.ActivityCounts[activityWaiting]
	label := i18n.T(c, "assistant_activity_menu")
	trigger := kit.MenuButton(c.Key("activity-menu"), "assistant-chat-activity", func(b ui.Element) {
		b.Label(label).Description(fmt.Sprint(total)).MinHeight(m.control).PaddingX(m.tight).Gap(m.tight).
			Radius(p.Radius).AlignItems(ui.Center).FocusRingColor(p.Ring).Cursor(ui.CursorPointer)
		ink := p.MutedForeground
		switch {
		case b.Pressed():
			b.Background(p.Active)
			ink = p.Foreground
		case b.Hovered() || b.FocusVisible():
			b.Background(p.Hover)
			ink = p.Foreground
		}
		b.Children(func() {
			ui.Icon(c, icons.Inbox).FontSize(m.mark).TextColor(ink).Shrink(0)
			pill := ui.Text(c.Key("count"), fmt.Sprint(total)).FontSize(m.caption).FontWeight(500).SingleLine().Shrink(0).
				Padding(0, m.tight*1.5).Radius(m.control).Background(p.Muted).TextColor(p.MutedForeground)
			if waiting != 0 {
				pill.Background(p.Warning.Alpha(0.18)).TextColor(p.Foreground)
			}
		})
	}, func(menu *kit.Menu) {
		first := true
		for _, group := range chatActivityGroups {
			if s.ActivityCounts[group] == 0 {
				continue
			}
			if !first {
				menu.Separator()
			}
			first = false
			for _, act := range s.Activities {
				if act.group() != group {
					continue
				}
				project := act.Project
				if project == "" {
					project = i18n.T(c, "assistant_no_project")
				}
				if act.Person.Key != "" {
					project += " · " + act.Person.displayName(c)
				}
				disabled := !act.CanOpen || a.OpenActivity == nil
				item := menu.Item(activityTitle(c, act.Title)).Trailing(activityStatus(c, act)).Description(project).Disabled(disabled)
				if group == activityWaiting {
					item.Warning()
				}
				if item.Chosen() && !disabled {
					a.OpenActivity(act.Key)
				}
			}
		}
	}, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd, MaxHeight: 360})
	kit.Tooltip(c, trigger, i18n.T(c, "assistant_activity_menu_hint"))
}
