package mobile

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func isPDF(name, mediaType string) bool {
	mime, _, _ := strings.Cut(mediaType, ";")
	return strings.EqualFold(strings.TrimSpace(mime), "application/pdf") || strings.EqualFold(filepath.Ext(name), ".pdf")
}

// PDF readers consume a complete file, not a WebView URL. Download only on
// explicit request, through the same authenticated transfer as Save a copy.
func (a *app) pdfSheet(c *ui.Context, p *linkedDocument, close func()) bool {
	d := p.source
	name, mime, size := publicationName(d), d.MediaType, d.Size
	available := a.client != nil && a.overview.Connected && d.Path != ""
	if f := p.attachment; f != nil {
		name, mime, size = attachmentName(*f), f.MediaType(), wire.AttachmentSize(f.Item)
		available = a.canTransfer(*f)
	}
	if d.ArtifactID != "" || !isPDF(name, mime) && !isPDF(d.Path, "") {
		return false
	}
	available = available && size >= 0 && size <= wire.MaxAttachmentBytes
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

func (a *app) openPDF(p *linkedDocument, name string) {
	if p.loading || p.saving || p.ctx.Err() != nil || a.reader != p {
		return
	}
	d, client := p.source, a.client
	write := func(ctx context.Context, w io.Writer) error {
		_, err := wire.DownloadPublished(ctx, client, d.Session, d.Worktree, d.Path, d.FileRevision, wire.MaxAttachmentBytes, w)
		return err
	}
	if p.attachment != nil {
		f := *p.attachment
		if !a.canTransfer(f) {
			return
		}
		write = func(ctx context.Context, w io.Writer) error {
			return client.(mediaClient).Attachment(ctx, d.Session, f.Item, f.Image, false, w)
		}
	}
	p.loading, p.issue = true, nil
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 3*time.Minute)
		defer cancel()
		cache, err := mygo.App.Path(mygo.PathCache)
		var file string
		if err == nil {
			file, err = stagePDF(ctx, cache, name, write)
		}
		if file != "" {
			// The native viewer reads asynchronously. Also expire cancelled handoffs.
			time.AfterFunc(30*time.Minute, func() { os.RemoveAll(filepath.Dir(file)) })
		}
		a.post(p.ctx, func() {
			p.loading = false
			if err == nil && a.reader == p && p.ctx.Err() == nil {
				err = mygo.Shell.OpenPath(file)
			}
			p.issue = err
		})
	}()
}

func stagePDF(ctx context.Context, cache, name string, write func(context.Context, io.Writer) error) (string, error) {
	base := filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if cache == "" || !filepath.IsLocal(base) || base == "." || strings.ContainsRune(base, 0) {
		return "", document.ErrUnavailable
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !strings.EqualFold(filepath.Ext(base), ".pdf") {
		base += ".pdf"
	}
	dir, err := os.MkdirTemp(cache, "sailry-pdf-*")
	if err != nil {
		return "", err
	}
	file, err := os.OpenFile(filepath.Join(dir, base), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		err = write(ctx, file)
		var header [5]byte
		if err == nil {
			if _, e := file.ReadAt(header[:], 0); e != nil || string(header[:]) != "%PDF-" {
				err = document.ErrUnavailable
			}
		}
		err = errors.Join(err, file.Close(), ctx.Err())
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return file.Name(), nil
}
