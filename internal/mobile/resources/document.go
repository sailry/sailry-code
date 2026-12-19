package resources

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Keep long lines such as minified JSON within the virtual list's visible
// work. The original text is kept intact for editing and saving.
func displayLines(s string) []string {
	chunks, _ := document.SplitSource(s)
	return chunks
}

func (v *View) markupFile() bool {
	return v.file != nil && v.file["binary"] != true && document.Type(v.path, "").IsMarkup()
}

func (v *View) markupPreview() bool {
	return v.markupFile() && v.file["truncated"] != true && int64(len(v.draft)) <= document.Type(v.path, "").Limit()
}

func (v *View) prepareSource(line int64) {
	v.chunks, v.source.number = document.SplitSource(v.draft)
	v.source.prepare(v.path, v.chunks)
	if v.source.locate(line) {
		v.content.ScrollTo(v.source.hitStart, centerLine)
	}
}

func (v *View) readMode() { v.readAt(0) }

func (v *View) readAt(line int64) {
	v.documentRevision++
	v.editing = false
	v.content = listState{}
	v.chunks = nil
	v.source = sourceRows{}
	v.reader = document.Reader{}
	if v.file["binary"] == true {
		return
	}
	format := document.Type(v.path, "")
	v.vector = nil
	// Search results refer to source lines, not rendered Markdown, HTML or SVG.
	if line <= 0 && format == document.Vector && v.file["truncated"] != true && int64(len(v.draft)) <= format.Limit() {
		if pic, err := ui.ParseSVG([]byte(v.draft)); err == nil {
			v.vector = pic
			return
		}
	}
	preview := v.markupPreview()
	v.reader.ShowSource = line > 0 && preview
	if line > 0 || !preview {
		v.prepareSource(line)
	}
}

func (v *View) canEdit() bool {
	return v.diff == nil && v.file != nil && v.file["binary"] != true && (v.editable() || v.sample != nil && v.client == nil)
}

func (v *View) canTrash() bool {
	if v.diff != nil || v.pending != nil || v.busy || v.dirty() || v.file == nil || v.path == "" {
		return false
	}
	if v.client == nil {
		return v.sample != nil
	}
	return len(wire.String(v.file, "revision")) == 64 &&
		(v.editable() || v.file["binary"] == true)
}

// Unlike trash_entry, trash_file verifies both content and file identity on
// the host. Obtain a current stamp without downloading the file a second time.
func (v *View) trash() {
	if !v.canTrash() || v.ask != nil {
		return
	}
	name, rev := v.path, v.file["revision"]
	if v.client == nil {
		v.confirmTrash(name, func() {
			if !v.canTrash() || v.path != name {
				return
			}
			v.sample["trash/"+v.samplePath(name)] = true
			v.leaveFile()
			v.directory(v.folder, nil)
		})
		return
	}
	v.request(false, "file_download", func() (object, error) {
		desc, err := v.descriptor(name)
		if err != nil {
			return nil, err
		}
		wire.CancelTransfer(v.ctx, v.client, desc)
		return object{"kind": "file_download", "data": desc}, nil
	}, func(desc object) {
		stamp := wire.String(desc, "stamp")
		if !v.canTrash() || v.path != name || v.file["revision"] != rev || desc["revision"] != rev || len(stamp) != 64 || v.file["stamp"] != nil && v.file["stamp"] != stamp {
			v.issue = i18n.T("file_changed_before_trash")
			return
		}
		v.confirmTrash(name, func() {
			if !v.canTrash() || v.path != name || v.file["revision"] != rev {
				return
			}
			v.fileCall("trash_file", object{"path": name, "expected_revision": rev, "expected_stamp": stamp}, func(out object) {
				if out["path"] != name {
					v.issue = i18n.T("file_check_computer")
					return
				}
				v.leaveFile()
				v.listing = nil
				v.resetSearch()
				v.directory(v.folder, nil)
			})
		})
	})
}

func (v *View) confirmTrash(name string, apply func()) {
	if !v.busy && v.ask == nil {
		v.ask = &confirmation{
			title:       i18n.T("file_move_to_trash"),
			detail:      name,
			file:        true,
			destructive: i18n.T("file_move_to_trash"),
			apply:       apply,
		}
	}
}
