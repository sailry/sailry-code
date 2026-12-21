package mobile

import (
	"context"
	"errors"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/preferences"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-code/internal/product"
)

// Routes are scoped to the trusted computer as well as the execution target.
// Never change the destination of a draft on a failed directory refresh.
func selectPeer(peers []wire.Object, key string) wire.Object {
	var only wire.Object
	count := 0
	for _, peer := range peers {
		if key != "" && wire.RouteKey(peer) == key && (wire.Direct(peer) || !wire.Unavailable(peer)) {
			return peer
		}
		if wire.Direct(peer) {
			only, count = peer, count+1
		}
	}
	if key == "" && count == 1 {
		return only
	}
	return nil
}

func (a *app) rememberRoute(key string) {
	if a.preferred == key {
		return
	}
	a.preferred = key
	if a.win != nil && preferences.Set("mobileRoute", key) != nil {
		a.notice = i18n.T("connection_save_failed")
	}
}

func (a *app) draftsBusy() bool {
	if a.retiringDrafts != 0 {
		return true
	}
	for _, d := range a.drafts {
		if d.sending || d.attaching {
			return true
		}
	}
	return false
}

func (a *app) canDisconnect() bool {
	if a.draftsBusy() {
		a.notice = i18n.T("connection_finish_sending")
		return false
	}
	return true
}

func (a *app) disconnectDevice() {
	if !a.canDisconnect() {
		return
	}
	if a.demo != nil && a.demoReturn != nil {
		// Look up the original route in the trusted directory again. Demo
		// data is never copied to the live drafts or sent to the host.
		a.connect("", "", a.demoReturn)
		return
	}
	a.suspendDrafts()
	a.reset()
}

func (a *app) suspendDrafts() {
	key := wire.RouteKey(a.address)
	if key == "" || len(a.drafts) == 0 {
		return
	}
	if a.suspended == nil {
		a.suspended = make(map[string]map[string]*composer)
	}
	a.suspended[key] = a.drafts
}

func (a *app) restoreDrafts(key string) {
	if pending := a.suspended[key]; pending != nil {
		a.drafts = pending
		delete(a.suspended, key)
		// StartOutbox treats a saved edit as a cold start. Only a surviving
		// draft on this route can reclaim its original unsent slot.
		for name, d := range pending {
			if d.editing == 0 {
				continue
			}
			session, ok := strings.CutPrefix(name, "chat:")
			if !ok {
				continue
			}
			for _, p := range a.outbox.Messages(session) {
				if p.ID == d.editing && p.State == inbox.NotSent {
					a.outbox.Edit(p.ID)
					break
				}
			}
		}
	}
}

func (a *app) forgetDrafts(entry string) {
	for key := range a.suspended {
		if key == entry || strings.HasPrefix(key, entry+"/") {
			delete(a.suspended, key)
		}
	}
	if a.preferred == entry || strings.HasPrefix(a.preferred, entry+"/") {
		a.rememberRoute("")
	}
}

func (a *app) showDevices() {
	a.page, a.notice, a.connecting = devices, "", nil
	a.refreshPeers()
}

func directory(ctx context.Context, ctrl *wire.Controller) []wire.Object {
	read, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	peers, _ := ctrl.Peers(read)
	return peers
}

func (a *app) refreshPeers() {
	if a.discovering || a.removing || a.busy || a.controller == nil {
		return
	}
	host, ctrl := a.host, a.controller
	a.discovering = true
	go func() {
		found := directory(host, ctrl)
		a.post(host, func() {
			a.discovering = false
			if !a.removing {
				// The current local list remains authoritative during unpair.
				a.peers = wire.MergePeers(a.peers, a.peers, found)
			}
		})
	}()
}

// Keep the current observer alive until the new pairing succeeds.
func (a *app) pairAdditional(pin, origin string) {
	ctx, cancel := context.WithCancel(a.host)
	a.stopPair, a.page, a.busy = cancel, pairing, true
	ctrl := a.controller
	go func() {
		setup, done := context.WithTimeout(ctx, time.Minute)
		address, err := ctrl.Pair(setup, pin, origin)
		done()
		a.post(ctx, func() {
			cancel()
			a.stopPair, a.busy, a.pin = nil, false, ""
			if err != nil || !wire.Direct(address) {
				a.notice = i18n.T("connection_check_code")
				return
			}
			a.connect("", "", address)
		})
	}()
}

