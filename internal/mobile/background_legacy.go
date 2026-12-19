//go:build !mygo1

package mobile

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func (a *app) backgroundSwitch(c *ui.Context) {
	if runtime.GOOS != "android" || a.demo != nil {
		return
	}
	line(c, 48)
	title := i18n.T("profile_background")
	on := a.background.enabled
	ui.SwitchBase(c, &on).Label(title).Disabled(a.background.changing).Height(52).AlignItems(ui.Center).PaddingX(16).Gap(12).OnChange(func() {
		a.setBackground(on)
	}).Children(func() {
		icon(c, screen, 21, c.Theme().Text)
		label(c, title, 16, c.Theme().Text).Grow(1).Basis(0)
		ui.Switch(c, &on).Size(44, 26).Radius(13).IgnoreInput(true).AccessHidden(true)
	})
}
