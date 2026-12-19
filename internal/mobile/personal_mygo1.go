//go:build mygo1

package mobile

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/product"
)

func (a *app) preferencesView(c *ui.Context) {
	height := s.Height(52)
	card(c, func() {
		row(c, i18n.T("home_my_devices"), "", screen, a.action(a.showDevices)).Style(height)
		line(c, 48)
		row(c, i18n.T("pair_connect_device"), "", scan, a.action(a.showPairing)).Style(height)
		line(c, 48)
		names := themeNames()
		ui.DynamicOn(func() string { a.observe(); return names[a.mode] }, func(name string) {
			row(c, i18n.T("home_appearance"), name, appearance, a.action(func() { a.page = themes })).Style(height)
		})
	})
	card(c, func() {
		row(c, i18n.T("profile_models"), "", modelsIcon, a.action(func() { a.push("models", nil) })).Style(height)
		line(c, 48)
		row(c, i18n.T("profile_usage"), "", usageIcon, a.action(func() { a.push("usage", nil) })).Style(height)
	})
	card(c, func() {
		a.preferenceSwitch(c, i18n.T("profile_session_notifications"), bellIcon, a.notificationsOn,
			func() bool { return a.alerts.requesting }, i18n.T("profile_requesting"), a.setNotifications)
		a.backgroundSwitch(c)
		line(c, 48)
		row(c, i18n.T("home_archived_chats"), "", archiveIcon, a.action(func() { a.page = archived })).Style(height)
		line(c, 48)
		row(c, i18n.T("profile_version_and_updates"), product.Version, infoIcon, a.action(func() { a.push("updates", nil) })).Style(height)
	})
	ui.DynamicOn(func() bool { a.observe(); return a.demo != nil && a.demoReturn != nil }, func(returning bool) {
		title := i18n.T("device_disconnect")
		if returning {
			title = i18n.T("profile_return_to_previous_device")
		}
		button(ui.Row().Style(s.Width(s.Fill), s.Height(48), homeCenter, s.Background(s.Palette.Surface), s.Radius(18)), title, a.action(a.askDisconnect)).Children(func() {
			label(c, title, 15, s.Palette.Accent)
		})
	})
}

func (a *app) preferenceSwitch(c *ui.Context, title string, glyph *ui.SVG, enabled, pending func() bool, status string, change func(bool)) {
	t := &s.Palette
	on := ui.NewSignal(enabled())
	ui.Watch(func() bool { a.observe(); return enabled() }, func(value, _ bool) { on.Set(value) })
	busy := ui.NewMemo(func() bool { a.observe(); return pending() })
	ui.SwitchBase(on).Label(title).Disabled(busy.Get).Style(s.Height(52), s.Align(s.Center), s.PaddingX(16), s.Gap(12)).OnChange(a.action(func() {
		change(on.Peek())
		// A denied permission or failed preference write leaves the prior value.
		on.Set(enabled())
	})).Children(func() {
		icon(c, glyph, 21, t.Text)
		label(c, title, 16, t.Text).Style(s.Grow(1), s.Basis(0))
		if status != "" {
			ui.Show(busy.Get, func() { label(c, status, 14, t.TextMuted) })
		}
		ui.Switch(on, "").Style(s.Size(44, 26), s.Radius(13)).IgnoreInput(true).AccessHidden(true)
	})
}

func (a *app) archivedView(c *ui.Context) {
	t := &s.Palette
	// Keep the virtual list and unchanged rows. Commands use the latest chat
	// revision, not the snapshot at the time the row was first mounted.
	type item struct {
		id, title, owner, bot, project string
		group, readOnly, first, last   bool
	}
	items := ui.NewMemoFunc(func() []item {
		a.observe()
		names := a.archiveNames()
		chats := a.overview.Archived
		rows := make([]item, len(chats))
		for i, ch := range chats {
			title, owner := archiveLabels(ch, names)
			rows[i] = item{ch.ID, title, owner, ch.BotID, ch.ProjectID, ch.Group, ch.ReadOnly, i == 0, i+1 == len(chats)}
		}
		return rows
	}, slices.Equal[[]item])
	restoring := ui.NewMemo(func() string { a.observe(); return a.restoring })
	list := ui.List(items, func(v item) string { return v.id }, func(v item, r ui.ListRow) {
		viewport.CardRow(c, v.first, v.last).Children(func() {
			if !v.first {
				line(c, 16)
			}
			ui.Row().Key(v.id).Style(s.Width(s.Fill), s.PaddingX(15), s.Height(70), s.Gap(10), s.Align(s.Center)).Children(func() {
				a.chatAvatar(c, inbox.Chat{BotID: v.bot, ProjectID: v.project, Group: v.group}, 38)
				ui.Column().Style(homeFlex, s.Gap(4)).Children(func() {
					label(c, v.title, 16, t.Text)
					if v.owner != "" {
						label(c, v.owner, 14, t.TextMuted)
					}
				})
				action := ui.NewMemo(func() string {
					if v.readOnly {
						return i18n.T("archive_view")
					}
					if restoring.Get() == v.id {
						return i18n.T("archive_restoring")
					}
					return i18n.T("archive_restore")
				})
				run := a.action(func() {
					chats, i := a.overview.Archived, r.Index()
					if i < 0 || i >= len(chats) || chats[i].ID != v.id {
						return
					}
					if chats[i].ReadOnly {
						a.openThread(chats[i])
					} else {
						a.restore(chats[i])
					}
				})
				e := ui.Box().Style(s.MinWidth(48), s.Height(44), homeCenter).Disabled(func() bool { return restoring.Get() != "" })
				button(e, action.Peek()+" "+v.title, run).Label(func() string { return action.Get() + " " + v.title }).Children(func() {
					ui.Text(action.Get).Style(s.FontSize(15), s.TextColor(t.Accent), s.SingleLine(true), s.MinWidth(0))
				})
			})
		})
	}).KeepOffset(true)
	viewport.Fade(c, list.Element, nil, 0).Style(s.Size(s.Fill), s.MinHeight(0), s.ClipInset(s.Inset{Radius: 22}), s.MarginBottom(10))
}
