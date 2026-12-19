package mobile

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type backgroundMessaging struct {
	enabled, running, changing bool
}

func (a *app) setBackground(on bool) {
	if err := preferences.Set("backgroundMessaging", on); err != nil {
		a.notice = i18n.T("notifications_save_failed")
		return
	}
	a.background.enabled = on
	a.syncBackground()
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
		a.post(context.Background(), func() {
			b.changing = false
			if err == nil {
				b.running = want
			} else if a.wantsBackground() == want {
				// Android may reject a start if the activity just lost focus.
				// Preserve the preference and retry when the app resumes.
				a.alerts.toast = i18n.T("profile_background_failed")
				return
			}
			// A device switch or disconnect may have raced the platform call.
			a.syncBackground()
		})
	}()
}
