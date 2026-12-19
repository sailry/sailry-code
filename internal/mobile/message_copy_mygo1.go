//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (th *thread) messagePress(body ui.Element, text string) {
	th.pressSnapshot(body, func() string { return text })
}

func (th *thread) pressSnapshot(body ui.Element, text func() string) {
	body.OnLongPress(func() {
		a := th.scroll.owner
		if a != nil && a.thread == th && a.transcriptVisible() && body.Valid() && (th.ctx == nil || th.ctx.Err() == nil) {
			th.selectMessage(text())
			a.changed()
		}
	})
}

func (a *app) messageSheet(c *ui.Context) {
	th, t := a.thread, &s.Palette
	snapshot := th.messageText
	if snapshot == nil {
		return
	}
	current := func() bool { return a.thread == th && th.menu == "message" && th.messageText == snapshot }
	back := func() {
		if current() {
			a.back()
		}
	}
	title := i18n.T("chat_select_message")
	viewport.Drawer(c, title, .7, back, func() {
		viewport.DrawerHeader(c, title, "", back)
		// The read-only editor owns touch selection independently of the draft.
		body := ui.TextArea(ui.NewSignal(*snapshot)).ReadOnly(true).SetTextSelection(0, 0)
		body.Label(title).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(14), s.Radius(16), s.FontSize(16), s.LineHeight(1.5), s.Background(t.Surface), s.TextColor(t.Text), s.BorderWidth(0)).FocusRing(false).ScrollbarInsets(s.Pad(9, 3))
		selected := ui.NewSignal(false)
		ui.AfterFrame(func() {
			if current() && body.Valid() {
				start, end := body.TextSelection()
				selected.Set(start != end)
			}
		})
		ui.Show(func() bool { return !selected.Get() }, func() {
			ui.Text(i18n.T("chat_select_hint")).Style(s.FontSize(14), s.TextColor(t.TextMuted), s.AlignSelf(s.Center))
		})
		copyText := func(text string) {
			if !current() {
				return
			}
			viewport.CopyTextThen(c, th.ctx, text, func(notice string, copied bool) {
				if !current() {
					return
				}
				a.alerts.toast = notice
				if copied {
					th.leaveMenu()
				}
				a.changed()
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Shrink(0)).Children(func() {
			ui.Show(selected, func() {
				name := i18n.T("chat_copy_selection")
				button(ui.Box().Key("selection").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(52), s.Radius(16), s.Background(t.Surface), centerContent), name, func() {
					start, end := body.TextSelection()
					if start != end {
						runes := []rune(*snapshot)
						copyText(string(runes[min(start, end):max(start, end)]))
					}
				}).Children(func() { label(c, name, 16, t.Accent) })
			})
			ui.Box().Key("entire").Style(s.Grow(1), s.Basis(0), s.MinWidth(0)).Children(func() { primary(c, i18n.T("chat_copy_message"), func() { copyText(*snapshot) }) })
		})
	})
}
