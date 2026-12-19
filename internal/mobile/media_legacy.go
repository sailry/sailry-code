//go:build !mygo1

package mobile

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func threadShortcut(c *ui.Context, title string, s *ui.SVG, ink ui.Color, fn func()) {
	button(ui.Column(c.Key(title)).Grow(1).Basis(0).MinWidth(0).Height(78).Center().Gap(7), title, fn).Children(func() {
		squareIcon(c, s, ink, 44)
		label(c, title, 14, c.Theme().Text).MaxWidthPercent(100)
	})
}

func (a *app) attachMenu(c *ui.Context, ch inbox.Chat) {
	ui.Row(c.Key("attachments")).Transition(reveal).Shrink(0).Margin(4, 13, 6, 13).Padding(9, 5).Radius(22).Background(c.Theme().Surface).Children(func() {
		a.attachmentActions(c, ch, threadShortcut)
	})
}

func (a *app) attachmentActions(c *ui.Context, ch inbox.Chat, shortcut func(*ui.Context, string, *ui.SVG, ui.Color, func())) {
	t := c.Theme()
	shortcut(c, i18n.T("attachment_photos"), photoIcon, t.Accent.Mix(t.Danger, .36), func() { a.pick("photos") })
	shortcut(c, i18n.T("attachment_camera"), cameraIcon, t.Accent, func() { a.pick("camera") })
	shortcut(c, i18n.T("attachment_file"), fileIcon, t.Warning, func() { a.pick("files") })
	if len(a.overview.Members(ch)) > 0 {
		shortcut(c, i18n.T("attachment_mention"), person, t.TextMuted, func() { a.thread.menu = "members" })
	}
	if ch.ID != "" {
		shortcut(c, i18n.T("task_list"), listIcon, t.Success, func() { a.thread.menu = ""; a.tasksForChat() })
	}
}

func (a *app) filesBar(c *ui.Context) {
	files := a.thread.files
	if len(files) == 1 {
		ui.Column(c).MarginX(13).Shrink(0).Children(func() { a.draftFileCard(c, files[0], 0, 62) })
		return
	}
	viewport.Strip(c).Height(62).Shrink(0).Children(func() {
		ui.Row(c).PaddingX(13).Gap(8).Children(func() {
			for i, f := range files {
				ui.Column(c.Key(i)).Width(276).Children(func() { a.draftFileCard(c, f, i, 62) })
			}
		})
	})
}

func fileBadge(c *ui.Context, f inbox.Attachment) {
	t := c.Theme()
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(f.Name()), "."))
	if len(ext) < 1 || len(ext) > 4 {
		s := fileIcon
		if strings.HasPrefix(f.MediaType(), "image/") {
			s = photoIcon
		}
		ui.Box(c).Size(42, 42).Shrink(0).Radius(13).Background(t.Accent.Alpha(.11)).Center().Children(func() {
			icon(c, s, 24, t.Accent)
		})
		return
	}
	ui.Box(c).Size(42, 44).Center().Shrink(0).Children(func() {
		icon(c, paper, 44, t.Accent.Alpha(.14)).Absolute()
		label(c, ext, 12, t.Accent).MarginTop(9).MaxWidth(38)
	})
}

func (a *app) draftFileCard(c *ui.Context, f inbox.Attachment, index int, height float32) {
	a.fileCard(c, f, index, height, func() { a.openMedia(f, "", "") })
}

// The remove target only appears in the draft. Tapping the rest of the row
// opens the same preview as the message, without exporting anything.
func (a *app) fileCard(c *ui.Context, f inbox.Attachment, draftIndex int, height float32, open func()) {
	t, name := c.Theme(), attachmentName(f)
	row := ui.Row(c).FillWidth().Height(height).Shrink(0).Radius(20).Background(t.Surface).AlignItems(ui.Center)
	var preview *mediaAsset
	if draftIndex < 0 {
		row.PaddingRight(14)
	} else {
		preview = a.mediaAsset(c.Now(), f, false)
	}
	row.Children(func() {
		button(ui.Row(c).Grow(1).Basis(0).MinWidth(0).Height(height).AlignItems(ui.Center).Gap(10).PaddingLeft(12), i18n.With("attachment_preview_name", "file", name), open).Children(func() {
			if preview != nil && preview.bitmap != nil {
				ui.Image(c, preview.bitmap).Size(44, 44).Radius(11).Fit(ui.Cover).Shrink(0)
			} else {
				fileBadge(c, f)
			}
			label(c, name, 16, t.Text).Grow(1).Basis(0)
			if size := attachmentSize(f); size != "" {
				label(c, size, 14, t.TextMuted).Shrink(0)
			}
		})
		if draftIndex >= 0 {
			button(ui.Box(c).Size(44, 44).Center().Shrink(0).Disabled(a.thread.locked()), i18n.With("attachment_remove_name", "file", name), func() {
				a.removeFile(draftIndex, f)
			}).Children(func() { icon(c, closeIcon, 19, t.TextMuted) })
		}
	})
}

