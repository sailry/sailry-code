//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (p *sshPage) slots() native.WorkspaceSlots {
	slots := native.WorkspaceSlots{
		PreferenceKey:      preferenceKey,
		MinNavigationWidth: 220,
		MinDetailsWidth:    320,
		DetailsLabel:       "ssh_assistant",
		Navigation: func(c *ui.Context) {
			activeID := protocol.SshID{}
			if prof, ok := p.activeProfile(); ok {
				activeID = prof.ID
			}
			p.sidebar.render(c, p.profiles, p.connectedProfileSet(), activeID, p.locked(), p.importHintDismissed(), p.sidebarCallbacks())
		},
		Title: func(c *ui.Context) {
			ui.Text(c.Key("title"), i18n.T(c, "ssh")).FontSize(kit.RowFont).SingleLine().Shrink(1).TextColor(theme.Of(c).Foreground)
		},
		Header: p.renderHeader,
		Close: func(c *ui.Context) {
			if !p.home && p.activeTerminal != (protocol.TerminalID{}) {
				p.closeTerminal(c, p.activeTerminal)
			}
		},
	}
	if !p.hasTerminal() {
		slots.Header = nil
		slots.Close = func(c *ui.Context) { p.disconnectProfile(c, p.fileProfile) }
	} else if len(p.terminals) > 0 {
		slots.Tabs = p.renderTabs
	}
	if prof, ok := p.activeProfile(); ok {
		profileID := prof.ID
		slots.Details = func(c *ui.Context) {
			if mounted, ok := p.views.conversationView(profileID); ok {
				ui.Column(c.Key("ssh-assistant-panel")).Fill().MinWidth(0).MinHeight(0).Children(func() {
					mounted.Render(c)
				})
			}
		}
		slots.DetailsHeader = func(c *ui.Context) {
			if mounted, ok := p.views.conversationView(profileID); ok && mounted.Header != nil {
				mounted.Header(c, i18n.T(c, "ssh_assistant"))
			}
		}
	}
	return slots
}

func (p *sshPage) renderTabs(c *ui.Context) {
	tabs := make([]kit.NavigationTab, 0, len(p.terminals))
	for _, info := range p.terminals {
		label := i18n.T(c, "ssh")
		if info.Ssh != nil {
			if prof, ok := p.findProfile(*info.Ssh); ok && prof.Name != "" {
				label = prof.Name
			}
		}
		tabs = append(tabs, kit.NavigationTab{
			ID:       info.ID.String(),
			Label:    label,
			Icon:     icons.Terminal,
			Closable: true,
		})
	}
	selected := ""
	if !p.home && p.activeTerminal != (protocol.TerminalID{}) {
		selected = p.activeTerminal.String()
	}
	kit.NavigationTabs(c.Key("ssh-tabs"), tabs, kit.NavigationTabsProps{
		Selected:   selected,
		CloseLabel: i18n.T(c, "close"),
		MaxWidth:   180,
		Select: func(idStr string) {
			for _, info := range p.terminals {
				if info.ID.String() == idStr {
					p.selectTerminal(info.ID, true)
					return
				}
			}
		},
		Close: func(idStr string) {
			for _, info := range p.terminals {
				if info.ID.String() == idStr {
					p.closeTerminal(c, info.ID)
					return
				}
			}
		},
	})
}

func (p *sshPage) renderHeader(c *ui.Context) {
	_, hasActive := p.activeTerminalInfo()
	ui.Row(c.Key("header")).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
		kit.IconButton(c.Key("ssh-sftp-toggle"), icons.Folder, i18n.T(c, "ssh_sftp"), 28, p.sftpOpen).
			Shrink(0).Disabled(p.locked() || !hasActive).OnClick(func() {
			if _, ok := p.activeTerminalInfo(); ok && !p.locked() {
				p.sftpOpen = !p.sftpOpen
			}
		})
	})
}

// Main content rendering.

