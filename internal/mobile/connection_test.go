package mobile

import (
	"context"
	"testing"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func childRoute(entry, target string) wire.Object {
	return wire.Object{"id": target, "entry_address": wire.Object{"id": entry},
		"route": wire.Object{"entry": entry, "target": target}, "relationship": wire.Object{"direct": false}}
}

func TestSelectedComputerRespectsRouteAndTrust(t *testing.T) {
	a, b := wire.Object{"id": "a"}, wire.Object{"id": "b"}
	ab := childRoute("a", "b")
	got := []wire.Object{a, ab}
	if wire.RouteKey(selectPeer(got, "")) != "a" || wire.RouteKey(selectPeer(got, "a/b")) != "a/b" {
		t.Fatal("picked wrong computer")
	}
	got = append(got, b)
	if selectPeer(got, "") != nil || selectPeer(got, "c/b") != nil {
		t.Fatal("ambiguous or stale selection changed target")
	}
	ab["source_fault"] = wire.Object{"code": "permission_denied"}
	if selectPeer(got, "a/b") != nil || wire.RouteKey(selectPeer(got, "b")) != "b" {
		t.Fatal("offline child leaked to a different route")
	}
}

func TestDraftIsolationOnSwitchAndUnpair(t *testing.T) {
	a := newApp()
	direct := wire.Object{"id": "a"}
	via := childRoute("a", "b")
	a.peers = []wire.Object{direct, via, {"id": "b"}}
	a.address = via
	a.preferred = "a/b"
	a.drafts["new:"] = &composer{draft: "private", request: "unconfirmed"}
	a.disconnectDevice()
	a.restoreDrafts("b")
	if len(a.drafts) != 0 {
		t.Fatal("same target on another route saw a draft")
	}
	a.restoreDrafts("a/b")
	if a.drafts["new:"].request != "unconfirmed" {
		t.Fatal("lost original request identity")
	}
	a.address = via
	a.disconnectDevice()
	a.deviceResult(direct, nil)
	if len(a.peers) != 1 || wire.RouteKey(a.peers[0]) != "b" || a.preferred != "" || len(a.suspended) != 0 {
		t.Fatal("unpair left a resource, selection or draft behind")
	}
}

func TestNoUnpairForIndirectConnection(t *testing.T) {
	a := newApp()
	a.page = devices
	a.peers = []wire.Object{
		{"id": "a", "relationship": wire.Object{"name": "Desktop"}}, childRoute("a", "b"),
	}
	v := newTester(t, a.view, 350, 740)
	for _, name := range v.Texts() {
		if name == "Unpair Computer b" {
			t.Fatal("child has own trust control")
		}
	}
	if _, ok := v.Find("Via Desktop"); !ok {
		t.Fatalf("missing route origin: %v", v.Texts())
	}
	tap(t, v, "Computer b")
	if a.deviceSheet != "device" || v.HasText("Unpair") || !v.HasText("Connect") {
		t.Fatal("child cannot be connected or exposes trust controls")
	}
	a.forgetDevice()
	if a.removing || a.host != nil {
		t.Fatal("tried to unpair a resource")
	}
}

func TestCancelPairLeavesCurrentChatAndDraft(t *testing.T) {
	a := newApp()
	a.host, a.disconnect = context.WithCancel(t.Context())
	defer a.reset()
	pairCtx, cancel := context.WithCancel(a.host)
	a.page, a.busy, a.stopPair = pairing, true, cancel
	a.drafts["chat:one"] = &composer{draft: "hello"}
	a.back()
	if a.host.Err() != nil || pairCtx.Err() == nil || a.busy || a.drafts["chat:one"].draft != "hello" {
		t.Fatal("canceling pairing must only cancel the invitation")
	}
}

func TestNotificationBaselineDeduplicationAndIsolation(t *testing.T) {
	n := notificationState{}
	via := childRoute("a", "b")
	chats := inbox.Overview{Chats: []inbox.Chat{{ID: "chat", Unread: true}}}
	notice := func(origin string, cursor int, kind string) wire.Object {
		return wire.Object{"kind": kind, "id": wire.Object{"entry": origin, "node": "b", "cursor": cursor, "target": wire.Object{"Session": "chat"}}, "message": "private content"}
	}
	old := notice("a", 1, "Completed")
	if got := n.fresh([]wire.Object{old}, chats, via); len(got) > 0 {
		t.Fatal("history produced notifications")
	}
	recent := []wire.Object{notice("b", 1, "Approval"), old, notice("a", 2, "Input"), notice("a", 3, "Failed")}
	got := n.fresh(recent, chats, via)
	if len(got) != 1 || got[0].session != "chat" || got[0].message != "Your reply is needed" {
		t.Fatalf("unexpected notices: %+v", got)
	}
	if len(n.fresh(recent, chats, via)) > 0 {
		t.Fatal("repeated snapshot notified twice")
	}
	if alertID("a/b", "chat") == alertID("b", "chat") {
		t.Fatal("notification route collision")
	}
	n.reset()
	if len(n.fresh(recent, chats, via)) > 0 {
		t.Fatal("switching devices replayed old notifications")
	}
}

func TestSessionPreferenceSurvivesDemoAndStop(t *testing.T) {
	a := newApp()
	a.long = true
	a.startDemo()
	defer a.reset()
	a.openThread(a.overview.Chats[1])
	a.toggleLong()
	a.submit(a.thread.active())
	if !a.long || a.thread.active() != "" {
		t.Fatal("stopping a turn changed the long task preference")
	}
	a.toggleLong()
	a.reset()
	if !a.long {
		t.Fatal("demo overwrote live preferences")
	}
}

func TestTerminalDisconnectRetainsUncertainDraftUntilReconnection(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.page = home
	a.host, a.disconnect = context.WithCancel(t.Context())
	a.address = wire.Object{"id": "work"}
	d := &composer{draft: "Keep me", sending: true}
	a.drafts["chat:one"] = d
	a.lost = true
	a.finishFailure()
	if a.host == nil || a.drafts["chat:one"] == nil {
		t.Fatal("dropped an in-flight request")
	}
	d.request, d.sending = "original", false
	a.finishFailure()
	if a.page != pairing || a.host != nil || len(a.drafts) > 0 {
		t.Fatal("failed to leave the failed connection")
	}
	a.restoreDrafts("work")
	if a.drafts["chat:one"] != d || d.request != "original" || d.draft != "Keep me" || d.sending {
		t.Fatal("lost the original request or its draft")
	}
}

func TestSampleDeviceDrawersIsolateSavedTrust(t *testing.T) {
	a := newApp()
	defer a.reset()
	a.peers = []wire.Object{{"id": "saved"}}
	a.preferred = "saved"
	a.startDemo()
	a.showDevices()
	v := newTester(t, a.view, 320, 650)
	v.SetInsets(34, 0, 34, 0)
	tap(t, v, "Studio Mac")
	// The sheet receives pointer events for its pass-through handle.
	handle, ok := v.Find("Expand")
	if !ok {
		t.Fatal(v.Texts())
	}
	testClickAt(v, handle.X+handle.W/2, handle.Y+10)
	v.Frame()
	if _, ok := v.Find("Collapse"); !ok {
		t.Fatal("handle did not expand the sheet", v.Texts())
	}
	testResize(v, 390, 740)
	v.SetInsets(44, 0, 24, 0)
	v.Frame()
	if _, ok := v.Find("Collapse"); !ok {
		t.Fatal("resizing collapsed the device drawer", v.Texts())
	}
	tap(t, v, "Disconnect")
	if a.deviceSheet != "disconnect" || a.demo == nil {
		t.Fatal("disconnect without confirmation")
	}
	tap(t, v, "Cancel")
	tap(t, v, "Close")
	tap(t, v, "Build server")
	if v.HasText("Unpair") {
		t.Fatal("indirect route exposed unpair")
	}
	tap(t, v, "Connect")
	if a.page != home || a.hostLabel() != "Build server" || a.address != nil {
		t.Fatal("wrong sample switch")
	}
	a.showDevices()
	a.changed()
	v.Frame()
	tap(t, v, "Studio Mac")
	tap(t, v, "Unpair")
	tap(t, v, "Confirm unpair")
	current, peers := a.computers()
	if len(peers) != 1 || wire.RouteKey(current) != "notebook" || a.hostLabel() != "MacBook Pro" {
		t.Fatal("sample unpair did not remove dependent routes")
	}
	tap(t, v, "Connect computer")
	tap(t, v, "Back")
	if a.page != devices {
		t.Fatal("pair returned to wrong page")
	}
	tap(t, v, "MacBook Pro")
	tap(t, v, "Unpair")
	tap(t, v, "Confirm unpair")
	if a.page != pairing || a.demo != nil || a.preferred != "saved" || len(a.peers) != 1 || wire.RouteKey(a.peers[0]) != "saved" {
		t.Fatal("sample mutation affected saved computers")
	}
}

func TestNetworkSwitchWhileReconnecting(t *testing.T) {
	a := newApp()
	a.controller = &wire.Controller{}
	a.refreshing = true
	a.networkChanged(mygo.NetworkStatus{})
	if a.recheckNetwork {
		t.Fatal("offline change triggered a new check")
	}
	a.networkChanged(mygo.NetworkStatus{Online: true, Metered: true})
	if !a.recheckNetwork {
		t.Fatal("lost cellular handover during a probe")
	}
	a.reset()
	a.networkChanged(mygo.NetworkStatus{Online: true})
	if a.refreshing || a.recheckNetwork {
		t.Fatal("retry leaked to the next pairing")
	}
}

func TestLocalNotificationKindsAndPendingTransitions(t *testing.T) {
	via := childRoute("phone", "host")
	v := inbox.Overview{Chats: []inbox.Chat{{ID: "chat", Unread: true, Pending: true, Waiting: "approval"}}}
	approval := alertSignature(v)
	v.Chats[0].Waiting = "input"
	if approval == alertSignature(v) {
		t.Fatal("new question after an approval did not refresh the inbox")
	}
	for _, tc := range []struct {
		kind any
		body string
	}{
		{"Approval", "Approval needed"}, {"Input", "Your reply is needed"}, {"Completed", "Task completed"}, {"Failed", "Task failed"},
		{wire.Object{"Notification": "error"}, "A session encountered an error"},
	} {
		n := notificationState{}
		n.fresh(nil, v, via)
		notices := []wire.Object{{"kind": tc.kind, "session": "chat", "message": "private text", "id": wire.Object{"entry": "phone", "node": "host", "cursor": 1}}}
		if got := n.fresh(notices, v, via); len(got) != 1 || got[0].message != tc.body || got[0].session != "chat" {
			t.Fatalf("%v: %+v", tc.kind, got)
		}
		if got := n.fresh(notices, v, via); len(got) != 0 {
			t.Fatalf("duplicate: %+v", got)
		}
	}
}

func TestBackgroundConnectionFollowsDeviceLifetime(t *testing.T) {
	a := newApp()
	a.background.enabled = true
	a.alerts.askOnConnect = true
	a.alerts.reset()
	if a.wantsBackground() || !a.alerts.askOnConnect {
		t.Fatal("detached controller changed the initial settings")
	}
	a.controller = &wire.Controller{}
	a.inactive = true
	if !a.wantsBackground() {
		t.Fatal("locking or temporarily losing transport stopped background messaging")
	}
	a.background.enabled = false
	if a.wantsBackground() {
		t.Fatal("user opt-out ignored")
	}
	a.background.enabled = true
	a.demo = map[string][]inbox.Message{}
	if a.wantsBackground() {
		t.Fatal("demo must not start a service")
	}
}

func TestNotificationFollowsOriginalReadOnlyDiscussion(t *testing.T) {
	a := newApp()
	a.startDemo()
	defer a.reset()
	a.page = home
	a.address = childRoute("entry", "computer")
	a.overview = inbox.Overview{
		Connected: true,
		Chats:     []inbox.Chat{{ID: "new", BotID: "role:a", PermissionScope: inbox.PermissionDirectory}},
		Archived:  []inbox.Chat{{ID: "old", BotID: "role:a", PermissionScope: inbox.PermissionDirectory, ReadOnly: true}, {ID: "other"}},
	}
	for _, id := range []string{alertID("elsewhere", "old"), alertID(wire.RouteKey(a.address), "other")} {
		a.alerts.tapped = id
		a.routeNotification()
		if a.thread != nil {
			t.Fatal("notification opened a different route or an unrelated archive")
		}
	}
	a.alerts.tapped = alertID(wire.RouteKey(a.address), "old")
	a.routeNotification()
	if a.thread == nil || a.thread.chat.ID != "old" || !a.thread.chat.ReadOnly || a.alerts.tapped != "" {
		t.Fatal("notification must open the original transcript in read-only mode")
	}
}