// Each connection owns its controller until its watch finishes. Never reopen
// the same profile while a previous controller is still releasing it.
func (a *app) connect(pin, origin string, address wire.Object) {
	if a.busy || a.removing {
		return
	}
	if !a.canDisconnect() {
		a.pin = ""
		return
	}
	if pin == wire.DemoPIN && origin == "" {
		a.suspendDrafts()
		a.startDemo()
		return
	}
	if pin != "" && !wire.ValidPIN(pin) {
		a.notice = i18n.T("connection_enter_six_digits")
		return
	}
	if a.path == "" {
		a.notice = i18n.T("connection_storage_unavailable")
		return
	}
	if a.controller != nil && pin != "" {
		a.pairAdditional(pin, origin)
		return
	}
	key := a.preferred
	if address != nil {
		key = wire.RouteKey(address)
		if key == "" {
			a.notice = i18n.T("connection_device_unavailable")
			return
		}
	}
	old := slices.Clone(a.peers)
	a.suspendDrafts()
	a.reset()
	ctx, cancel := context.WithCancel(context.Background())
	a.host, a.disconnect, a.busy, a.code = ctx, cancel, true, pin != "" && origin == ""
	if pin == "" {
		a.connecting = address
	}
	go func() {
		a.profile.Lock()
		defer a.profile.Unlock()
		if ctx.Err() != nil {
			return
		}
		setup, done := context.WithTimeout(ctx, time.Minute)
		defer done()
		ctrl, err := wire.Open(setup, a.path, product.Version)
		if err != nil {
			a.failure(ctx)
			return
		}
		defer ctrl.Close()
		if pin != "" {
			paired, err := ctrl.Pair(setup, pin, origin)
			if err != nil || !wire.Direct(paired) {
				a.failure(ctx)
				return
			}
			key = wire.RouteKey(paired)
		}
		saved, err := ctrl.Saved(setup)
		if err != nil {
			a.failure(ctx)
			return
		}
		peers := wire.MergePeers(saved, old, nil)
		selected := selectPeer(peers, key)
		if selected == nil && len(saved) != 0 {
			peers = wire.MergePeers(saved, old, directory(setup, ctrl))
			selected = selectPeer(peers, key)
		}
		if selected == nil {
			a.post(ctx, func() {
				a.peers, a.busy = peers, false
				if len(peers) > 0 {
					a.page = devices
					if key != "" {
						a.notice = i18n.T("connection_choose_another")
					}
				} else {
					a.rememberRoute("")
				}
			})
			return
		}
		conn, err := ctrl.Connect(setup, selected)
		if err != nil {
			a.failure(ctx)
			return
		}
		done()
		repo := openInbox(a.path, wire.RouteKey(selected), inboxKeychain{mygo.Secrets})
		defer repo.Close()
		repo.BindMedia(conn)
		cached := repo.Restore(ctx, conn)
		// Outbox callbacks can burst on a worker. Publish one UI update for
		// the latest queue state, never a repaint from the worker.
		wake := latest(a, ctx, func(struct{}) {})
		outbox := repo.StartOutbox(ctx, conn, func() { wake(struct{}{}) })
		defer outbox.Close()
		a.post(ctx, func() {
			a.repo, a.overview, a.outbox = repo, cached, outbox
			a.beginRecovery()
			a.peers = peers
			a.address, a.client, a.controller = selected, conn, ctrl
			a.syncBackground()
			a.connecting = nil
			a.page, a.busy, a.code = home, false, false
			a.rememberRoute(wire.RouteKey(selected))
			a.restoreDrafts(wire.RouteKey(selected))
		})
		publish := latest(a, ctx, a.applyOverview)
		err = repo.Watch(ctx, conn, func(o inbox.Overview) {
			outbox.Sync(o)
			publish(o)
		})
		if errors.Is(err, inbox.ErrAccessEnded) {
			a.post(ctx, func() {
				a.forgetDrafts(wire.EntryID(selected))
				a.reset()
				a.notice = i18n.T("connection_pair_again")
			})
		} else if ctx.Err() == nil {
			a.failure(ctx)
		}
	}()
}

func (a *app) failure(ctx context.Context) {
	a.post(ctx, func() {
		a.lost, a.overview.Connected = true, false
		a.finishFailure()
	})
}

// A disconnected observation normally stays alive and reconnects in the
// controller. On a terminal failure, drain in-flight UI receipts first. A
// draft with an uncertain request must still be resolvable after reconnect.
func (a *app) finishFailure() {
	if !a.lost || a.draftsBusy() {
		return
	}
	code, peer := a.code, a.connecting
	if peer == nil && a.client != nil {
		peer = a.address
	}
	a.suspendDrafts()
	a.reset()
	a.code, a.connecting = code, peer
	if code {
		a.notice = i18n.T("connection_new_code")
	} else {
		a.notice = i18n.T("connection_retry")
	}
}
