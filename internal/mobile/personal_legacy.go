//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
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
		on := a.notificationsOn()
		ui.SwitchBase(c, &on).Label(title).Disabled(a.alerts.requesting).Height(height).AlignItems(ui.Center).PaddingX(16).Gap(12).OnChange(func() {
			a.setNotifications(on)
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

func (a *app) archivedView(c *ui.Context) {
	t := c.Theme()
	names := a.archiveNames()
	chats := a.overview.Archived
	viewport.CardList(c, nil, len(chats)).MarginBottom(10).ItemKey(func(i int) any { return chats[i].ID }).Rows(func(item ui.ListRow) {
		c, i := item.Context, item.Index
		ch := chats[i]
		viewport.CardRow(c, i == 0, i+1 == len(chats)).Children(func() {
			if i > 0 {
				line(c, 16)
			}
			title, owner := archiveLabels(ch, names)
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
