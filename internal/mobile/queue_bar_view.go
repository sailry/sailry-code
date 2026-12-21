package mobile

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

const queueRowHeight = 52

func (a *app) queueDetails(c *ui.Context, queued []inbox.Message, pending []inbox.Outgoing) {
	row := func(key any, body func()) {
		line(c, 0)
		ui.Row().Key(key).Style(s.Height(queueRowHeight-1), s.Shrink(0), s.Gap(8), s.Align(s.Center)).Children(body)
	}
	for _, m := range queued {
		row(m.ID, func() {
			if len(m.Files) == 0 {
				queueLine(c, queuePreview(m))
			} else {
				a.queueFiles(c, m)
			}
			a.queueAction(c, m)
		})
	}
	for _, p := range pending {
		var key any = p.ID
		if p.Turn != "" {
			key = p.Turn
		}
		row(key, func() {
			queueLine(c, previewLine(p.Text))
			a.deliveryControl(c, p)
		})
	}
}

func queueLine(c *ui.Context, text string) {
	label(c, text, 15, s.Palette.Text).Style(s.Grow(1), s.Basis(0), s.Ellipsis("…"))
}

// The summary opens the attachment reader independently of queue management.
func (a *app) queueFiles(c *ui.Context, m inbox.Message) {
	name := previewLine(attachmentName(m.Files[0]))
	if n := len(m.Files); n > 1 {
		name += " +" + strconv.Itoa(n-1)
	}
	text := name
	if body := previewLine(m.Text); body != "" {
		text += "  " + body
	}
	th := a.thread
	open := func(f inbox.Attachment) func() {
		return a.threadAction(th, func() { a.openMedia(f, m.Turn, m.Worktree) })
	}
	target := ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(44), s.Align(s.Center)).KeepFocus().Role(ui.RoleButton).Label(i18n.With("attachment_preview_name", "file", name))
	if len(m.Files) == 1 {
		target.OnClick(open(m.Files[0]))
	} else {
		target.Menu(func(menu *ui.Menu) {
			for _, f := range m.Files {
				menu.Item(previewLine(attachmentName(f))).OnClick(open(f))
			}
		})
	}
	target.Children(func() { queueLine(c, text) })
}
