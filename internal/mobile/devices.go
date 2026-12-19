package mobile

import (
	"slices"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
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

func (a *app) devicePanelInfo(selected wire.Object, active bool) (string, float32) {
	switch a.deviceSheet {
	case "disconnect":
		return i18n.With("device_disconnect_host", "device", a.hostLabel()), 152
	case "unpair":
		return i18n.T("device_unpair_title"), 245
	}
	title := i18n.T("device_choose_computer")
	if active {
		title = deviceName(selected)
	}
	height := float32(245)
	if wire.Direct(selected) {
		height += 56
	}
	return title, height
}

func (a *app) confirmDisconnect() {
	a.device, a.deviceSheet = nil, ""
	a.disconnectDevice()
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
