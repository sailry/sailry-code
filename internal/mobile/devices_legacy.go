//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) deviceView(c *ui.Context) {
	if a.removing {
		hint(c, i18n.T("device_unpairing"))
		return
	}
	t := c.Theme()
	current, peers := a.computers()
	if current != nil {
		viewport.Card(c).Padding(14, 16, 4, 16).Gap(5).Children(func() {
			label(c, i18n.T("device_in_use"), 14, t.TextMuted)
			a.computerRow(c, current, true, true)
		})
	}
	viewport.Card(c).Padding(2, 16, 8, 16).Children(func() {
		ui.Row(c).Height(44).AlignItems(ui.Center).Children(func() {
			label(c, i18n.T("device_paired"), 14, t.TextMuted).Grow(1)
			if a.discovering {
				label(c, i18n.T("device_checking"), 14, t.TextMuted)
			} else if a.controller != nil {
				inlineAction(c, i18n.T("common_refresh"), reloadIcon, a.refreshPeers)
			}
		})
		seen := false
		for _, p := range peers {
			if wire.RouteKey(p) == wire.RouteKey(current) {
				continue
			}
			if seen {
				line(c, 48)
			}
			a.computerRow(c, p, false, true)
			seen = true
		}
		ui.Row(c).PaddingY(8).Children(func() {
			directoryAction(c, i18n.T("device_connect_computer"), plus, t.Accent, t.Accent.Alpha(.1), a.showPairing)
		})
	})
}

func (a *app) computerRow(c *ui.Context, p wire.Object, current, link bool) {
	t := c.Theme()
	name, key := deviceName(p), wire.RouteKey(p)
	g, ink, sub := laptopIcon, t.TextMuted, i18n.T("device_direct")
	if current {
		g, ink, sub = screen, t.Accent, i18n.T("device_current_computer")
	}
	if !wire.Direct(p) {
		_, peers := a.computers()
		g = serverIcon
		sub = i18n.With("device_route_via", "device", deviceName(selectPeer(peers, wire.EntryID(p))))
	}
	e := ui.Row(c.Key(key)).Height(72).Gap(11).AlignItems(ui.Center)
	if width, _ := c.Size(); current && width < 360 {
		e.Gap(6)
	}
	if link {
		button(e, name, func() { a.device, a.deviceSheet = p, "device" })
	}
	e.Children(func() {
		squareIcon(c, g, ink, 38)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
			if current && !link {
				label(c, sub, 16, t.Text).Ellipsis("…")
				return
			}
			label(c, name, 16, t.Text).Ellipsis("…")
			label(c, sub, 14, t.TextMuted).Ellipsis("…")
		})
		if current {
			a.connectedBadge(c)
		} else if wire.Unavailable(p) {
			label(c, i18n.T("device_unavailable"), 14, t.TextMuted).Radius(10).Padding(4, 8).Background(t.SurfaceHover)
		}
		if link {
			icon(c, arrow, 16, t.TextMuted)
		}
	})
}

func (a *app) devicePanel(c *ui.Context) {
	t := c.Theme()
	selected, stage := a.device, a.deviceSheet
	current, peers := a.computers()
	active := selected != nil && wire.RouteKey(selected) == wire.RouteKey(current)
	title, height := a.devicePanelInfo(selected, active)
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	viewport.Drawer(c, title, (height+bottom)/max(h, 1), a.closeDeviceSheet, func() {
		viewport.DrawerHeader(c, title, "", a.closeDeviceSheet)
		viewport.Scroll(c.Key(stage)).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				if stage == "device" {
					card(c, func() {
						ui.Column(c).Padding(6, 16).Children(func() { a.computerRow(c, selected, active, false) })
					})
					if active {
						card(c, func() { row(c, i18n.T("device_disconnect"), "", unplugIcon, a.askDisconnect) })
					} else {
						peer := selectPeer(peers, wire.RouteKey(selected))
						title := i18n.T("device_connect")
						fill, ink := viewport.Primary(t)
						button(ui.Row(c).Height(48).Center().Radius(16).Disabled(peer == nil).Background(fill), title, func() { a.selectComputer(peer) }).Children(func() { label(c, title, 16, ink) })
					}
					if wire.Direct(selected) {
						ui.Row(c).Children(func() {
							directoryAction(c, i18n.T("device_unpair"), trashIcon, t.Danger, t.Danger.Alpha(.09), func() { a.deviceSheet = "unpair" })
						})
					}
					return
				}
				confirm, action := i18n.T("device_confirm_disconnect"), a.confirmDisconnect
				if stage == "unpair" {
					confirm, action = i18n.T("device_confirm_unpair"), a.confirmUnpair
					card(c, func() {
						ui.Column(c).Padding(12, 16).Gap(6).Children(func() {
							label(c, deviceName(selected), 16, t.Text).Ellipsis("…")
							ui.Text(c, i18n.T("device_clear_cache_warning")).FontSize(14).TextColor(t.TextMuted)
						})
					})
				}
				ui.Row(c).FillWidth().Gap(10).Children(func() {
					directoryAction(c, i18n.T("common_cancel"), nil, t.Text, t.Surface, a.closeDeviceSheet)
					directoryAction(c, confirm, nil, t.Danger, t.Danger.Alpha(.09), action)
				})
			})
		})
	})
}
