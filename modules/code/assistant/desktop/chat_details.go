package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderChat is the selected recipient's native conversation in the main area,
// with the work items linked to its session shown as chips above it.
func (p *workbench) renderChat(c *ui.Context, a screenActions) {
	s := p.projection
	if s.Conversation.Render == nil {
		if s.Selected == "" && len(s.Contacts) == 0 {
			pal := theme.Of(c)
			open := func(kind string) {
				if p.services.OpenRosterEditor != nil {
					p.services.OpenRosterEditor(p.desktopNode(), kind, "")
				}
			}
			ui.Column(c.Key("chat-empty")).Fill().Center().Gap(12).Padding(32).Children(func() {
				kit.BotAvatarCustom(c, kit.BotAvatarOptions{Shape: "clover", Size: 56, Interactive: true})
				ui.Text(c, i18n.T(c, "assistant_sidebar_empty")).FontSize(16).FontWeight(600).TextColor(pal.Foreground)
				ui.Text(c, i18n.T(c, "assistant_sidebar_empty_hint")).FontSize(14).TextColor(pal.MutedForeground)
				ui.Row(c.Key("actions")).Gap(8).Padding(4, 0, 0, 0).Children(func() {
					kit.Primary(c.Key("new-bot"), i18n.T(c, "assistant_contact_new_bot"), false).OnClick(func() { open("bot") })
					kit.Secondary(c.Key("new-group"), i18n.T(c, "assistant_contact_new_squad")).OnClick(func() { open("group") })
					kit.Secondary(c.Key("templates"), i18n.T(c, "assistant_contact_template")).OnClick(func() { open("market-bots") })
				})
			})
			return
		}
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

// The continuous chat shares its header with activity, history and the contact's settings.
func (p *workbench) renderChatHeaderActions(c *ui.Context, scope service.Scope, a screenActions) {
	s, m := p.projection, metricsOf(c)
	hasOverview := false
	if rec, ok := p.data.recipient(scope.Target); ok {
		hasOverview = p.contactCardOverview(c, scope, rec, a) != nil
	}
	ui.Row(c.Key("chat-actions")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
		if !hasOverview && scope.Target == sailry {
			renderActivityMenu(c, s, a)
		}
		if header := s.Conversation.Header; header != nil && p.active && p.visible() && p.view == viewRecipient && p.scope() == scope {
			header(c.Key(scope), "")
		}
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
	const activityMenuID = "assistant-chat-activity"
	trigger := kit.MenuButton(c.Key("activity-menu"), activityMenuID, func(b ui.Element) {
		open := kit.MenuOpen(c, activityMenuID)
		kit.GhostLook(c, b.Label(label), open).Description(fmt.Sprint(total)).MinHeight(m.control).
			PaddingX(m.tight).Gap(m.tight).FocusRingColor(p.Ring)
		ink := p.MutedForeground
		if open || b.Pressed() || b.Hovered() || b.FocusVisible() {
			ink = p.Foreground
		}
		b.Children(func() {
			ui.Icon(c, icons.Inbox).FontSize(m.mark).TextColor(ink).Shrink(0)
			tone := kit.Neutral
			if waiting != 0 {
				tone = kit.Caution
			}
			kit.Badge(c.Key("count"), fmt.Sprint(total), tone).Shrink(0)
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
					project += ", " + act.Person.displayName(c)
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
