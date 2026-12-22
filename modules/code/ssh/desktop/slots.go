package desktop

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *sshPage) slots() native.WorkspaceSlots {
	s := p.bindings()
	shape := s.shape
	slots := native.WorkspaceSlots{
		HeaderKey:          fmt.Sprintf("%p", p),
		PreferenceKey:      preferenceKey,
		MinNavigationWidth: 220,
		MinDetailsWidth:    320,
		DetailsLabel:       "ssh_assistant",
		Navigation: func(c *ui.Context) {
			ui.Dynamic(func() {
				p.sidebar.render(c, s.profiles.Get(), s.connected.Get(), s.profile.Get(), s.locked.Get(), s.hintDismissed.Get(), p.sidebarCallbacks())
			})
		},
		Title: func(c *ui.Context) {
			ui.Text(i18n.T(c, "ssh")).Key("title").Style(style.FontSize(kit.RowFont), style.SingleLine(true), style.Shrink(1), style.TextColor(theme.Of(c).Foreground))
		},
		Header: func(c *ui.Context) { ui.Dynamic(func() { s.locked.Get(); s.content.Get(); p.renderHeader(c) }) },
		Close: func(c *ui.Context) {
			if !p.home && p.activeTerminal != (protocol.TerminalID{}) {
				p.closeTerminal(c, p.activeTerminal)
			}
		},
	}
	if !p.hasTerminal() {
		slots.Header = nil
		slots.Close = func(c *ui.Context) { p.disconnectProfile(c, p.fileProfile) }
	} else if shape.tabs {
		slots.Tabs = func(c *ui.Context) {
			ui.Dynamic(func() { s.tabs.Get(); s.profiles.Get(); s.content.Get(); p.renderTabs(c) })
		}
	}
	if shape.details {
		slots.Details = func(c *ui.Context) {
			ui.DynamicOn(s.profile.Get, func(profileID protocol.SshID) {
				if profileID == (protocol.SshID{}) {
					return
				}
				if mounted, ok := p.views.conversationView(profileID); ok {
					ui.Column().Key("ssh-assistant-panel").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
						mounted.Render(c)
					})
				}
			})
		}
		slots.DetailsHeader = func(c *ui.Context) {
			ui.Dynamic(func() {
				profileID := s.profile.Get()
				if profileID == (protocol.SshID{}) {
					return
				}
				if mounted, ok := p.views.conversationView(profileID); ok && mounted.Header != nil {
					mounted.Header(c, i18n.T(c, "ssh_assistant"))
				}
			})
		}
	}
	return slots
}
