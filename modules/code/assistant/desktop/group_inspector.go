package desktop

import (
	"cmp"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func sourceMoreMenu(c *ui.Context, id string, disabled bool, items func(*kit.Menu)) {
	kit.MenuButton(c.Key("more"), "assistant-more-"+id, func(b ui.Element) {
		kit.IconLook(c, b.Disabled(disabled), icons.EllipsisVertical, i18n.T(c, "assistant_task_more"), "", 28, false)
		b.TextColor(theme.Of(c).HeadingInk())
	}, items, kit.MenuOptions{At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}

func channelLabel(c *ui.Context, s screen, src service.ProjectSource) string {
	if src.Kind == service.SourceKindChannel {
		return i18n.T(c, "assistant_channel_driver_"+src.Driver)
	}
	return pluginLabel(c, s, src.PackageID)
}

// channelIcon is a channel's platform mark: its brand's, or a generic one
// for a platform without a mark and for plugin channels.
func channelIcon(src service.ProjectSource) *ui.SVG {
	if src.Kind == service.SourceKindChannel {
		brand := map[string]string{"weixin": "wechat"}[src.Driver]
		if mark := icons.Brand(cmp.Or(brand, src.Driver)); mark != nil {
			return mark
		}
	}
	return icons.Network
}

func channelBotName(s screen, src service.ProjectSource) string {
	if name := strings.TrimSpace(src.Name); name != "" {
		return name
	}
	connection := src.ID
	if src.Kind == service.SourceKindPlugin {
		connection = src.WebSocketConnectionKey()
	}
	for _, status := range s.SourceWSStatuses {
		if status.Package == src.ChannelKey() && status.ConnectionKey == connection {
			if name := strings.TrimSpace(status.BotName); name != "" {
				return name
			}
			break
		}
	}
	return ""
}

// renderGroupMembers is a group's members: its Bots with what they do, then
// its external channels, each marked by its platform and a presence dot.
func renderGroupMembers(c *ui.Context, s screen, row recipientRow, members []contactMember, a screenActions, mention func(recipientRow)) {
	d := channelUIOf(c)
	tasks := taskUIOf(c)
	var bound []service.ProjectSource
	for _, src := range s.Sources {
		if src.Kind.Channel() && src.TargetRecipient == row.Key {
			bound = append(bound, src)
		}
	}
	add := func() {
		kit.IconButton(c.Key("add"), icons.Plus, i18n.T(c, "assistant_channel_add"), 20, false).TextColor(theme.Of(c).HeadingInk()).
			Disabled(!s.CanWrite).OnClick(func() {
			d.edit(s, row.Key, service.ProjectSource{})
			if a.RefreshSourceAccounts != nil {
				a.RefreshSourceAccounts()
			}
		})
	}
	// The tab above already carries the count.
	inspectorSection(c, "members", i18n.T(c, "assistant_contact_members"), add, func() {
		for _, m := range members {
			member := m.Row
			var open func()
			if mention != nil && member.ID != "" {
				// A member's row puts its @mention in the message box.
				open = func() { mention(member) }
			}
			renderInspectorRow(c, member.Key, inspectorRow{
				Leading: func() { renderAvatarAt(c, member, 28) },
				Title:   member.displayName(c), Detail: m.Description, Open: open,
			})
		}
		for _, src := range bound {
			renderChannelMember(c, s, row, src, a)
		}
	})
	if src := d.deleting; src != nil && src.TargetRecipient == row.Key && d.host == s.Host && d.lifetime == s.PageLifetime {
		open := true
		choice := kit.Confirm(c.Key("confirm"), &open, kit.Confirmation{Title: i18n.T(c, "assistant_channel_delete_title"),
			Message: i18n.T(c, "assistant_channel_delete_message", "source", sourceDisplayTarget(*src)),
			Buttons: []string{i18n.T(c, "assistant_group_cancel"), i18n.T(c, "assistant_contact_delete")}, Cancel: 0, Default: 0, Destructive: []int{1}})
		if choice == 1 && s.CanWrite && a.DeleteProjectSource != nil {
			deletedMsg := i18n.T(c, "assistant_source_deleted")
			a.DeleteProjectSource(src.Project, src.ID, src.Revision, func(err error) {
				if err == nil && a.RefreshSourceAccounts != nil {
					a.RefreshSourceAccounts()
				}
				tasks.finish(err, deletedMsg)
			})
		}
		if choice >= 0 || !open {
			d.deleting = nil
		}
	}
}

// renderChannelMember is an external channel among a group's members: its
// platform mark with a presence dot where a member's avatar would be, its
// Bot's name over its platform, and its configure and delete menu.
func renderChannelMember(c *ui.Context, s screen, row recipientRow, src service.ProjectSource, a screenActions) {
	d := channelUIOf(c)
	platform := channelLabel(c, s, src)
	title := cmp.Or(channelBotName(s, src), platform)
	detail := platform + " · " + i18n.T(c, "assistant_channel_external")
	if !src.Enabled {
		detail += " · " + i18n.T(c, "assistant_source_disabled")
	}
	renderInspectorRow(c, src.ID, inspectorRow{
		Leading: func() { renderChannelMark(c, s, src) },
		Title:   title, Detail: detail,
		Trailing: func() {
			sourceMoreMenu(c, src.ID, !s.CanWrite, func(m *kit.Menu) {
				if m.Item(i18n.T(c, "assistant_contact_configure")).Chosen() {
					d.edit(s, row.Key, src)
					if a.RefreshSourceAccounts != nil {
						a.RefreshSourceAccounts()
					}
				}
				m.Separator()
				if m.Item(i18n.T(c, "assistant_contact_delete")).Chosen() {
					target := src
					d.host, d.lifetime = s.Host, s.PageLifetime
					d.deleting = &target
				}
			})
		},
	})
}

// renderChannelMark is a channel's platform glyph in a 28 DIP disc, with its
// connection's dot at the lower right: green when connected.
func renderChannelMark(c *ui.Context, s screen, src service.ProjectSource) {
	p := theme.Of(c)
	ui.Box(c.Key("mark")).Size(28, 28).Radius(14).Background(p.Secondary).Center().Shrink(0).Children(func() {
		ui.Icon(c.Key("glyph"), channelIcon(src)).FontSize(14).TextColor(p.MutedForeground)
		if !src.Enabled {
			return
		}
		connected, hint := channelConnection(c, s, src)
		if !connected && hint == "" {
			return
		}
		tone := p.Description()
		if connected {
			tone = p.Success
		}
		dot := ui.Box(c.Key("status")).Absolute().Right(-1).Bottom(-1).Size(9, 9).Radius(4.5).Background(tone).
			Border(2, p.Background).Role(ui.RoleImage).Label(hint)
		kit.Tooltip(c, dot, hint)
	})
}

// channelConnection is whether a channel's connection is up, with the
// tooltip that says so and its last error. A plugin channel without a
// connection of its own has neither.
func channelConnection(c *ui.Context, s screen, src service.ProjectSource) (bool, string) {
	connection := src.ID
	if src.Kind == service.SourceKindPlugin {
		if !slices.ContainsFunc(s.SourcePlugins, func(p workSourcePluginView) bool { return p.Package == src.PackageID && p.HasWebSocket }) {
			return false, ""
		}
		connection = src.WebSocketConnectionKey()
	}
	key, detail, connected := "assistant_source_ws_disconnected", "", false
	for _, status := range s.SourceWSStatuses {
		if status.Package != src.ChannelKey() || status.ConnectionKey != connection {
			continue
		}
		connected = status.Connected
		if connected {
			key = "assistant_source_ws_connected"
		}
		detail = status.LastError
		break
	}
	hint := i18n.T(c, key)
	if detail != "" {
		hint += "\n" + detail
	}
	return connected, hint
}
