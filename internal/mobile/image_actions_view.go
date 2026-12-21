package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

// A drawn context menu stays at the press point on phones, where a native
// menu could otherwise take over the screen as an action sheet.
func (a *app) imageActions(file inbox.Attachment) func(*ui.Menu) {
	th := a.thread
	return func(m *ui.Menu) {
		m.Item(i18n.T("message_quote")).Disabled(!a.canQuote()).OnClick(a.threadAction(th, func() {
			if a.canQuote() {
				a.quoteImage(th.liveAttachment(file))
			}
		}))
		item := func(title string, op imageExport) {
			m.Item(title).Disabled(th.media.exporting).OnClick(a.threadAction(th, func() {
				a.exportImage(th.liveAttachment(file), op)
			}))
		}
		item(i18n.T("image_save_original"), imageSave)
		item(i18n.T("image_copy"), imageCopy)
		item(i18n.T("image_share"), imageShare)
	}
}
