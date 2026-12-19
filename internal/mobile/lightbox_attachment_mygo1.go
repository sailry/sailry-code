//go:build mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) attachmentLightbox(c *ui.Context, p *linkedDocument, f inbox.Attachment, format document.Format, back func()) {
	// The transfer policy follows zoom and connectivity, not the lifetime of
	// any picture element. Retry and Save always use the latest verified bytes.
	var thumb *mediaAsset
	var original []byte
	p.box.preview = func() visualPreview {
		if a.reader != p || a.thread == nil || p.ctx.Err() != nil {
			return visualPreview{}
		}
		a.refreshAttachment(p)
		body, loading, issue, current, data, noSave := a.attachmentVisual(c.Now(), p, *p.attachment, format)
		thumb, original = current, data
		return visualPreview{body, loading, issue, noSave}
	}
	a.lightboxView(c, p, attachmentName(f), p.content, p.loading, p.issue, back, func() { a.retryThumbnail(p, thumb) }, !a.canTransfer(f), func() { a.saveMedia(p, original) })
}
