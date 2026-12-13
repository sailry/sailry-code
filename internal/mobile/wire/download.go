package wire

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
)

type downloader interface {
	Download(context.Context, Object, io.Writer) error
}

var (
	ErrFileChanged  = errors.New("file changed on host")
	ErrFileTooLarge = errors.New("file exceeds the transfer limit")
)

// FileDescriptor takes ownership of a stream. Every successful caller must
// either consume the stream or explicitly release it with CancelTransfer.
func FileDescriptor(ctx context.Context, c Client, tree, name string, limit int64) (Object, error) {
	if tree == "" || name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || limit <= 0 {
		return nil, errMismatch
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out, err := c.Command(ctx, Object{"kind": "download_file", "data": Object{"worktree": tree, "path": name}})
	if err != nil {
		return nil, err
	}
	desc, _ := out["data"].(Object)
	size, ok := Integer(desc["size"])
	if out["kind"] != "file_download" || String(desc, "stream") == "" || !ok || size < 0 || desc["path"] != name || desc["worktree"] != tree || desc["attachment"] != nil || desc["thumbnail"] != nil || len(String(desc, "revision")) != 64 || ctx.Err() != nil {
		CancelTransfer(ctx, c, desc)
		return nil, errMismatch
	}
	if size > min(limit, MaxAttachmentBytes) {
		CancelTransfer(ctx, c, desc)
		return nil, ErrFileTooLarge
	}
	return desc, nil
}

// DownloadFile binds project, path and optional captured revision before the
// first byte. Connection.Download verifies the final byte count and digest.
func DownloadFile(ctx context.Context, c Client, tree, name, revision string, limit int64, dst io.Writer) (Object, error) {
	d, ok := c.(downloader)
	if !ok {
		return nil, errors.New("file transfer unavailable")
	}
	desc, err := FileDescriptor(ctx, c, tree, name, limit)
	if err != nil {
		return nil, err
	}
	// Published files carry a source stamp. File editors carry a content
	// digest. Both identify the same download, whose body still needs hashing.
	if revision != "" && desc["revision"] != revision && desc["stamp"] != revision {
		CancelTransfer(ctx, c, desc)
		return nil, ErrFileChanged
	}
	if err := d.Download(ctx, desc, dst); err != nil {
		return nil, err
	}
	return desc, ctx.Err()
}
