package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Navigation replaces just the body and header action. Notices, pending work,
// protocol options and sheets must not replace mounted form editors.
type route struct {
	page    string
	pending *pendingChange
}
type viewSignals struct {
	route                                        *ui.Signal[route]
	busy, customEndpoint                         *ui.Signal[bool]
	notice, sheet, sheetNotice, protocol, effort *ui.Signal[string]
	providers                                    *ui.Signal[int]
	report                                       *ui.Signal[*usageDisplay]
}

func (v *View) publish() {
	if b := v.signals; b != nil {
		b.route.Set(route{v.page, v.pending})
		b.busy.Set(v.busy)
		b.notice.Set(v.notice)
		b.sheet.Set(v.sheet)
		b.sheetNotice.Set(v.sheetNotice)
		b.protocol.Set(v.edit.api)
		b.customEndpoint.Set(v.edit.customEndpoint)
		b.effort.Set(wireEffort(v.model.draft))
	}
}

func (v *View) apply(fn func()) func() { return func() { fn(); v.publish() } }
func (v *View) showSheet(name string)  { v.sheet = name; v.publish() }

func (v *View) Draw(c *ui.Context) {
	if v.signals == nil {
		v.signals = &viewSignals{
			route: ui.NewSignal(route{v.page, v.pending}),
			busy:  ui.NewSignal(v.busy), notice: ui.NewSignal(v.notice),
			sheet: ui.NewSignal(v.sheet), sheetNotice: ui.NewSignal(v.sheetNotice),
			protocol: ui.NewSignal(v.edit.api), customEndpoint: ui.NewSignal(v.edit.customEndpoint),
			effort:    ui.NewSignal(wireEffort(v.model.draft)),
			providers: ui.NewSignal(0), report: ui.NewSignalFunc(v.usage.snapshot(), sameUsage),
		}
	}
	b := v.signals
	var inputs form.Fields
	ui.Row().Style(s.Width(s.Fill), s.Height(56), s.Shrink(0), s.Align(s.Center), s.PaddingX(16), s.Gap(8)).Children(func() {
		circle(i18n.T("common_back"), backIcon, v.back)
		ui.DynamicOn(b.route.Get, func(r route) {
			viewport.PageTitle(c, v.title(), v.Recovering)
			switch {
			case r.page == "models" || r.page == "usage":
				refresh := v.load
				if r.page == "usage" {
					refresh = v.watchUsage
				}
				circle(i18n.T("common_refresh"), refreshIcon, refresh).Disabled(b.busy)
			case r.page == "model" && r.pending == nil:
				button(c, i18n.T("common_save"), inputs.Guard(c, v.apply(v.saveModel))).Disabled(b.busy)
			default:
				ui.Box().Style(s.Width(44))
			}
		})
	})
	ui.Show(func() bool { return b.notice.Get() != "" }, func() { ui.Text(b.notice.Get).Style(s.FontSize(14), s.TextColor(s.Palette.Warning), s.Padding(8, 20)) })
	ui.Show(b.busy, func() {
		ui.Text(i18n.T("resource_working")).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(14), s.Padding(10, 20))
	})
	ui.DynamicOn(b.route.Get, func(r route) {
		if r.pending != nil {
			ui.Column().Style(s.Width(s.Fill), s.Padding(8, 16)).Children(func() {
				if r.pending.request != "" {
					primary(c, i18n.T("common_check_result"), b.busy.Get, v.checkChange)
				} else {
					primary(c, i18n.T("settings_refresh_channels"), b.busy.Get, v.reloadChannels)
				}
			})
			return
		}
		ui.Column().Style(fillBody, s.Padding(6, 16, 8, 16), s.Gap(12)).Disabled(b.busy).Children(func() {
			switch r.page {
			case "models":
				scroll := ui.NewScrollState()
				ui.DynamicOn(func() int { b.providers.Get(); return len(v.providers) }, func(n int) { v.list(c, scroll, n) })
			case "channel":
				v.channel(c)
			case "discover":
				v.discovery(c)
			case "usage":
				v.showUsage(c)
			case "connection", "model":
				viewport.Scroll(c).Style(fillBody).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(14), s.Padding(4, 0, 12, 0)).Children(func() {
						if r.page == "connection" {
							v.connectionForm(c, &inputs)
						} else {
							v.modelFields(c, &inputs)
						}
					})
				})
				if r.page == "connection" {
					primary(c, i18n.T("common_save"), b.busy.Get, inputs.Guard(c, v.apply(v.saveConnection)))
				}
			}
		})
	})
	// Only the removal prompt follows changes to its minimum height. The
	// effort editor stays mounted when the keyboard changes the safe area.
	ui.Dynamic(func() {
		if name := b.sheet.Get(); name != "" {
			v.drawSheet(c, name)
		}
	})
}

func (v *View) drawSheet(c *ui.Context, name string) {
	title, height := i18n.T("channel_protocol"), float32(.69)
	switch name {
	case "remove":
		h, bottom := c.Size().Get().Height, c.SafeArea().Get().Bottom
		title, height = i18n.T("channel_remove"), max(float32(.28), (222+min(bottom, 64))/max(h, 1))
		if v.page == "model" {
			title = i18n.T("model_remove")
		}
	case "effort":
		title, height = i18n.T("model_default_reasoning"), .58
	}
	dismiss := v.apply(v.dismiss)
	viewport.Drawer(c, title, height, dismiss, func() {
		viewport.DrawerHeader(c, title, "", dismiss)
		notice := v.signals.sheetNotice
		ui.Show(func() bool { return notice.Get() != "" }, func() { ui.Text(notice.Get).Style(s.FontSize(14), s.TextColor(s.Palette.Warning)) })
		switch name {
		case "effort":
			v.effortFields(c)
		case "remove":
			v.confirmRemove(c)
		case "protocol":
			v.protocols(c)
		}
	})
}
