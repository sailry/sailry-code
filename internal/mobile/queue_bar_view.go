package mobile

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

const queueRowHeight = 52

func (a *app) queueDetails(c *ui.Context, view func() *statusView) {
	row := func(body func()) {
		line(c, 0)
		ui.Row().Style(s.Height(queueRowHeight-1), s.Shrink(0), s.Gap(8), s.Align(s.Center)).Children(body)
	}
	ui.For(func() []inbox.Message { return view().queued }, func(m inbox.Message) string { return m.ID }, func(m inbox.Message) {
		row(func() {
			if len(m.Files) == 0 {
				queueLine(c, queuePreview(m))
			} else {
				a.queueFiles(c, m)
			}
			a.queueAction(c, m)
		})
	})
	ui.For(func() []inbox.Outgoing { return view().pending }, func(p inbox.Outgoing) any {
		if p.Turn != "" {
			return p.Turn
		}
		return p.ID
	}, func(p inbox.Outgoing) {
		row(func() {
			queueLine(c, previewLine(p.Text))
			a.deliveryControl(c, p)
		})
	})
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
