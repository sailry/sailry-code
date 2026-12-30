package mobile

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-code/internal/product"
)

func (a *app) notificationsOn() bool {
	if a.demo != nil {
		muted, _ := a.sample["settings.muted"].(bool)
		return !muted
	}
	return a.alerts.enabled
}

func (a *app) setNotifications(on bool) {
	if a.demo != nil {
		a.sample["settings.muted"] = !on
		return
	}
	a.toggleNotifications()
}

func (a *app) archiveNames() map[string]string {
	names := map[string]string{}
	for _, b := range a.overview.Bots {
		names[b.ID] = b.Name
	}
	for _, p := range a.overview.Projects {
		names[wire.String(p, "id")] = wire.String(p, "name")
	}
	return names
}

func archiveLabels(ch inbox.Chat, names map[string]string) (title, owner string) {
	title = ch.Title
	if title == "" {
		title = i18n.T("chat_conversation")
	}
	owner = names[ch.BotID]
	if owner == "" {
		owner = names[ch.ProjectID]
	}
	if owner == "" || owner == title {
		owner = previewLine(ch.Preview)
	}
	return title, owner
}

func (a *app) sampleArchive() {
	for i, item := range []struct{ id, bot, project, title, question, reply string }{
		{"archive-login", "role:b", "", i18n.T("demo_archived_sign_in"), i18n.T("demo_archived_sign_in_question"), i18n.T("demo_archived_sign_in_reply")},
		{"archive-checks", "role:d", "", i18n.T("demo_archived_tests"), i18n.T("demo_archived_tests_question"), i18n.T("demo_archived_tests_reply")},
		{"archive-docs", "", "atlas", i18n.T("demo_archived_docs"), i18n.T("demo_archived_docs_question"), i18n.T("demo_archived_docs_reply")},
	} {
		a.overview.Archived = append(a.overview.Archived, inbox.Chat{
			ID: item.id, BotID: item.bot, BotHistory: item.bot != "", ProjectID: item.project, Title: item.title, Preview: item.reply, Updated: time.Now().AddDate(0, 0, -i-3),
		})
		a.demo[item.id] = []inbox.Message{
			{ID: "question", Turn: item.id, User: true, Text: item.question},
			{ID: "answer", Turn: item.id, Text: item.reply},
		}
	}
}

// Never delay offline semantics for sending, permissions or read receipts.
// Only the visual warning waits for a route probe to finish.
const recoveryWindow = 10 * time.Second

func (a *app) beginRecovery() {
	if !a.overview.Connected && a.demo == nil {
		a.retryUntil = time.Now().Add(recoveryWindow)
	}
}

func (a *app) recovering() bool {
	a.observe()
	return a.demo == nil && !a.overview.Connected && !a.retryUntil.IsZero()
}

func (a *app) showOffline() bool {
	return a.demo == nil && !a.overview.Connected && !a.recovering()
}

func (a *app) resume() {
	if a.inactive && a.controller != nil {
		a.beginRecovery()
	}
	a.inactive = false
	a.syncBackground()
	if a.alerts.askOnConnect {
		a.onNotices(a.overview)
	}
	if a.alerts.enabled && a.controller != nil {
		mygo.ClearNotifications()
	}
	a.acknowledgeRead()
	a.reconnect()
}

func (a *app) networkChanged(network mygo.NetworkStatus) {
	if !network.Online {
		a.recheckNetwork = false
		return
	}
	if !a.inactive || a.background.running {
		a.reconnect()
	}
}

func (a *app) checkPendingNetwork() {
	if !a.recheckNetwork {
		return
	}
	a.recheckNetwork = false
	if !a.inactive || a.background.running {
		a.reconnect()
	}
}

