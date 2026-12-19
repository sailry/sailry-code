//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) readingControls(c *ui.Context, ch inbox.Chat, list ui.Element, rows int) {
	th := a.thread
	show, fresh, delay := a.readFrame(ch, rows, list.Bounds().H, c.Now())
	if delay > 0 {
		c.After(delay)
	}
	if !show {
		return
	}
	name := i18n.T("chat_jump_latest")
	if fresh {
		name = i18n.T("chat_new_messages")
	}
	t := c.Theme()
	button(ui.Box(c.Key("jump-latest")).Absolute().Right(12).Bottom(6).Height(44).MinWidth(44).Center(), name, th.scroll.ScrollToEnd).Children(func() {
		ui.Row(c).Height(36).PaddingX(10).Radius(18).Border(1, t.Border).Background(t.Surface).Gap(5).Center().Children(func() {
			icon(c, jumpLatestIcon, 16, t.Accent)
			if fresh {
				label(c, name, 14, t.Accent)
			}
		})
	})
}
