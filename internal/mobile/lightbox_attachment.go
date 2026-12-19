package mobile

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// The thumbnail stays available while a bounded, higher resolution copy
// is decoded. Full previews belong to this reader, not the thread cache.
func (a *app) attachmentLightbox(c *ui.Context, p *linkedDocument, f inbox.Attachment, format document.Format, back func()) {
	online := a.canTransfer(f)
	n := wire.AttachmentSize(f.Item)
	var thumb *mediaAsset
	useThumbnail := strings.HasPrefix(f.MediaType(), "image/") && format != document.Vector
	if useThumbnail {
		thumb = a.mediaAsset(c.Now(), f, true)
	}
	var original []byte
	body, issue, loading := p.content, p.issue, p.loading
	if thumb != nil {
		original = thumb.data
		if body.Bitmap == nil && thumb.bitmap != nil {
			body.Bitmap = thumb.bitmap
		}
	}
	// A previously saved original may outlive its thumbnail. Offline, try
	// that original immediately instead of requiring zoom on an empty view.
	zoomedThumbnail := thumb != nil && thumb.bitmap != nil && p.box.zoom > 1
	wantOriginal := format == document.Movie || format == document.Vector || format == document.Image && (!useThumbnail || zoomedThumbnail || !online)
	if p.original != nil {
		original = p.original
	}
	local, _ := a.client.(*wire.Connection)
	canRead := online || local != nil && wire.AttachmentFingerprint(f.Item, f.Image) != ""
	if online && p.localMiss {
		p.issue, issue, p.localMiss = nil, nil, false
	}
	if wantOriginal && body.Format == document.Unknown && original == nil && canRead && !loading && issue == nil {
		if n > 0 && n <= format.Limit() {
			a.loadAttachmentVisual(p, f, format, n, online)
			loading = true
		} else {
			issue = document.ErrUnavailable
		}
	}
	if thumb != nil && thumb.loading || thumb == nil && !wantOriginal && online {
		loading = true
	}
	retry := func() {
		p.issue = nil
		if thumb != nil && thumb.failed {
			m := &a.thread.media
			m.recent = slices.DeleteFunc(m.recent, func(old *mediaAsset) bool { return old == thumb })
		}
	}
	a.lightboxView(c, p, attachmentName(f), body, loading, issue, back, retry, original == nil && !online, func() { a.saveMedia(p, original) })
}

func (a *app) canRetryThumbnail(p *linkedDocument) bool {
	if p.attachment == nil || !a.canTransfer(*p.attachment) {
		return false
	}
	f := *p.attachment
	return strings.HasPrefix(f.MediaType(), "image/") && document.Type(f.Name(), f.MediaType()) == document.Image
}

// A failed thumbnail never opts the reader into an original download. Check
// the live descriptor again on tap, since the connection can change mid-view.
func (a *app) canViewOriginal(p *linkedDocument) bool {
	if !a.canRetryThumbnail(p) || p.ctx.Err() != nil || p.loading || p.original != nil ||
		errors.Is(p.issue, wire.ErrFileChanged) || errors.Is(p.issue, document.ErrUnavailable) {
		return false
	}
	n := wire.AttachmentSize(p.attachment.Item)
	return n > 0 && n <= document.Image.Limit()
}

func (a *app) viewOriginal(p *linkedDocument) {
	if !a.canViewOriginal(p) {
		return
	}
	f := *p.attachment
	p.issue = nil
	a.loadAttachmentVisual(p, f, document.Image, wire.AttachmentSize(f.Item), true)
}

type visualBuffer struct {
	data  bytes.Buffer
	limit int64
}

func (b *visualBuffer) Write(data []byte) (int, error) {
	if int64(len(data)) > b.limit-int64(b.data.Len()) {
		return 0, document.ErrUnavailable
	}
	return b.data.Write(data)
}

func (a *app) loadAttachmentVisual(p *linkedDocument, f inbox.Attachment, kind document.Format, n int64, online bool) {
	client, session := a.client.(mediaClient), p.source.Session
	p.loading = true
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 30*time.Second)
		defer cancel()
		var body document.Content
		buf := visualBuffer{limit: n}
		var err error
		if online {
			err = client.Attachment(ctx, session, f.Item, f.Image, false, &buf)
		} else {
			err = client.(*wire.Connection).LocalAttachment(ctx, session, f.Item, f.Image, false, &buf)
		}
		if err == nil && int64(buf.data.Len()) != n {
			err = io.ErrUnexpectedEOF
		}
		if err == nil {
			err = ctx.Err()
		}
		var original []byte
		if err == nil {
			original = buf.data.Bytes()
			body, err = document.Visual(kind, original)
		}
		a.post(p.ctx, func() {
			p.content, p.loading, p.issue, p.localMiss = body, false, err, !online && original == nil
			p.original = original
		})
	}()
}
