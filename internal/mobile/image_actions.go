package mobile

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// A public (offline) descriptor must never start a host transfer. Use the
// same original-only cache lookup as the lightbox, even for a stale live row.
type localImageClient struct{ *wire.Connection }

func (c localImageClient) Attachment(ctx context.Context, session string, item, generated wire.Object, thumb bool, dst io.Writer) error {
	return c.LocalAttachment(ctx, session, item, generated, thumb, dst)
}

// originalImage is for operations that need the complete, encoded original.
// Saving and sharing instead stream to a file, including larger attachments.
func originalImage(ctx context.Context, client mediaClient, session string, file inbox.Attachment) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	n := wire.AttachmentSize(file.Item)
	if !strings.HasPrefix(file.MediaType(), "image/") || n <= 0 || n > document.Image.Limit() {
		return nil, document.ErrUnavailable
	}
	if sample, _ := file.Item["sample"].(*mediaAsset); sample != nil && int64(len(sample.data)) == n {
		return sample.data, nil
	}
	if client == nil {
		return nil, document.ErrUnavailable
	}
	if conn, ok := client.(*wire.Connection); ok && attachmentRevision(file) == "" {
		client = localImageClient{conn}
	}
	buf := visualBuffer{limit: n}
	buf.data.Grow(int(n))
	if err := client.Attachment(ctx, session, file.Item, file.Image, false, &buf); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if int64(buf.data.Len()) != n {
		return nil, io.ErrUnexpectedEOF
	}
	return buf.data.Bytes(), nil
}

// WriteImage accepts only PNG and decodes it again before handing it to the
// OS. Bound both the decoded dimensions and the encoded clipboard payload.
func clipboardPNG(data []byte) ([]byte, error) {
	const maxPixels = 8 << 20
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > maxPixels/cfg.Height || int64(len(data)) > document.Image.Limit() {
		return nil, document.ErrUnavailable
	}
	if format == "png" {
		return data, nil
	}
	pic, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	buf := visualBuffer{limit: document.Image.Limit()}
	if err := png.Encode(&buf, pic); err != nil {
		return nil, err
	}
	return buf.data.Bytes(), nil
}

// Share returns when the sheet opens, before the receiver has read the file.
// Move the completed export into its own private directory under the system
// cache, retaining the original extension for Android's MIME lookup.
func shareImage(path, name string, share func(mygo.ShareOptions) error) (string, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return "", document.ErrUnavailable
	}
	dir, err := os.MkdirTemp(filepath.Dir(path), "sailry-image-share-*")
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, name)
	cleanup := func() {
		os.Remove(file)
		os.Remove(dir)
	}
	if err = os.Rename(path, file); err == nil {
		err = share(mygo.ShareOptions{Files: []string{file}})
	}
	if err != nil {
		cleanup()
		return "", err
	}
	time.AfterFunc(time.Hour, cleanup)
	return file, nil
}

type imageExport uint8

const (
	imageSave imageExport = iota
	imageCopy
	imageShare
)

func (op imageExport) run(ctx context.Context, client mediaClient, session string, file inbox.Attachment) (string, error) {
	if wire.AttachmentSize(file.Item) <= 0 || !strings.HasPrefix(file.MediaType(), "image/") {
		return "", document.ErrUnavailable
	}
	var data []byte
	if op == imageCopy || file.Item["sample"] != nil {
		var err error
		data, err = originalImage(ctx, client, session, file)
		if err != nil {
			return "", err
		}
	}
	switch op {
	case imageCopy:
		payload, err := clipboardPNG(data)
		if err != nil {
			return "", err
		}
		if err = ctx.Err(); err != nil {
			return "", err
		}
		return "", mygo.Clipboard.WriteImage(payload)
	case imageShare:
		return saveAttachment(ctx, client, session, file, data, func(path, name string) (string, error) {
			return shareImage(path, name, mygo.Share)
		})
	default:
		return saveAttachment(ctx, client, session, file, data, mygo.Dialog.SaveCopy)
	}
}

func (a *app) exportImage(file inbox.Attachment, op imageExport) {
	th := a.thread
	if th.media.exporting {
		return
	}
	client, _ := a.client.(mediaClient)
	if !a.canTransfer(file) {
		client = nil
		if conn, ok := a.client.(*wire.Connection); ok {
			client = localImageClient{conn}
		}
	}
	th.media.exporting = true
	session := th.chat.ID
	go func() {
		ctx, cancel := context.WithTimeout(th.ctx, 3*time.Minute)
		defer cancel()
		target, err := op.run(ctx, client, session, file)
		a.post(th.ctx, func() {
			th.media.exporting = false
			if a.thread != th || a.page != chat {
				return
			}
			switch {
			case err != nil && op == imageShare:
				a.alerts.toast = i18n.T("image_share_failed")
			case err != nil && op == imageCopy:
				a.alerts.toast = i18n.T("common_copy_failed")
			case err != nil:
				a.alerts.toast = i18n.T("image_unavailable")
			case op == imageCopy:
				a.alerts.toast = i18n.T("common_copied")
			case op == imageSave && target != "":
				a.alerts.toast = i18n.T("attachment_saved")
			}
		})
	}()
}
