//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) deliveryControl(c *ui.Context, p inbox.Outgoing, compact bool) {
	t := &s.Palette
	ui.Row().Style(s.Align(s.Center), s.Gap(6), s.MinHeight(44)).Children(func() {
		color := t.TextMuted
		if p.State == inbox.NotSent || p.State == inbox.VerifyOnHost {
			color = t.Danger
			icon(c, infoIcon, 15, color)
		} else if p.State == inbox.Waiting {
			icon(c, clockIcon, 15, color)
		}
		if !compact || p.State == inbox.Sending || p.State == inbox.Checking || p.State == inbox.Sent {
			label(c, deliveryLabel(p.State), 14, color)
		}
		a.deliveryActions(p, compact, func(title string, danger bool, disabled func() bool, tap func()) {
			ink := t.Accent
			if danger {
				ink = t.Danger
			}
			target := ui.Box().Style(s.Height(44), centerContent)
			if p.State != inbox.Unconfirmed && p.State != inbox.VerifyOnHost {
				target.Style(s.MinWidth(44))
			}
			if disabled != nil {
				target.Disabled(func() bool { a.observe(); return disabled() })
			}
			button(target, title, a.action(tap)).Children(func() { label(c, title, 14, ink) })
		})
	})
}
