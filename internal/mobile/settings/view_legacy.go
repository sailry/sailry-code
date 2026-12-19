//go:build !mygo1

package settings

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewSignals struct{}

func (*View) publish() {}

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	var inputs form.Fields
	ui.Row(c).FillWidth().Height(56).Shrink(0).AlignItems(ui.Center).PaddingX(16).Gap(8).Children(func() {
		circle(c, i18n.T("common_back"), backIcon, false, v.back)
		viewport.PageTitle(c, v.title(), v.Recovering)
		switch v.page {
		case "models", "usage":
			circle(c, i18n.T("common_refresh"), refreshIcon, v.busy, func() {
				if v.page == "usage" {
					v.watchUsage()
				} else {
					v.load()
				}
			})
		case "model":
			if v.pending != nil {
				ui.Box(c).Width(44)
				break
			}
			ui.Box(c).Width(44).Center().Disabled(v.busy).Children(func() {
				button(c, i18n.T("common_save"), t.Accent, inputs.Guard(c, v.saveModel))
			})
		default:
			ui.Box(c).Width(44)
		}
	})
	if v.notice != "" {
		ui.Text(c, v.notice).FontSize(14).TextColor(t.Warning).Padding(8, 20)
	}
	if v.busy {
		ui.Text(c, i18n.T("resource_working")).TextColor(t.TextMuted).FontSize(14).Padding(10, 20)
	}
	if v.pending != nil {
		ui.Column(c).FillWidth().Padding(8, 16).Children(func() {
			if v.pending.request != "" {
				primary(c, i18n.T("common_check_result"), v.busy, v.checkChange)
			} else {
				primary(c, i18n.T("settings_refresh_channels"), v.busy, v.reloadChannels)
			}
		})
		return
	}
	ui.Column(c.Key(v.page)).FillWidth().Grow(1).Basis(0).MinHeight(0).Disabled(v.busy).Padding(6, 16, 8, 16).Gap(12).Children(func() {
		switch v.page {
		case "models":
			v.list(c)
		case "channel":
			v.channel(c)
		case "discover":
			v.discovery(c)
		case "usage":
			v.showUsage(c)
		case "connection", "model":
			viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Gap(14).Padding(4, 0, 12, 0).Children(func() {
					if v.page == "connection" {
						v.connectionForm(c, &inputs)
					} else {
						v.modelFields(c, &inputs)
					}
				})
			})
			if v.page == "connection" {
				primary(c, i18n.T("common_save"), v.busy, inputs.Guard(c, v.saveConnection))
			}
		}
	})
	if v.sheet != "" {
		v.drawSheet(c)
	}
}

func (v *View) drawSheet(c *ui.Context) {
	t := c.Theme()
	title, height := i18n.T("channel_protocol"), float32(.69)
	switch v.sheet {
	case "remove":
		_, h := c.Size()
		_, _, bottom, _ := c.SafeArea()
		// Reserve room for the prompt and both actions even on short phones.
		title, height = i18n.T("channel_remove"), max(float32(.28), (222+min(bottom, 64))/max(h, 1))
		if v.page == "model" {
			title = i18n.T("model_remove")
		}
	case "effort":
		title, height = i18n.T("model_default_reasoning"), .58
	}
	viewport.Drawer(c.Key(v.sheet), title, height, v.dismiss, func() {
		viewport.DrawerHeader(c, title, "", v.dismiss)
		if v.sheetNotice != "" {
			ui.Text(c, v.sheetNotice).FontSize(14).TextColor(t.Warning)
		}
		switch v.sheet {
		case "effort":
			v.effortFields(c)
		case "remove":
			v.confirmRemove(c)
		case "protocol":
			v.protocols(c)
		}
	})
}
