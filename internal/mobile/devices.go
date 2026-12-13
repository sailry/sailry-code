package mobile

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var (
	serverIcon = glyph("<rect x='3' y='3' width='18' height='7' rx='2'/><rect x='3' y='14' width='18' height='7' rx='2'/><path d='M7 6.5h.5M7 17.5h.5'/>")
	laptopIcon = glyph("<rect x='4' y='4' width='16' height='13' rx='2'/><path d='M4 17l-2 3h20l-2-3'/>")
	reloadIcon = glyph("<path d='M20 4v6h-6M4 20v-6h6M4 9a8 8 0 0 1 15-2l1 3M20 15a8 8 0 0 1-15 2l-1-3'/>")
	unplugIcon = glyph("<path d='m7 19-4 4m18-22-4 4M3 14l7 7 3-3-7-7zM11 6l7 7 3-3-7-7zM9 14l2-2m1 5 2-2'/>")
	trashIcon  = glyph("<path d='M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15m-9 4v7m4-7v7'/>")
)

func (a *app) showPairing() {
	a.pairFromDevices = a.page == devices
	a.connecting = nil
	a.page, a.code, a.pin, a.notice = pairing, false, "", ""
}

func (a *app) askDisconnect() {
	if a.demoReturn != nil {
		a.disconnectDevice()
		return
	}
	a.deviceSheet = "disconnect"
}

func (a *app) closeDeviceSheet() {
	if a.device != nil && a.deviceSheet != "device" {
		a.deviceSheet = "device"
		return
	}
	a.device, a.deviceSheet = nil, ""
}

// Sample routes never enter the trusted directory or the persisted selection.
func (a *app) computers() (wire.Object, []wire.Object) {
	if a.demo == nil {
		return a.address, a.peers
	}
	peers, ok := a.sample["devices"].([]wire.Object)
	if !ok {
		peers = []wire.Object{
			{"id": "studio", "relationship": wire.Object{"name": i18n.T("demo_studio_mac")}},
			{"id": "notebook", "relationship": wire.Object{"name": "MacBook Pro"}},
			{"id": "build", "entry_address": wire.Object{"id": "studio"}, "relationship": wire.Object{"name": i18n.T("demo_build_server")}},
		}
		a.sample["devices"], a.sample["current"] = peers, "studio"
	}
	return selectPeer(peers, wire.String(a.sample, "current")), peers
}

func (a *app) selectComputer(peer wire.Object) {
	a.device, a.deviceSheet = nil, ""
	if a.demo == nil {
		a.connect("", "", peer)
		return
	}
	a.sample["current"], a.sample["computer"] = wire.RouteKey(peer), deviceName(peer)
	a.page = home
}

func (a *app) confirmUnpair() {
	a.deviceSheet = ""
	if a.demo == nil {
		a.forgetDevice()
		a.device = nil
		return
	}
	entry := wire.EntryID(a.device)
	a.device = nil
	current, peers := a.computers()
	peers = slices.DeleteFunc(peers, func(p wire.Object) bool { return wire.EntryID(p) == entry })
	a.sample["devices"] = peers
	if len(peers) == 0 {
		a.disconnectDevice()
	} else if wire.EntryID(current) == entry {
		a.sample["current"], a.sample["computer"] = wire.RouteKey(peers[0]), deviceName(peers[0])
	}
}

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
	title := i18n.T("device_choose_computer")
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	height := float32(245)
	switch stage {
	case "disconnect":
		title, height = i18n.With("device_disconnect_host", "device", a.hostLabel()), 152
	case "unpair":
		title = i18n.T("device_unpair_title")
	default:
		if active {
			title = deviceName(selected)
		}
		if wire.Direct(selected) {
			height += 56
		}
	}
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
				confirm, action := i18n.T("device_confirm_disconnect"), func() { a.device, a.deviceSheet = nil, ""; a.disconnectDevice() }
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
