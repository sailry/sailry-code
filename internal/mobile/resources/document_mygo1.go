//go:build mygo1

package resources

import (
	"path"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) documentTitle(c *ui.Context) {
	t := &s.Palette
	ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), centered, s.Gap(6)).Children(func() {
		text(c, v.detailTitle(), 17, t.Text).Style(s.Shrink(1), s.Ellipsis("…"))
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
		v.link(c, i18n.T("common_save"), s.Palette.Accent, func() bool {
			return v.signals.busy.Get() || v.signals.draft.Get() == wire.String(v.file, "text") || !v.canEdit()
		}, inputs.Guard(c, v.save))
	case v.diff != nil && v.file["binary"] != true:
		v.circleButton(c, copyIcon, i18n.T("common_copy"), v.signals.busy, func() { v.copyText(c, v.draft) })
	case v.client != nil || v.sample != nil:
		v.circleButton(c, moreIcon, i18n.T("common_more"), v.signals.busy, func() { v.menu = "file" })
	default:
		ui.Box().Style(s.Width(44))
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
		v.reader.ViewWithSource(c, v.Window, content, links, func() {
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
	t := &s.Palette
	viewport.Frame(c).Children(func() {
		switch {
		case v.editing || v.dirty():
			b := v.signals
			editor := inputs.TextArea(b.draft).ReadOnly(func() bool { return b.busy.Get() || !v.canEdit() }).OnChange(func() { v.draft = b.draft.Peek() })
			// Set the initial caret once per editor, never after a signal update.
			editor.SetTextSelection(0, 0)
			editor.Label(i18n.T("file_contents")).Style(s.Size(s.Fill), s.MinHeight(0), s.Font("monospace"), s.FontSize(15), s.LineHeight(1.5), s.Padding(16), s.BorderWidth(0), s.Background(t.Surface)).FocusRing(false)
			viewport.Surface(c, editor.Element, nil, 0).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3))
		default:
			v.content.mount(c, len(v.chunks), func(i int) {
				row := ui.Column().Style(s.Width(s.Fill), s.PaddingX(16))
				if i == 0 {
					row.Style(s.PaddingTop(16))
				}
				if i+1 == len(v.chunks) {
					row.Style(s.PaddingBottom(16))
				}
				row.Children(func() { v.source.draw(c, i, v.chunks) })
			}).Style(s.Size(s.Fill)).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3))

		}
	})
}

func (v *View) documentMenu(c *ui.Context) {
	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			sectionCard(c, func() {
				if v.canEdit() {
					v.actionRow(c, editIcon, i18n.T("file_edit"), v.signals.busy, false, func() { v.menu = ""; v.editing = true })
					divider(c)
				}
				if canShare || v.sample != nil {
					v.actionRow(c, shareIcon, i18n.T("file_share"), func() bool { return v.signals.busy.Get() || !canShare }, false, func() { v.menu = ""; v.export(true) })
					divider(c)
				}
				v.actionRow(c, exportIcon, i18n.T("file_export_copy"), v.signals.busy, false, func() { v.menu = ""; v.export(false) })
				if v.client != nil {
					divider(c)
					v.actionRow(c, refreshIcon, i18n.T("common_refresh"), v.signals.busy, false, func() { v.menu = ""; v.reloadFiles() })
				}
			})
			if v.canTrash() {
				sectionCard(c, func() {
					v.actionRow(c, trashIcon, i18n.T("file_move_to_trash"), false, true, func() { v.menu = ""; v.trash() })
				})
			}
		})
	})
}
func (v *View) unsupportedFile(c *ui.Context) {
	t := &s.Palette
	size := v.file["size"]
	if size == nil {
		for _, row := range wire.Objects(v.listing, "entries") {
			if path.Join(v.folder, wire.String(row, "name")) == v.path {
				size = row["size"]
				break
			}
		}
	}

	viewport.Scroll(c).Style(s.Width(s.Fill), s.Grow(1), s.Basis(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), centered, s.Gap(12)).Style(s.Padding(func() s.Edges {
			return s.Pad(min(124, max(18, (c.Size().Get().Height-c.SafeArea().Get().Bottom-460)/2)), 20, 20, 20)
		})).Children(func() {
			ui.Box().Style(s.Size(56, 56), s.Radius(18), s.Background(t.Accent.Alpha(.09)), centered).Children(func() {
				glyph(c, fileIcon, 26, t.Accent)
			})
			text(c, i18n.T("attachment_preview_unavailable"), 16, t.Text)
			if label := formatSize(size); label != "" {
				note(c, label)
			}
			if v.client != nil || v.sample != nil {
				ui.Button(i18n.T("file_export_copy")).Style(s.Height(44), s.Radius(14), s.TextColor(t.Accent), s.Background(t.Accent.Alpha(.09)), s.BorderWidth(0)).Disabled(v.signals.busy).OnClick(v.event(func() { v.export(false) }))
			}
		})
	})
}
