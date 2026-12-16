package mobile

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type backgroundMessaging struct {
	enabled, running, changing bool
}

func (a *app) backgroundSwitch(c *ui.Context) {
	if runtime.GOOS != "android" || a.demo != nil {
		return
	}
	line(c, 48)
	title := i18n.T("profile_background")
	on := a.background.enabled
	ui.SwitchBase(c, &on).Label(title).Disabled(a.background.changing).Height(52).AlignItems(ui.Center).PaddingX(16).Gap(12).OnChange(func() {
		if err := preferences.Set("backgroundMessaging", on); err != nil {
			a.notice = i18n.T("notifications_save_failed")
			return
		}
		a.background.enabled = on
		a.syncBackground()
	}).Children(func() {
		icon(c, screen, 21, c.Theme().Text)
		label(c, title, 16, c.Theme().Text).Grow(1).Basis(0)
		ui.Switch(c, &on).Size(44, 26).Radius(13).IgnoreInput(true).AccessHidden(true)
	})
}

// Start only while the user is in the app. A transient transport outage
// leaves the same client in charge of retrying, including while locked.
func (a *app) wantsBackground() bool {
	return a.background.enabled && a.controller != nil && a.demo == nil
}

func (a *app) syncBackground() {
	b := &a.background
	want := a.wantsBackground()
	if runtime.GOOS != "android" || b.changing || b.running == want || want && a.inactive {
		return
	}
	b.changing = true
	method := "stop"
	if want {
		method = "start"
	}
	args := map[string]string{"title": i18n.T("profile_background_active")}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := mygo.Native("sailryMessaging").Call(ctx, method, args, nil)
		a.win.Update(func() {
			b.changing = false
			if err == nil {
				b.running = want
			} else if a.wantsBackground() == want {
				b.enabled = b.running
				a.alerts.toast = i18n.T("profile_background_failed")
				if saveErr := preferences.Set("backgroundMessaging", b.enabled); saveErr != nil {
					a.notice = i18n.T("notifications_save_failed")
				}
				return
			}
			// A device switch or disconnect may have raced the platform call.
			a.syncBackground()
		})
	}()
}
