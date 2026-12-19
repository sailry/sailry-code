//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (a *app) pdfSheet(c *ui.Context, p *linkedDocument, close func()) bool {
	name, available, pdf := a.pdfInfo(p)
	if !pdf {
		return false
	}
	viewport.Drawer(c, name, .48, close, func() {
		viewport.DrawerHeader(c, name, "PDF", close)
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Center().Gap(8).Children(func() {
			if p.loading {
				ui.Spinner(c).Size(24, 24).Label(i18n.T("common_loading"))
				return
			}
			if p.issue != nil {
				hint(c, i18n.T("attachment_pdf_failed"))
			} else if !available {
				hint(c, i18n.T("attachment_unavailable"))
			} else {
				icon(c, fileIcon, 36, c.Theme().Accent)
			}
		})
		busy := p.loading || p.saving || !available
		ui.Box(c).FillWidth().Shrink(0).Disabled(busy).Children(func() {
			primary(c, i18n.T("attachment_open_pdf"), func() {
				if !busy {
					a.openPDF(p, name)
				}
			})
		})
		p.saveState.button(c, busy, func() {
			if p.attachment != nil {
				a.saveMedia(p, nil)
			} else {
				a.saveDocument(p)
			}
		})
	})
	return true
}
