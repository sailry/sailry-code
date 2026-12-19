package wire

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/sailry/sailry-harness/sdk/mobile"
	"lukechampine.com/blake3"
)

const (
	// AutoMediaBytes limits passive loads by original size, even for thumbnails.
	AutoMediaBytes     = 5 << 20
	MaxAttachmentBytes = 64 << 20
	chunkBytes         = 64 << 10
	draftTree          = "00000000-0000-0000-0000-000000000000"
)

var errMismatch = errors.New("transfer receipt does not match the requested file")

func sizeOf(spec Object) int64 {
	n, ok := Integer(spec["size"])
	if !ok {
		return -1
	}
	return n
}

// AttachmentSize returns -1 for unknown or invalid metadata. Zero is a
// valid file size and must not stand in for an unbounded download.
func AttachmentSize(item Object) int64 {
	size := sizeOf(mobile.ObjectAt(item, "spec"))
	if size < 0 || size > MaxAttachmentBytes {
		return -1
	}
	return size
}

func mediaType(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	kind, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
	if kind != "" {
		return kind
	}
	switch ext {
	case ".go", ".md", ".dart", ".ts", ".json", ".swift", ".rs", ".txt", ".py", ".js", ".log", ".yaml", ".kt", ".sql":
		return "text/plain"
	case ".heic":
		return "image/heic"
	}
	return "application/octet-stream"
}

func (c *Connection) transferCommand(ctx context.Context, kind string, data Object) (Object, error) {
	result, err := c.Command(ctx, Object{"kind": kind, "data": data})
	if err != nil {
		return nil, err
	}
	descriptor := mobile.ObjectAt(result, "data")
	if descriptor == nil {
		return nil, errMismatch
	}
	return descriptor, nil
}

// CancelTransfer releases an unused stream, including when its caller has
// already left the screen. Once opened, the bridge handle owns the stream.
func CancelTransfer(ctx context.Context, c Client, desc Object) {
	if stream := String(desc, "stream"); stream != "" {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, _ = c.Command(cleanup, Object{"kind": "cancel_file_transfer", "data": Object{"stream": stream}})
	}
}

// Upload stages a file on the selected host. Sending its reference is a
// separate operation. Never hold more than a transfer chunk while copying.
func (c *Connection) Upload(ctx context.Context, tree, path string) (Object, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	if !info.Mode().IsRegular() || info.Size() > MaxAttachmentBytes || len(name) > 1024 || strings.ContainsRune(name, '\\') || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return nil, errors.New("invalid attachment")
	}
	if tree == "" {
		tree = draftTree
	}
	hasher := blake3.New(32, nil)
	buf := make([]byte, chunkBytes)
	size, err := io.CopyBuffer(hasher, io.LimitReader(f, MaxAttachmentBytes+1), buf)
	if err != nil {
		return nil, err
	}
	if size != info.Size() {
		return nil, errMismatch
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	revision := hex.EncodeToString(hasher.Sum(nil))
	kind := mediaType(name)
	valid := func(spec Object) bool {
		return spec["worktree"] == tree && spec["name"] == name && spec["media_type"] == kind && sizeOf(spec) == size && spec["revision"] == revision
	}
	desc, err := c.transferCommand(ctx, "upload_attachment", Object{"worktree": tree, "name": name, "media_type": kind, "size": size, "revision": revision})
	if err != nil {
		return nil, err
	}
	if String(desc, "stream") == "" || !valid(mobile.ObjectAt(desc, "spec")) {
		CancelTransfer(ctx, c, desc)
		return nil, errMismatch
	}
	var h handle
	if err = c.bridge.Call(ctx, c.ID, "upload_attachment", Object{"upload": Encode(desc)}, &h); err != nil {
		CancelTransfer(ctx, c, desc)
		return nil, err
	}
	defer c.bridge.Call(context.Background(), h.ID, "close", nil, nil)
	for remaining := size; remaining > 0; {
		chunk := buf[:min(remaining, chunkBytes)]
		if _, err = io.ReadFull(f, chunk); err != nil {
			return nil, err
		}
		if err = c.bridge.Call(ctx, h.ID, "write", Object{"bytes": chunk}, nil); err != nil {
			return nil, err
		}
		remaining -= int64(len(chunk))
	}
	if err = c.bridge.Call(ctx, h.ID, "finish", nil, nil); err != nil {
		return nil, err
	}
	item, err := c.transferCommand(ctx, "finish_attachment_upload", Object{"worktree": tree, "stream": desc["stream"]})
	if err != nil {
		return nil, err
	}
	if String(item, "id") == "" || !valid(mobile.ObjectAt(item, "spec")) {
		return nil, errMismatch
	}
	return item, nil
}