func (p *sshPage) render(c *ui.Context) {
	if p.hasTerminal() && p.services.TerminalLaunch != nil {
		p.lastLaunch = p.services.TerminalLaunch(c)
	}
	pal := theme.Of(c)
	active, hasActive := p.activeTerminalInfo()
	browser := p.activeBrowser()
	opened := p.hasDialogOpen()
	connecting := !opened && p.pending != nil && !p.pending.task.isUnknown() &&
		(p.pending.task.commandKind() == "check_ssh" || p.pending.task.commandKind() == "open_ssh_terminal")

	root := ui.Box(c.Key("ssh-workspace-body")).Fill().MinWidth(0).MinHeight(0)
	root.Children(func() {
		ui.Column(c.Key("ssh-body")).Fill().MinWidth(0).MinHeight(0).Children(func() {
			if p.pending != nil && p.pending.task.isUnknown() && !p.hasModalRecovery() {
				p.renderUnknownRecoveryBar(c)
			}
			ui.Box(c.Key("ssh-content")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() {
				switch {
				case !p.loaded || connecting:
					ui.Box(c).Fill()
				case !p.hasTerminal() && browser != nil:
					ui.Column(c.Key("ssh-sftp-drawer")).Fill().MinHeight(0).MinWidth(0).Children(func() { p.renderFilesPanel(c, browser) })
				case hasActive && p.sftpOpen && browser != nil:
					p.renderTerminalWithSFTP(c, active, browser, pal)
				case hasActive:
					p.renderTerminalArea(c, active)
				default:
					p.renderLanding(c)
				}
			})
		})

		if connecting {
			ui.Column(c.Key("ssh-connecting")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				Background(pal.Background.Alpha(0.55)).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				kit.Loader(c, 28)
			})
		}
	})

	p.renderDialogs(c)
}

func (p *sshPage) renderTerminalArea(c *ui.Context, active protocol.TerminalInfo) {
	if p.closingTerminals[active.ID] {
		ui.Box(c).Fill()
		return
	}
	p.views.renderTerminal(c, active.ID)
}

func (p *sshPage) renderTerminalWithSFTP(c *ui.Context, active protocol.TerminalInfo, browser *sftpBrowser, pal *theme.Palette) {
	container := ui.Box(c.Key("ssh-term-sftp-wrap")).Fill().MinWidth(0).MinHeight(0)
	availH := container.Bounds().H
	if availH <= 0 {
		_, winH := c.Size()
		if winH > 100 {
			availH = winH - 52
		}
	}
	if availH > 0 {
		if p.splitTop <= 0 {
			p.splitTop = max(availH-240, 120)
		} else if p.lastSplitH > 0 && availH != p.lastSplitH {
			p.splitTop += availH - p.lastSplitH
		}
		maxTop := max(availH-140, 120)
		minTop := max(availH-520, 120)
		if minTop > maxTop {
			minTop = maxTop
		}
		p.splitTop = min(max(p.splitTop, minTop), maxTop)
		p.lastSplitH = availH
	}
	container.Children(func() {
		ui.SplitVertical(c.Key("ssh-term-sftp"), &p.splitTop, func() {
			p.renderTerminalArea(c, active)
		}, func() {
			ui.Column(c.Key("ssh-sftp-drawer")).Fill().MinHeight(0).MinWidth(0).
				BorderWidth(1, 0, 0, 0).BorderColor(pal.Border).Children(func() {
				p.renderFilesPanel(c, browser)
			})
		}).Fill()
	})
}

func (p *sshPage) renderLanding(c *ui.Context) {
	ui.Column(c.Key("ssh-landing")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(24).Children(func() {
		if p.moduleMissing {
			kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "ssh_unavailable")})
			return
		}
		kit.Result(c, kit.ResultProps{
			Icon:  icons.Terminal,
			Title: i18n.T(c, "ssh_workspace_empty"),
			Extra: func() {
				label := i18n.T(c, "ssh_new")
				kit.Primary(c.Key("ssh-new"), label, p.locked()).Children(func() {
					ui.Icon(c, icons.Plus).FontSize(15).Shrink(0)
					ui.Text(c, label).FontSize(kit.RowFont).SingleLine()
				}).OnClick(func() {
					p.openEditor(nil, "")
				})
			},
		})
	})
}

type workspaceSignals struct{}

func (p *sshPage) publish() {}
