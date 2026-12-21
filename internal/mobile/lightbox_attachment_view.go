package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) attachmentLightbox(c *ui.Context, p *linkedDocument, f inbox.Attachment, format document.Format, back func()) {
	// The transfer policy follows zoom and connectivity, not the lifetime of
	// any picture element. Retry and Save always use the latest verified bytes.
	thumb, _ := a.cachedMedia(f, a.canTransfer(f))
	original := p.original
	body := p.content
	if thumb != nil {
		if body.Bitmap == nil {
			body.Bitmap = thumb.bitmap
		}
		if original == nil {
			original = thumb.data
		}
	}
	preview := ui.NewSignalFunc(visualPreview{body: body, loading: true, noSave: original == nil && !a.canTransfer(f)}, nil)
	a.watchMedia(c, p, func() {
		if a.reader != p || a.thread == nil || p.ctx.Err() != nil {
			return
		}
		body, loading, issue, current, data, noSave := a.attachmentVisual(c.Now(), p, *p.attachment, format)
		thumb, original = current, data
		preview.Set(visualPreview{body, loading, issue, noSave})
	})
	a.lightboxView(c, p, attachmentName(f), preview.Get, back, func() { a.retryThumbnail(p, thumb) }, func() { a.saveMedia(p, original) })
}
