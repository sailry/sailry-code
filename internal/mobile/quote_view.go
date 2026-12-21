package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func (a *app) quoteBar(c *ui.Context, q *messageQuote, height float32) {
	th, t := a.thread, &s.Palette
	ui.Row().Key("quote").Style(s.Width(s.Fill), s.Height(height), s.Shrink(0), s.Align(s.Center), s.Gap(9), s.PaddingLeft(12), s.Radius(14), s.Background(t.Surface)).Children(func() {
		ui.Box().Style(s.Size(3, 24), s.Radius(2), s.Shrink(0), s.Background(t.Accent))
		text := q.text
		if q.image != nil {
			text = attachmentName(*q.image)
			a.thumbnail(c, *q.image, func(b *ui.Bitmap) {
				if b == nil {
					icon(c, photoIcon, 24, t.TextMuted)
					return
				}
				ui.Image(b).Fit(ui.Cover).Style(s.Size(32), s.Radius(7), s.Shrink(0))
			})
		}
		label(c, previewLine(text), 14, t.TextMuted).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.MaxLines(1), s.Ellipsis("…"))
		remove := ui.Box().Style(s.Size(44), s.Shrink(0), centerContent).KeepFocus().Disabled(func() bool { a.observe(); return th.locked() })
		button(remove, i18n.T("message_remove_quote"), a.threadAction(th, func() {
			if th.quote == q && a.canQuote() {
				a.setQuote(nil)
			}
		})).Children(func() { icon(c, closeIcon, 18, t.TextMuted) })
	})
}
