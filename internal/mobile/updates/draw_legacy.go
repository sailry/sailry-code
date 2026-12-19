//go:build !mygo1

package updates

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewTheme = ui.Theme
type viewColor = ui.Color
type viewSignals struct{}

func (v *View) publish() {}

func detail(c *ui.Context, icon *ui.SVG, title, value string, tint ui.Color) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Icon(c, icon).Size(20, 20).TextColor(t.Text)
		ui.Text(c, title).MaxLines(2).MinWidth(0).Grow(1).Basis(0).FontSize(16).TextColor(t.Text)
		name := ui.Text(c, value).SingleLine().MaxWidthPercent(50).FontSize(14).TextColor(tint)
		if tint != t.TextMuted {
			name.Background(tint.Alpha(.1)).Padding(5, 9).Radius(10)
		}
	})
}

func (v *View) Draw(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(56).Shrink(0).AlignItems(ui.Center).PaddingX(16).Gap(8).Children(func() {
		ui.Box(c).Size(44, 44).Shrink(0).Center().Radius(22).Background(t.Surface).Role(ui.RoleButton).Label(i18n.T("common_back")).OnClick(v.exit).Children(func() {
			ui.Icon(c, backIcon).Size(21, 21).TextColor(t.Text)
		})
		viewport.PageTitle(c, i18n.T("profile_version_and_updates"), v.Recovering)
		ui.Box(c).Width(44)
	})
	viewport.Scroll(c).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(12, 16, 24, 16).Gap(14).Children(func() {
			ui.Column(c).FillWidth().AlignItems(ui.Center).PaddingY(30).Gap(11).Children(func() {
				if v.Mark != nil {
					ui.Box(c).Size(56, 56).Radius(18).Center().Background(t.Surface).Shadow(0, 5, 20, -3, t.Text.Alpha(.1)).Children(func() {
						ui.Image(c, v.Mark).Size(46, 46)
					})
				}
				ui.Text(c, "Sailry").FontSize(22).TextColor(t.Text)
				ui.Text(c, v.app.versionLabel()).FontSize(15).TextColor(t.TextMuted)
			})
			ui.Column(c).FillWidth().Radius(21).PaddingX(16).Background(t.Surface).Children(func() {
				detail(c, phoneIcon, i18n.T("update_current_version"), v.app.version, t.TextMuted)
				ui.Box(c).FillWidth().Height(1).Background(t.Border)
				status, tone := v.result(t)
				detail(c, checkIcon, i18n.T("update_check_result"), status, tone)
			})
			if v.failed {
				ui.Text(c, v.failureMessage()).FontSize(14).TextColor(t.TextMuted).PaddingX(6)
			} else if v.tag != "" && v.state != current {
				v.releaseInfo(c)
			}
			if v.stop != nil || v.installing {
				return
			}
			title := v.checkTitle()
			ui.Row(c).FillWidth().Height(48).Center().Radius(17).Background(t.Surface).Role(ui.RoleButton).Label(title).Disabled(v.checking).OnClick(v.check).Children(func() {
				ui.Text(c, title).FontSize(16).TextColor(t.Text)
			})
		})
	})
}

func (v *View) releaseInfo(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).FillWidth().Radius(21).Padding(16).Gap(12).Background(t.Surface).Children(func() {
		value, note := v.releaseText(v.app)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, i18n.T("update_latest_stable_release")).FontSize(16).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).SingleLine()
			ui.Text(c, value).FontSize(14).TextColor(t.TextMuted).MaxWidthPercent(55).SingleLine()
		})
		if note != "" {
			ui.Text(c, note).FontSize(14).LineHeight(1.5).TextColor(t.TextMuted)
		}
		if v.app.os == "android" {
			if v.state == available {
				v.downloadControls(c)
			}
			return
		}
		title := i18n.T("update_view_releases_on_github")
		ui.Row(c).FillWidth().Height(44).Center().Radius(14).Background(t.Accent.Alpha(.1)).Role(ui.RoleButton).Label(title).OnClick(v.visit).Children(func() { ui.Text(c, title).FontSize(15).TextColor(t.Accent) })
		if v.browserError {
			ui.Text(c, i18n.T("update_browser_failed")).FontSize(14).TextColor(t.Warning)
		}
	})
}

func (v *View) downloadControls(c *ui.Context) {
	t := c.Theme()
	if !v.ready {
		viewport.Segments(c, []string{i18n.T("update_direct"), i18n.T("update_mirror")}, v.source, v.stop != nil, v.chooseSource)
	}
	if v.stop != nil {
		percent := v.progress.percent(v.apk.Size)
		ui.Box(c).FillWidth().Height(6).Radius(3).Background(t.SurfaceHover).Children(func() { ui.Box(c).Height(6).WidthPercent(float32(percent)).Radius(3).Background(t.Accent) })
		ui.Text(c, v.progress.label(v.apk.Size)).FontSize(14).TextColor(t.TextMuted)
		if v.progress.fallback {
			ui.Text(c, i18n.T("update_fallback")).FontSize(14).TextColor(t.TextMuted)
		}
	}
	if v.message != "" {
		ui.Text(c, v.message.Text()).FontSize(14).TextColor(t.Warning)
	}
	title, action := v.mode().action(v)
	ui.Row(c).FillWidth().Height(46).Center().Radius(14).Background(t.Accent.Alpha(.1)).Role(ui.RoleButton).Label(title).Disabled(v.installing).OnClick(action).Children(func() { ui.Text(c, title).FontSize(16).TextColor(t.Accent) })
}
