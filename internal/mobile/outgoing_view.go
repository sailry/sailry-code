package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) deliveryControl(c *ui.Context, p inbox.Outgoing) {
	if p.State == inbox.Sent {
		return
	}
	t := &s.Palette
	ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Height(44), s.Shrink(0)).Children(func() {
		switch p.State {
		case inbox.NotSent:
			// Keep both recovery actions and the message visible on narrow screens.
			icon(c, infoIcon, 15, t.Danger).Role(ui.RoleStatus).Label(deliveryLabel(p.State))
		case inbox.VerifyOnHost:
			label(c, deliveryLabel(p.State), 14, t.Danger)
		case inbox.Sending, inbox.Checking, inbox.Unconfirmed, inbox.Editing:
			label(c, deliveryLabel(p.State), 14, t.TextMuted)
		}
		a.deliveryActions(p, func(title string, danger bool, disabled func() bool, tap func()) {
			ink := t.Accent
			if danger {
				ink = t.Danger
			}
			target := ui.Box().Style(s.Height(44), s.MinWidth(44), centerContent)
			if disabled != nil {
				target.Disabled(func() bool { a.observe(); return disabled() })
			}
			button(target, title, a.action(tap)).Children(func() { label(c, title, 14, ink) })
		})
	})
}
