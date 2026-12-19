package resources

import (
	"path"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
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
		v.content.ScrollTo(v.source.hitStart, ui.Center)
	}
}

func (v *View) readMode() { v.readAt(0) }

func (v *View) readAt(line int64) {
	v.editing = false
	v.content = ui.ListState{}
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

func (v *View) documentTitle(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Grow(1).Basis(0).MinWidth(0).Center().Gap(6).Children(func() {
		text(c, v.detailTitle(), 17, t.Text).Shrink(1).Ellipsis("…")
		if v.file["truncated"] == true {
			badge(c, i18n.T("diff_partial"), t.TextMuted)
		} else if !v.canEdit() && v.file["binary"] != true {
			badge(c, i18n.T("file_read_only"), t.TextMuted)
		}
	})
}

func (v *View) documentAction(c *ui.Context, inputs *form.Fields) {
	if !v.editing && !v.dirty() && v.markupPreview() && v.draft != "" {
		v.reader.Toggle(c)
	}
	switch {
	case v.editing:
		link(c, i18n.T("common_save"), c.Theme().Accent, !v.dirty() || !v.canEdit() || v.busy, inputs.Guard(c, v.save))
	case v.diff != nil && v.file["binary"] != true:
		circleButton(c, copyIcon, i18n.T("common_copy"), v.busy, func() { v.copyText(c, v.draft) })
	case v.client != nil || v.sample != nil:
		circleButton(c, moreIcon, i18n.T("common_more"), v.busy, func() { v.menu = "file" })
	default:
		ui.Box(c).Width(44)
	}
}

func (v *View) document(c *ui.Context, inputs *form.Fields) {
	// Keep the scroll view flush with the card. Only its content is
	// inset, so the indicator never sits between the text and the gutter.
	if v.file["binary"] == true && v.preview == nil && v.vector == nil {
		v.unsupportedFile(c)
		return
	}
	if !v.editing && !v.dirty() && (v.chunks == nil || v.markupPreview()) {
		var links document.Links
		if v.Links != nil {
			links = v.Links(v.ctx, v.tree, v.path)
		}
		content := document.Content{Format: document.Type(v.path, ""), Text: v.draft, Bitmap: v.preview, Vector: v.vector}
		v.reader.ViewWithSource(c.Key(v.path), v.Window, content, links, func() {
			if v.chunks == nil {
				v.prepareSource(0)
			}
			v.sourceOrEditor(c, inputs)
		})
		return
	}
	if v.markupFile() && !v.editing && !v.dirty() {
		if v.file["truncated"] == true {
			note(c, i18n.T("file_preview_partial"))
		} else {
			note(c, document.Type(v.path, "").LimitMessage())
		}
	}
	v.sourceOrEditor(c, inputs)
}

func (v *View) sourceOrEditor(c *ui.Context, inputs *form.Fields) {
	t := c.Theme()
	viewport.Frame(c).Children(func() {
		switch {
		case v.editing || v.dirty():
			editor := inputs.Editor(c.Key("edit:"+v.path), &v.draft, true).Fill().MinHeight(0).Label(i18n.T("file_contents")).
				Font("monospace").FontSize(15).LineHeight(1.5).Padding(16).
				Border(0, t.Surface).Background(t.Surface).FocusRing(false).ReadOnly(!v.canEdit() || v.busy)
			// A new TextArea initially reveals its last rune. Open at the
			// heading once, then leave the selection and scrolling to the IME.
			first := ui.Local(editor, "open", func() bool { return true })
			if *first {
				*first = false
				editor.SetTextSelection(0, 0)
			}
			viewport.Surface(c, editor, nil, 0).Scrollbars(true).ScrollbarInsets(14, 3)
		default:
			viewport.List(c.Key(v.path), &v.content, len(v.chunks), func(i int) {
				row := ui.Column(c).FillWidth().PaddingX(16)
				if i == 0 {
					row.PaddingTop(16)
				}
				if i+1 == len(v.chunks) {
					row.PaddingBottom(16)
				}
				row.Children(func() { v.source.draw(c, i, v.chunks) })
			}).Fill().Clip().Scrollbars(true).ScrollbarInsets(14, 3)

		}
	})
}

func (v *View) documentMenu(c *ui.Context) {
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).Children(func() {
		ui.Column(c).FillWidth().Gap(12).Children(func() {
			sectionCard(c, func() {
				if v.canEdit() {
					actionRow(c, editIcon, i18n.T("file_edit"), v.busy, false, func() { v.menu = ""; v.editing = true })
					divider(c)
				}
				if canShare || v.sample != nil {
					actionRow(c, shareIcon, i18n.T("file_share"), v.busy || !canShare, false, func() { v.menu = ""; v.export(true) })
					divider(c)
				}
				actionRow(c, exportIcon, i18n.T("file_export_copy"), v.busy, false, func() { v.menu = ""; v.export(false) })
				if v.client != nil {
					divider(c)
					actionRow(c, refreshIcon, i18n.T("common_refresh"), v.busy, false, func() { v.menu = ""; v.reloadFiles() })
				}
			})
			if v.canTrash() {
				sectionCard(c, func() {
					actionRow(c, trashIcon, i18n.T("file_move_to_trash"), false, true, func() { v.menu = ""; v.trash() })
				})
			}
		})
	})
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

func (v *View) unsupportedFile(c *ui.Context) {
	t := c.Theme()
	size := v.file["size"]
	if size == nil {
		for _, row := range wire.Objects(v.listing, "entries") {
			if path.Join(v.folder, wire.String(row, "name")) == v.path {
				size = row["size"]
				break
			}
		}
	}
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).Children(func() {
		ui.Column(c).FillWidth().Center().Gap(12).Padding(min(124, max(18, (h-bottom-460)/2)), 20, 20, 20).Children(func() {
			ui.Box(c).Size(56, 56).Radius(18).Background(t.Accent.Alpha(.09)).Center().Children(func() {
				glyph(c, fileIcon, 26, t.Accent)
			})
			text(c, i18n.T("attachment_preview_unavailable"), 16, t.Text)
			if label := formatSize(size); label != "" {
				note(c, label)
			}
			if v.client != nil || v.sample != nil {
				ui.Button(c, i18n.T("file_export_copy")).Height(44).Radius(14).TextColor(t.Accent).Background(t.Accent.Alpha(.09)).
					Border(0, t.Surface).Disabled(v.busy).OnClick(func() { v.export(false) })
			}
		})
	})
}
