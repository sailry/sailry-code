//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (a *app) queueDetails(c *ui.Context, queued []inbox.Message, pending []inbox.Outgoing) {
	viewport.Scroll(c).Key("messages").Style(s.PaddingX(12), s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() {
		row := func(key any, text string, control func()) {
			line(c, 0)
			ui.Row().Key(key).Style(s.MinHeight(63), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Text(text).Style(s.FontSize(15), s.TextColor(s.Palette.Text), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(2))
				control()
			})
		}
		for _, m := range queued {
			row(m.ID, queuePreview(m), func() { a.queueAction(c, m, false) })
			for _, f := range m.Files {
				a.attachmentView(c, f, &m)
			}
		}
		for _, p := range pending {
			var key any = p.ID
			if p.Turn != "" {
				key = p.Turn
			}
			row(key, p.Text, func() { a.deliveryControl(c, p, false) })
		}
	})
}
