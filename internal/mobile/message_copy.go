package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Hold a snapshot, not a list index: older messages can arrive or a reply can
// keep streaming while the user adjusts the selection.
func (th *thread) messagePress(body ui.Element, text string) {
	if body.LongPressed() {
		th.selectMessage(text)
	}
}

func (th *thread) selectMessage(text string) {
	if th.menu == "" && th.statusPanel == "" {
		th.messageText, th.menu = &text, "message"
	}
}

func (a *app) messageSheet(c *ui.Context) {
	th, t := a.thread, c.Theme()
	snapshot := th.messageText
	title := i18n.T("chat_select_message")
	viewport.Drawer(c.Key("message-copy"), title, .7, a.back, func() {
		viewport.DrawerHeader(c, title, "", a.back)
		// MyGo provides touch selection handles on text inputs, not on a
		// selectable Markdown container. Never bind this field to the draft.
		body := ui.TextArea(c.Key(snapshot), snapshot).ReadOnly(true).Label(title).
			FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(14).Radius(16).FontSize(16).LineHeight(1.5).
			Background(t.Surface).TextColor(t.Text).FocusRing(false).Border(0, t.Surface).ScrollbarInsets(9, 3)
		first := ui.Local(body, "open", func() bool { return true })
		if *first {
			*first = false
			body.SetTextSelection(0, 0)
		}
		start, end := body.TextSelection()
		if start == end {
			ui.Text(c, i18n.T("chat_select_hint")).FontSize(14).TextColor(t.TextMuted).AlignSelf(ui.Center)
		}
		copyText := func(text string) {
			viewport.CopyTextThen(c, th.ctx, text, func(notice string, copied bool) {
				// A delayed clipboard result must not dismiss another drawer.
				if th.menu == "message" && th.messageText == snapshot {
					a.alerts.toast = notice
					if copied {
						th.leaveMenu()
					}
				}
			})
		}
		ui.Row(c).FillWidth().Gap(10).Shrink(0).Children(func() {
			if start != end {
				name := i18n.T("chat_copy_selection")
				button(ui.Box(c.Key("selection")).Grow(1).Basis(0).MinWidth(0).Height(52).Radius(16).Background(t.Surface).Center(), name, func() {
					// TextSelection returns rune offsets, not UTF-8 byte offsets.
					runes := []rune(*snapshot)
					copyText(string(runes[min(start, end):max(start, end)]))
				}).Children(func() { label(c, name, 16, t.Accent) })
			}
			ui.Box(c.Key("entire")).Grow(1).Basis(0).MinWidth(0).Children(func() {
				primary(c, i18n.T("chat_copy_message"), func() { copyText(*snapshot) })
			})
		})
	})
}