// Discard releases only an explicitly removed staged reference. The host
// rejects attempts to discard a file already attached to a message.
func Discard(ctx context.Context, c Client, item Object) error {
	tree := String(mobile.ObjectAt(item, "spec"), "worktree")
	id := String(item, "id")
	if tree == "" || id == "" {
		return errMismatch
	}
	_, err := c.Command(ctx, Object{"kind": "discard_attachment", "data": Object{"worktree": tree, "attachment": id}})
	return err
}

// Download streams into a private destination. Only expose the result to
// the user after the stream closes and its size and revision match.
func (c *Connection) Download(ctx context.Context, desc Object, dst io.Writer) error {
	method, spec := "download_file", desc
	if attachment := mobile.ObjectAt(desc, "attachment"); attachment != nil {
		method, spec = "download_attachment", mobile.ObjectAt(attachment, "spec")
	}
	if thumb := mobile.ObjectAt(desc, "thumbnail"); thumb != nil {
		spec = thumb
	}
	remaining := sizeOf(spec)
	revision := String(spec, "revision")
	if String(desc, "stream") == "" || remaining < 0 || len(revision) != 64 || method == "download_attachment" && remaining > MaxAttachmentBytes {
		CancelTransfer(ctx, c, desc)
		return errMismatch
	}
	var h handle
	if err := c.bridge.Call(ctx, c.ID, method, Object{"download": Encode(desc)}, &h); err != nil {
		CancelTransfer(ctx, c, desc)
		return err
	}
	defer c.bridge.Call(context.Background(), h.ID, "close", nil, nil)
	hasher := blake3.New(32, nil)
	out := io.MultiWriter(dst, hasher)
	for {
		var buf []byte
		if err := c.bridge.Call(ctx, h.ID, "next", nil, &buf); err != nil {
			return err
		}
		if buf == nil {
			break
		}
		if len(buf) == 0 || len(buf) > chunkBytes || int64(len(buf)) > remaining {
			return errMismatch
		}
		if _, err := out.Write(buf); err != nil {
			return err
		}
		remaining -= int64(len(buf))
	}
	if remaining != 0 || revision != hex.EncodeToString(hasher.Sum(nil)) {
		return errMismatch
	}
	return nil
}

// Attachment validates that the returned stream belongs to the selected
// attachment. Generated images require their original session and row.
func (c *Connection) Attachment(ctx context.Context, session string, item, image Object, thumbnail bool, dst io.Writer) error {
	return c.cachedAttachment(ctx, session, item, image, thumbnail, dst)
}

func (c *Connection) attachment(ctx context.Context, session string, item, image Object, thumbnail bool, dst io.Writer) error {
	spec := mobile.ObjectAt(item, "spec")
	kind, data := "download_attachment", Object{"worktree": spec["worktree"], "attachment": item["id"]}
	if image != nil {
		kind, data = "download_image", Object{"session": session, "image": image}
	}
	if thumbnail {
		data["thumbnail_edge"] = 480
	}
	desc, err := c.transferCommand(ctx, kind, data)
	if err != nil {
		return err
	}
	other := mobile.ObjectAt(desc, "attachment")
	check := mobile.ObjectAt(other, "spec")
	if String(item, "id") == "" || item["id"] != other["id"] || spec["worktree"] != check["worktree"] || spec["revision"] != check["revision"] || sizeOf(spec) != sizeOf(check) {
		CancelTransfer(ctx, c, desc)
		return errMismatch
	}
	thumb := mobile.ObjectAt(desc, "thumbnail")
	// Older hosts can ignore thumbnail_edge and offer an original stream.
	// Never start that transfer until the user explicitly chooses Save.
	if thumbnail != (thumb != nil) || thumbnail && (sizeOf(thumb) <= 0 || sizeOf(thumb) > 2<<20) {
		CancelTransfer(ctx, c, desc)
		return errMismatch
	}
	return c.Download(ctx, desc, dst)
}
