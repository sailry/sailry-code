//go:build mygo1

package mobile

import (
	"reflect"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) deviceView(c *ui.Context) {
	t := &s.Palette
	ui.Show(func() bool { a.observe(); return a.removing }, func() {
		hint(c, i18n.T("device_unpairing"))
	}, func() {
		type computer struct {
			peer  wire.Object
			first bool
		}
		type directory struct {
			current []computer
			others  []computer
		}
		rows := ui.NewMemoFunc(func() directory {
			a.observe()
			current, peers := a.computers()
			var d directory
			if current != nil {
				d.current = []computer{{current, true}}
			}
			for _, p := range peers {
				if wire.RouteKey(p) != wire.RouteKey(current) {
					d.others = append(d.others, computer{p, len(d.others) == 0})
				}
			}
			return d
		}, func(a, b directory) bool { return reflect.DeepEqual(a, b) })
		key := func(v computer) string { return wire.RouteKey(v.peer) }
		ui.For(func() []computer { return rows.Get().current }, key, func(v computer) {
			viewport.Card(c).Style(s.Padding(14, 16, 4, 16), s.Gap(5)).Children(func() {
				label(c, i18n.T("device_in_use"), 14, t.TextMuted)
				a.computerRow(c, v.peer, true, true)
			})
		})
		viewport.Card(c).Style(s.Padding(2, 16, 8, 16)).Children(func() {
			ui.Row().Style(s.Height(44), s.Align(s.Center)).Children(func() {
				label(c, i18n.T("device_paired"), 14, t.TextMuted).Style(s.Grow(1))
				ui.Show(func() bool { a.observe(); return a.discovering }, func() {
					label(c, i18n.T("device_checking"), 14, t.TextMuted)
				}, func() {
					ui.Show(func() bool { a.observe(); return a.controller != nil }, func() {
						inlineAction(c, i18n.T("common_refresh"), reloadIcon, a.action(a.refreshPeers))
					})
				})
			})
			ui.For(func() []computer { return rows.Get().others }, key, func(v computer) {
				if !v.first {
					line(c, 48)
				}
				a.computerRow(c, v.peer, false, true)
			})
			ui.Row().Style(s.PaddingY(8)).Children(func() {
				directoryAction(c, i18n.T("device_connect_computer"), plus, t.Accent, t.Accent.Alpha(.1), a.action(a.showPairing))
			})
		})
	})
}

func (a *app) computerRow(c *ui.Context, p wire.Object, current, link bool) {
	t := &s.Palette
	name, key := deviceName(p), wire.RouteKey(p)
	g, ink := laptopIcon, t.TextMuted
	if current {
		g, ink = screen, t.Accent
	}
	if !wire.Direct(p) {
		g = serverIcon
	}
	sub := ui.NewMemo(func() string {
		if !wire.Direct(p) {
			a.observe()
			_, peers := a.computers()
			return i18n.With("device_route_via", "device", deviceName(selectPeer(peers, wire.EntryID(p))))
		}
		if current {
			return i18n.T("device_current_computer")
		}
		return i18n.T("device_direct")
	})
	e := ui.Row().Key(key).Style(s.Height(72), s.Gap(11), s.Align(s.Center), s.When(func() bool { return current && c.Size().Get().Width < 360 }, s.Gap(6)))
	if link {
		button(e, name, a.action(func() { a.device, a.deviceSheet = p, "device" }))
	}
	e.Children(func() {
		squareIcon(c, g, ink, 38)
		ui.Column().Style(homeFlex, s.Gap(5)).Children(func() {
			if current && !link {
				ui.Text(sub.Get).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"), s.FontSize(16), s.TextColor(t.Text))
				return
			}
			label(c, name, 16, t.Text).Style(s.Ellipsis("…"))
			ui.Text(sub.Get).Style(s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"), s.FontSize(14), s.TextColor(t.TextMuted))
		})
		if current {
			a.connectedBadge(c)
		} else if wire.Unavailable(p) {
			label(c, i18n.T("device_unavailable"), 14, t.TextMuted).Style(s.Radius(10), s.Padding(4, 8), s.Background(t.SurfaceHover))
		}
		if link {
			icon(c, arrow, 16, t.TextMuted)
		}
	})
}

func (a *app) devicePanel(c *ui.Context) {
	type panel struct {
		stage, key, title string
		active            bool
		fraction          float32
	}
	ui.DynamicOn(func() panel {
		a.observe()
		if a.deviceSheet == "" {
			return panel{}
		}
		current, _ := a.computers()
		key := wire.RouteKey(a.device)
		active := a.device != nil && key == wire.RouteKey(current)
		title, height := a.devicePanelInfo(a.device, active)
		fraction := (height + c.SafeArea().Get().Bottom) / max(c.Size().Get().Height, 1)
		return panel{a.deviceSheet, key, title, active, fraction}
	}, func(p panel) {
		if p.stage == "" {
			return
		}
		dismiss := a.action(a.closeDeviceSheet)
		viewport.Drawer(c, p.title, p.fraction, dismiss, func() {
			viewport.DrawerHeader(c, p.title, "", dismiss)
			viewport.Scroll(c).Key(p.stage).Style(homeBody).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
					if p.stage == "device" {
						a.deviceActions(c, a.device, p.active)
						return
					}
					t := &s.Palette
					confirm, action := i18n.T("device_confirm_disconnect"), a.confirmDisconnect
					if p.stage == "unpair" {
						confirm, action = i18n.T("device_confirm_unpair"), a.confirmUnpair
						card(c, func() {
							ui.Column().Style(s.Padding(12, 16), s.Gap(6)).Children(func() {
								label(c, deviceName(a.device), 16, t.Text).Style(s.Ellipsis("…"))
								ui.Text(i18n.T("device_clear_cache_warning")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
							})
						})
					}
					ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
						directoryAction(c, i18n.T("common_cancel"), nil, t.Text, t.Surface, dismiss)
						directoryAction(c, confirm, nil, t.Danger, t.Danger.Alpha(.09), a.action(action))
					})
				})
			})
		})
	})
}

func (a *app) deviceActions(c *ui.Context, selected wire.Object, active bool) {
	card(c, func() {
		ui.Column().Style(s.Padding(6, 16)).Children(func() { a.computerRow(c, selected, active, false) })
	})
	if active {
		card(c, func() { row(c, i18n.T("device_disconnect"), "", unplugIcon, a.action(a.askDisconnect)) })
	} else {
		// Discovery can replace or remove the selected route while the panel is open.
		peer := func() wire.Object {
			_, peers := a.computers()
			return selectPeer(peers, wire.RouteKey(selected))
		}
		title := i18n.T("device_connect")
		e := ui.Row().Style(s.Height(48), homeCenter, s.Radius(16), s.Background(func() s.Color { return accentFill(c.Theme()) })).Disabled(func() bool { a.observe(); return peer() == nil })
		button(e, title, a.action(func() {
			if p := peer(); p != nil {
				a.selectComputer(p)
			}
		})).Children(func() {
			ui.Text(title).Style(s.FontSize(16), s.SingleLine(true), s.TextColor(func() s.Color { _, ink := viewport.Primary(c.Theme()); return ink }))
		})
	}
	if wire.Direct(selected) {
		ui.Row().Children(func() {
			danger := s.Palette.Danger
			directoryAction(c, i18n.T("device_unpair"), trashIcon, danger, danger.Alpha(.09), a.action(func() { a.deviceSheet = "unpair" }))
		})
	}
}