func (a *app) attachmentView(c *ui.Context, f inbox.Attachment, message *inbox.Message) {
	turn, tree := message.Turn, message.Worktree
	open := func() { a.openMedia(f, turn, tree) }
	if strings.HasPrefix(f.MediaType(), "image/") {
		if v := a.mediaAsset(c.Now(), f, false); v != nil && v.bitmap != nil {
			w, h := v.bitmap.Size()
			scale := min(216/float32(w), 240/float32(h))
			button(ui.Box(c).Size(max(48, float32(w)*scale), max(48, float32(h)*scale)).MaxWidthPercent(100).Radius(16).Clip(),
				i18n.With("attachment_preview_name", "file", attachmentName(f)), open).Children(func() {
				ui.Image(c, v.bitmap).Fill().Fit(ui.Contain).Radius(16)
			})
			return
		}
	}
	row := ui.Column(c).FillWidth()
	if message.User {
		row.MaxWidthPercent(87)
	}
	row.Children(func() { a.fileCard(c, f, -1, 62, open) })
}

func (a *app) mediaSheet(c *ui.Context, p *linkedDocument, back func()) {
	t, th := c.Theme(), a.thread
	f := th.liveAttachment(*p.attachment)
	*p.attachment = f
	if a.pdfSheet(c, p, back) {
		return
	}
	name, size := attachmentName(f), attachmentSize(f)
	format := document.Type(name, f.MediaType())
	if isVisual(format) || strings.HasPrefix(f.MediaType(), "image/") {
		a.attachmentLightbox(c, p, f, format, back)
		return
	}
	v := a.mediaAsset(c.Now(), f, true)
	online := a.canTransfer(f)
	waiting := v != nil && v.loading || v == nil && textPreview(f)
	var data []byte
	if v != nil {
		data = v.data
	}
	p.readingPage(c, format, name, size, len(data) > 0, .76, back, func() {
		switch {
		case len(data) > 0:
			if p.content.Text == "" {
				p.content = document.Content{Format: document.Type(name, f.MediaType()), Text: string(data)}
			}
			origin := a.origin(p.source.Session, p.source.Turn, p.source.Worktree, "")
			p.view.View(c, a.win, p.content, a.links(p.ctx, origin))
		default:
			ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Center().Gap(10).Children(func() {
				switch {
				case format.IsMarkup() && wire.AttachmentSize(f.Item) > format.Limit():
					fileBadge(c, f)
					ui.Text(c, format.LimitMessage()).FontSize(15).TextColor(t.TextMuted)
				case !online && data == nil && (v == nil || !v.loading):
					fileBadge(c, f)
					info := i18n.T("attachment_not_available_offline")
					if a.overview.Connected {
						info = i18n.T("attachment_unavailable")
					}
					label(c, info, 15, t.TextMuted)
				case v != nil && v.failed:
					fileBadge(c, f)
					label(c, i18n.T("attachment_preview_failed"), 15, t.TextMuted)
					title := i18n.T("attachment_retry_preview")
					button(ui.Box(c).Height(44).PaddingX(16).Radius(16).Background(t.Accent.Alpha(.1)).Center(), title, func() {
						th.media.recent = slices.DeleteFunc(th.media.recent, func(old *mediaAsset) bool { return old == v })
					}).Children(func() { label(c, title, 15, t.Accent) })
				case waiting:
					ui.Spinner(c).Size(22, 22).TextColor(t.Accent).Label(i18n.T("attachment_loading_preview"))
				default:
					fileBadge(c, f)
					info := i18n.T("attachment_preview_unavailable")
					if data != nil {
						info = i18n.T("attachment_empty_file")
					}
					label(c, info, 15, t.TextMuted)
				}
			})
		}
		p.saveState.button(c, data == nil && !online || waiting, func() { a.saveMedia(p, data) })
	})
}

func (p *saveState) button(c *ui.Context, unavailable bool, onSave func()) {
	t := c.Theme()
	title, s := i18n.T("attachment_save"), saveIcon
	switch {
	case p.saving:
		title = i18n.T("common_saving")
	case p.saved:
		title, s = i18n.T("attachment_saved"), check
	case p.failed:
		title = i18n.T("attachment_retry_save")
	}
	disabled := p.saving || p.saved || unavailable
	action := ui.Row(c).Height(52).Shrink(0).FillWidth().Center().Gap(8).Radius(17).Background(accentFill(t)).Disabled(disabled)
	if disabled && !p.saved {
		action.Opacity(.48)
	}
	button(action, title, onSave).Children(func() {
		if p.saving {
			ui.Spinner(c).Size(18, 18).TextColor(outgoingText)
		} else {
			icon(c, s, 20, outgoingText)
		}
		label(c, title, 16, outgoingText)
	})
}
