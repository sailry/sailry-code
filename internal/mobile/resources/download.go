package resources

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) descriptor(name string) (object, error) {
	return wire.FileDescriptor(v.ctx, v.client, v.tree, name, wire.MaxAttachmentBytes)
}

func (v *View) download(name, revision string, dst io.Writer) (object, error) {
	return wire.DownloadFile(v.ctx, v.client, v.tree, name, revision, wire.MaxAttachmentBytes, dst)
}

func (v *View) export(share bool) {
	if v.busy || v.pending != nil || v.client == nil && v.sample == nil || v.dirty() || v.path == "" {
		return
	}
	name, rev := v.path, wire.String(v.file, "revision")
	var content string
	if v.client == nil {
		content = v.draft
	}
	v.busy = true
	v.issue = ""
	go func() {
		err := v.exportCopy(name, rev, content, share)
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.busy = false
			if err != nil {
				v.issue = i18n.T("file_export_failed")
			}
		})
	}()
}

const canShare = runtime.GOOS == "ios" || runtime.GOOS == "android"

func (v *View) exportCopy(name, rev, content string, share bool) error {
	write := func(dst io.Writer) error {
		if v.client == nil {
			_, err := io.WriteString(dst, content)
			return err
		}
		_, err := v.download(name, rev, dst)
		return err
	}
	if !share || !canShare {
		_, err := document.SaveCopy(v.ctx, name, write, mygo.Dialog.SaveCopy)
		return err
	}
	cache, err := mygo.App.Path(mygo.PathCache)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(cache, "sailry-export-*")
	if err != nil {
		return err
	}
	clean := true
	defer func() {
		if clean {
			os.RemoveAll(dir)
		}
	}()
	base := path.Base(name)
	if !filepath.IsLocal(base) || base == "." {
		return errors.New("invalid filename")
	}
	file, err := os.OpenFile(filepath.Join(dir, base), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = errors.Join(write(file), file.Close(), v.ctx.Err()); err != nil {
		return err
	}
	// The share picker reads the named file asynchronously. Retain only
	// the private directory, never the page or connection.
	if err = mygo.Shell.OpenPath(file.Name()); err != nil {
		return err
	}
	clean = false
	time.AfterFunc(10*time.Minute, func() { os.RemoveAll(dir) })
	return nil
}

func (v *View) openBinary(name string) bool {
	format := document.Type(name, "")
	if v.OpenPreview != nil && (format == document.Image || format == document.Vector || strings.EqualFold(path.Ext(name), ".pdf")) {
		v.OpenPreview(document.Source{Worktree: v.tree, Path: name, Name: path.Base(name)})
		return true
	}
	if format != document.Image {
		switch strings.ToLower(path.Ext(name)) {
		case ".pdf", ".zip", ".mp4", ".webm", ".mp3", ".wav", ".gz", ".7z", ".heic", ".mov", ".docx", ".xlsx", ".pptx":
			v.preview, v.vector = nil, nil
			v.file, v.path, v.draft = object{"binary": true}, name, ""
			return true
		default:
			return false
		}
	}
	v.busy = true
	v.issue = ""
	source := document.Source{Worktree: v.tree, Path: name}
	go func() {
		body, err := document.Read(v.ctx, v.client, source)
		if v.ctx.Err() != nil {
			return
		}
		v.post(func() {
			if v.ctx.Err() != nil {
				return
			}
			v.busy = false
			v.file, v.path, v.draft = object{"binary": true}, name, ""
			v.preview, v.vector = body.Bitmap, nil
			if err != nil {
				v.issue = i18n.T("attachment_preview_failed")
			}
			if body.FileRevision != "" {
				v.file["revision"], v.file["size"] = body.FileRevision, body.FileSize
				if body.FileStamp != "" {
					v.file["stamp"] = body.FileStamp
				}
			}
		})
	}()
	return true
}
