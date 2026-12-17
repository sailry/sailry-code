package mobile

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-code/internal/product"
)

func (a *app) preferencesView(c *ui.Context) {
	const height = 52
	t := c.Theme()
	card(c, func() {
		row(c, i18n.T("home_my_devices"), "", screen, a.showDevices).Height(height)
		line(c, 48)
		row(c, i18n.T("pair_connect_device"), "", scan, a.showPairing).Height(height)
		line(c, 48)
		row(c, i18n.T("home_appearance"), themeNames()[a.mode], appearance, func() { a.page = themes }).Height(height)
	})
	card(c, func() {
		row(c, i18n.T("profile_models"), "", modelsIcon, func() { a.push("models", nil) }).Height(height)
		line(c, 48)
		row(c, i18n.T("profile_usage"), "", usageIcon, func() { a.push("usage", nil) }).Height(height)
	})
	card(c, func() {
		title := i18n.T("profile_session_notifications")
		on := a.alerts.enabled
		if a.demo != nil {
			muted, _ := a.sample["settings.muted"].(bool)
			on = !muted
		}
		ui.SwitchBase(c, &on).Label(title).Disabled(a.alerts.requesting).Height(height).AlignItems(ui.Center).PaddingX(16).Gap(12).OnChange(func() {
			if a.demo != nil {
				a.sample["settings.muted"] = !on
				return
			}
			a.toggleNotifications()
		}).Children(func() {
			icon(c, bellIcon, 21, t.Text)
			label(c, title, 16, t.Text).Grow(1).Basis(0)
			if a.alerts.requesting {
				label(c, i18n.T("profile_requesting"), 14, t.TextMuted)
			}
			ui.Switch(c, &on).Size(44, 26).Radius(13).IgnoreInput(true).AccessHidden(true)
		})
		a.backgroundSwitch(c)
		line(c, 48)
		row(c, i18n.T("home_archived_chats"), "", archiveIcon, func() { a.page = archived }).Height(height)
		line(c, 48)
		row(c, i18n.T("profile_version_and_updates"), product.Version, infoIcon, func() { a.push("updates", nil) }).Height(height)
	})
	title := i18n.T("device_disconnect")
	if a.demo != nil && a.demoReturn != nil {
		title = i18n.T("profile_return_to_previous_device")
	}
	button(ui.Row(c).FillWidth().Height(48).Center().Background(t.Surface).Radius(18), title, a.askDisconnect).Children(func() { label(c, title, 15, t.Accent) })
}

func (a *app) sampleArchive() {
	for i, item := range []struct{ id, bot, project, title, question, reply string }{
		{"archive-login", "role:b", "", i18n.T("demo_archived_sign_in"), i18n.T("demo_archived_sign_in_question"), i18n.T("demo_archived_sign_in_reply")},
		{"archive-checks", "role:d", "", i18n.T("demo_archived_tests"), i18n.T("demo_archived_tests_question"), i18n.T("demo_archived_tests_reply")},
		{"archive-docs", "", "atlas", i18n.T("demo_archived_docs"), i18n.T("demo_archived_docs_question"), i18n.T("demo_archived_docs_reply")},
	} {
		a.overview.Archived = append(a.overview.Archived, inbox.Chat{
			ID: item.id, BotID: item.bot, ReadOnly: item.bot != "", ProjectID: item.project, Title: item.title, Preview: item.reply, Updated: time.Now().AddDate(0, 0, -i-3),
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

// Switching from Wi-Fi to cellular does not necessarily suspend the app.
// If a probe still uses the old network, check the new route once it returns.
func (a *app) networkChanged(network mygo.NetworkStatus) {
	if !network.Online || (a.inactive && !a.background.running) || a.controller == nil {
		return
	}
	if a.refreshing {
		a.recheckNetwork = true
		return
	}
	a.reconnect()
}

func (a *app) reconnect() {
	if a.controller == nil || a.refreshing {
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
			if a.recheckNetwork {
				a.recheckNetwork = false
				if !a.inactive || a.background.running {
					a.reconnect()
					return
				}
			}
			if a.page == devices {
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
			cleanup = forgetInbox(a.path, wire.EntryID(device), mygo.Secrets)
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

func (a *app) archivedView(c *ui.Context) {
	t := c.Theme()
	names := map[string]string{}
	for _, b := range a.overview.Bots {
		names[b.ID] = b.Name
	}
	for _, p := range a.overview.Projects {
		names[wire.String(p, "id")] = wire.String(p, "name")
	}
	chats := a.overview.Archived
	viewport.CardList(c, nil, len(chats)).MarginBottom(10).ItemKey(func(i int) any { return chats[i].ID }).Rows(func(item ui.ListRow) {
		c, i := item.Context, item.Index
		ch := chats[i]
		viewport.CardRow(c, i == 0, i+1 == len(chats)).Children(func() {
			if i > 0 {
				line(c, 16)
			}
			title := ch.Title
			if title == "" {
				title = i18n.T("chat_conversation")
			}
			owner := names[ch.BotID]
			if owner == "" {
				owner = names[ch.ProjectID]
			}
			if owner == "" || owner == title {
				owner = previewLine(ch.Preview)
			}
			ui.Row(c.Key(ch.ID)).FillWidth().PaddingX(15).Height(70).Gap(10).AlignItems(ui.Center).Children(func() {
				a.chatAvatar(c, ch, 38)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
					label(c, title, 16, t.Text)
					if owner != "" {
						label(c, owner, 14, t.TextMuted)
					}
				})
				action := i18n.T("archive_restore")
				run := func() { a.restore(ch) }
				if ch.ReadOnly {
					action = i18n.T("archive_view")
					run = func() { a.openThread(ch) }
				} else if a.restoring == ch.ID {
					action = i18n.T("archive_restoring")
				}
				button(ui.Box(c).MinWidth(48).Height(44).Center().Disabled(a.restoring != ""), action+" "+title, run).Children(func() {
					label(c, action, 15, t.Accent)
				})
			})
		})
	})
}

func (a *app) restore(ch inbox.Chat) {
	if ch.ReadOnly || a.restoring != "" || ch.ID == "" {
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
