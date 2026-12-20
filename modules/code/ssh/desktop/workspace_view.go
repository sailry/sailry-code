package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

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
	kit.NavigationTabs(c, tabs, kit.NavigationTabsProps{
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
	}).Key("ssh-tabs")
}

func (p *sshPage) renderHeader(c *ui.Context) {
	_, hasActive := p.activeTerminalInfo()
	ui.Row().Key("header").Style(style.Shrink(0), style.Gap(4), style.Align(style.Center)).Children(func() {
		kit.IconButton(c, icons.Folder, i18n.T(c, "ssh_sftp"), 28, p.sftpOpen).Key("ssh-sftp-toggle").Style(style.Shrink(0)).Disabled(p.locked() || !hasActive).OnClick(func() {
			if _, ok := p.activeTerminalInfo(); ok && !p.locked() {
				p.sftpOpen = !p.sftpOpen
				p.publish()
			}
		})
	})
}

// Main content rendering.

func (p *sshPage) render(c *ui.Context) {
	if p.hasTerminal() && p.services.TerminalLaunch != nil {
		ui.Effect(func() { p.lastLaunch = p.services.TerminalLaunch(c) })
	}
	s := p.bindings()
	root := ui.Box().Key("ssh-workspace-body").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	root.Children(func() {
		ui.Column().Key("ssh-body").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			ui.DynamicOn(s.recovery.Get, func(r recoveryState) {
				if r.visible {
					p.renderUnknownRecoveryBar(c)
				}
			})
			ui.Box().Key("ssh-content").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(s.content.Get, func(state contentState) {
					active, hasActive := p.activeTerminalInfo()
					browser := state.browser
					switch {
					case !state.loaded || state.connecting:
						ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
					case !p.hasTerminal() && browser != nil:
						ui.Column().Key("ssh-sftp-drawer").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.MinWidth(0)).Children(func() { p.renderFilesPanel(c, browser) })
					case hasActive && state.drawer && browser != nil:
						p.renderTerminalWithSFTP(c, active, browser)
					case hasActive:
						p.renderTerminalArea(c, active)
					default:
						ui.DynamicOn(s.locked.Get, func(bool) { p.renderLanding(c) })
					}
				})
			})
		})

		ui.Show(func() bool { return s.content.Get().connecting }, func() {
			ui.Column().Key("ssh-connecting").Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(func() style.Color { return theme.Of(c).Background.Alpha(0.55) }), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				kit.Loader(c, 28)
			})
		})
	})

	p.renderDialogs(c)
}

func (p *sshPage) renderTerminalArea(c *ui.Context, active protocol.TerminalInfo) {
	if p.closingTerminals[active.ID] {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
		return
	}
	p.views.renderTerminal(c, active.ID)
}

func (p *sshPage) renderTerminalWithSFTP(c *ui.Context, active protocol.TerminalInfo, browser *sftpBrowser) {
	container := ui.Box().Key("ssh-term-sftp-wrap").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	size := container.Size()
	split := ui.NewSignal(p.splitTop)
	ui.Watch(func() float32 { return size.Get().Height }, func(availH, _ float32) {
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
			split.Set(p.splitTop)
		}
	})
	ui.Watch(split.Get, func(v, _ float32) { p.splitTop = v })
	container.Children(func() {
		ui.SplitVertical(split, func() {
			p.renderTerminalArea(c, active)
		}, func() {
			ui.Column().Key("ssh-sftp-drawer").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.MinWidth(0), style.BorderWidth(1, 0, 0, 0), style.BorderColor(func() style.Color { return theme.Of(c).Border })).Children(func() {
				p.renderFilesPanel(c, browser)
			})
		}).Key("ssh-term-sftp").Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}

func (p *sshPage) renderLanding(c *ui.Context) {
	ui.Column().Key("ssh-landing").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24)).Children(func() {
		if p.moduleMissing {
			kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "ssh_unavailable")})
			return
		}
		kit.Result(c, kit.ResultProps{
			Icon:  icons.Terminal,
			Title: i18n.T(c, "ssh_workspace_empty"),
			Extra: func() {
				label := i18n.T(c, "ssh_new")
				kit.Primary(c, label, p.locked()).Key("ssh-new").Children(func() {
					ui.Icon(icons.Plus).Style(style.FontSize(15), style.Shrink(0))
					ui.Text(label).Style(style.FontSize(kit.RowFont), style.SingleLine(true))
				}).OnClick(func() {
					p.openEditor(nil, "")
				})
			},
		})
	})
}