func (a *app) reconnect() {
	// Setup, a probe or the last draft receipt can still belong to the
	// previous network. Coalesce handovers and foreground returns until
	// this owner can probe again or retry its saved route.
	if a.refreshing || a.lost || a.controller == nil && a.busy {
		a.recheckNetwork = true
		return
	}
	if a.controller == nil {
		// A setup or watch failure releases the controller. Reopen the same
		// saved route, never replay a pairing code or leave another screen.
		if a.retrySaved && a.page == pairing && !a.code && !a.busy && !a.inactive && a.demo == nil {
			a.connect("", "", a.connecting)
		}
		return
	}
	a.refreshing = true
	ctrl, host := a.controller, a.host
	go func() {
		ctx, cancel := context.WithTimeout(host, recoveryWindow)
		defer cancel()
		// NetworkChanged asks every active route to retry, retaining the
		// same chat observer, prepared request identities and local drafts.
		_ = ctrl.NetworkChanged(ctx)
		a.post(host, func() {
			a.refreshing = false
			a.checkPendingNetwork()
			if !a.refreshing && a.page == devices {
				a.refreshPeers()
			}
		})
	}()
}

func (a *app) forgetDevice() {
	if a.device == nil || a.removing || a.demo != nil {
		return
	}
	device := a.device
	if !wire.Direct(device) {
		return
	}
	// Removing the active host closes its watchers. Cancel our view first
	// so the expected closure is not mistaken for a link failure.
	if wire.EntryID(device) == wire.EntryID(a.address) {
		if !a.canDisconnect() {
			return
		}
		a.suspendDrafts()
		a.reset()
	}
	if a.host == nil {
		a.host, a.disconnect = context.WithCancel(context.Background())
	}
	a.page, a.removing, a.notice = devices, true, ""
	host, ctrl := a.host, a.controller
	go func() {
		ctx, cancel := context.WithTimeout(host, 30*time.Second)
		defer cancel()
		if ctrl == nil {
			a.profile.Lock()
			defer a.profile.Unlock()
			var err error
			ctrl, err = wire.Open(ctx, a.path, product.Version)
			if err != nil {
				a.post(host, func() { a.deviceResult(device, err) })
				return
			}
			defer ctrl.Close()
		}
		err := ctrl.Forget(ctx, device)
		var cleanup error
		if err == nil {
			cleanup = forgetInbox(a.path, wire.EntryID(device), inboxKeychain{mygo.Secrets})
		}
		a.post(host, func() {
			a.deviceResult(device, err)
			if cleanup != nil {
				a.notice = i18n.T("device_cleanup_failed")
			}
		})
	}()
}

func (a *app) deviceResult(device wire.Object, err error) {
	a.removing, a.device = false, nil
	if err != nil {
		a.notice = i18n.T("device_unpair_failed")
		return
	}
	entry := wire.EntryID(device)
	a.forgetDrafts(entry)
	a.peers = slices.DeleteFunc(a.peers, func(p wire.Object) bool { return wire.EntryID(p) == entry })
	if len(a.peers) == 0 {
		a.reset()
	}
}

func (a *app) restore(ch inbox.Chat) {
	if ch.ContactHistory() || a.restoring != "" || ch.ID == "" {
		return
	}
	if a.demo != nil {
		a.overview.Archived = slices.DeleteFunc(a.overview.Archived, func(v inbox.Chat) bool { return v.ID == ch.ID })
		a.overview.Chats = append([]inbox.Chat{ch}, a.overview.Chats...)
		return
	}
	a.restoring, a.notice = ch.ID, ""
	client, host := a.client, a.host
	go func() {
		ctx, cancel := context.WithTimeout(host, 20*time.Second)
		defer cancel()
		_, err := client.Command(ctx, wire.Object{"kind": "set_session_archived", "data": wire.Object{"session": ch.ID, "expected_revision": ch.Revision(), "archived": false}})
		var unknown *wire.CommandError
		if errors.As(err, &unknown) && !unknown.Released && unknown.Fault.Code == "outcome_unknown" {
			if resolver, ok := client.(interface {
				Resolve(context.Context, string) (wire.Object, error)
			}); ok {
				check, stop := context.WithTimeout(host, 10*time.Second)
				defer stop()
				_, err = resolver.Resolve(check, unknown.Request)
			}
		}
		a.post(host, func() {
			a.restoring = ""
			if err != nil && a.page == archived {
				a.notice = i18n.T("archive_restore_unconfirmed")
			}
		})
	}()
}
