//go:build mygo1

package mobile

import (
	"runtime"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func (a *app) backgroundSwitch(c *ui.Context) {
	if runtime.GOOS != "android" {
		return
	}
	ui.Show(func() bool { a.observe(); return a.demo == nil }, func() {
		line(c, 48)
		a.preferenceSwitch(c, i18n.T("profile_background"), screen, func() bool { return a.background.enabled },
			func() bool { return a.background.changing }, "", a.setBackground)
	})
}
