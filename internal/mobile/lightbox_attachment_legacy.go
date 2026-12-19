//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) attachmentLightbox(c *ui.Context, p *linkedDocument, f inbox.Attachment, format document.Format, back func()) {
	body, loading, issue, thumb, original, noSave := a.attachmentVisual(c.Now(), p, f, format)
	a.lightboxView(c, p, attachmentName(f), body, loading, issue, back, func() { a.retryThumbnail(p, thumb) }, noSave, func() { a.saveMedia(p, original) })
}
