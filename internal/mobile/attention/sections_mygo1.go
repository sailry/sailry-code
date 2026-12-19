//go:build mygo1

package attention

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) reportSection(title, body string, mark *ui.SVG) {
	if strings.TrimSpace(body) == "" {
		return
	}
	panel(ui.Current(), func() { v.sectionRow(taskSection{title: title, body: body}, mark) })
}
func (v *View) sectionRow(part taskSection, mark *ui.SVG) {
	t := &s.Palette
	ui.Column().Style(s.Width(s.Fill), s.MinHeight(44), s.Gap(8)).Role(ui.RoleButton).Label(part.title).OnClick(func() {
		detail := part
		if detail.description != "" && detail.description != detail.body {
			detail.body = detail.description + "\n\n" + detail.body
		}
		v.reader = document.Reader{}
		v.section = &detail
		v.publish()
	}).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			if mark != nil {
				ink := t.Success
				if mark == errorIcon {
					ink = t.Danger
				}
				icon(mark, 18, ink)
			}
			ui.Text(part.title).Style(s.FontSize(16), flexWidth, singleLine, s.TextColor(t.Text))
			arrow()
		})
		if text := part.preview(); text != "" {
			ui.Text(text).Style(s.Width(s.Fill), s.FontSize(15), s.LineHeight(1.45), s.MaxLines(3), s.Ellipsis("…"), s.TextColor(t.TextMuted))
		}
	})
}
func (v *View) sectionDrawer(c *ui.Context, part *taskSection) {
	dismiss := func() { v.Back() }
	viewport.Drawer(c, part.title, .76, dismiss, func() {
		viewport.DrawerHeader(c, part.title, "", dismiss)
		v.reader.View(c, nil, document.Content{Format: document.Markdown, Text: part.body}, v.documentLinks())
	})
}
