//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (a *app) pdfSheet(c *ui.Context, p *linkedDocument, close func()) bool {
	name, _, pdf := a.pdfInfo(p)
	if !pdf {
		return false
	}
	viewport.Drawer(c, name, .48, close, func() {
		viewport.DrawerHeader(c, name, "PDF", close)
		available := ui.NewMemo(func() bool {
			a.observe()
			a.refreshAttachment(p)
			_, ok, _ := a.pdfInfo(p)
			return ok
		})
		busy := ui.NewMemo(func() bool { a.observe(); return p.loading || p.saving || !available.Get() })
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), mediaCenter, s.Gap(8)).Children(func() {
			ui.DynamicOn(func() string {
				a.observe()
				switch {
				case p.loading:
					return "common_loading"
				case p.issue != nil:
					return "attachment_pdf_failed"
				case !available.Get():
					return "attachment_unavailable"
				}
				return ""
			}, func(status string) {
				switch status {
				case "common_loading":
					ui.Spinner().Style(s.Size(24)).Label(i18n.T("common_loading"))
				case "":
					icon(c, fileIcon, 36, s.Palette.Accent)
				case "attachment_pdf_failed":
					hint(c, i18n.T("attachment_pdf_failed"))
				default:
					hint(c, i18n.T("attachment_unavailable"))
				}
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Shrink(0)).Disabled(busy).Children(func() {
			primary(c, i18n.T("attachment_open_pdf"), a.action(func() {
				if !busy.Peek() {
					a.openPDF(p, name)
				}
			}))
		})
		a.readerSave(c, p, busy.Get, func() {
			if p.attachment != nil {
				a.saveMedia(p, nil)
			} else {
				a.saveDocument(p)
			}
		})
	})
	return true
}
