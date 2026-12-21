package mobile

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var mediaCenter = s.Of(s.Align(s.Center), s.Justify(s.Center))

func threadShortcut(c *ui.Context, title string, mark *ui.SVG, ink s.Color, fn func()) {
	button(ui.Column().Key(title).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(78), mediaCenter, s.Gap(7)), title, fn).Children(func() {
		squareIcon(c, mark, ink, 44)
		label(c, title, 14, s.Palette.Text).Style(s.MaxWidth(s.Fill))
	})
}

func (a *app) attachMenu(c *ui.Context, ch inbox.Chat) {
	ui.Row().Key("attachments").Style(reveal, s.Shrink(0), s.Margin(4, 13, 6, 13), s.Padding(9, 5), s.Radius(22), s.Background(s.Palette.Surface)).Children(func() {
		a.attachmentActions(c, ch, threadShortcut)
	})
}

func (a *app) attachmentActions(c *ui.Context, ch inbox.Chat, shortcut func(*ui.Context, string, *ui.SVG, s.Color, func())) {
	t := &s.Palette
	ui.DynamicOn(c.Theme, func(p *ui.Theme) {
		shortcut(c, i18n.T("attachment_photos"), photoIcon, p.Accent.Mix(p.Danger, .36), a.action(func() { a.pick("photos") }))
	})
	shortcut(c, i18n.T("attachment_camera"), cameraIcon, t.Accent, a.action(func() { a.pick("camera") }))
	shortcut(c, i18n.T("attachment_file"), fileIcon, t.Warning, a.action(func() { a.pick("files") }))
	ui.Show(func() bool { a.observe(); return len(a.overview.Members(ch)) > 0 }, func() {
		shortcut(c, i18n.T("attachment_mention"), person, t.TextMuted, a.action(func() { a.thread.menu = "members" }))
	})
	if ch.ID != "" {
		shortcut(c, i18n.T("task_list"), listIcon, t.Success, a.action(func() { a.thread.menu = ""; a.tasksForChat() }))
	}
}

func (a *app) filesBar(c *ui.Context) {
	th := a.thread
	type selection struct {
		count          int
		ids, revisions [inbox.MaxAttachments]string
	}
	ui.DynamicOn(func() selection {
		a.observe()
		v := selection{count: len(th.files)}
		for i, f := range th.files {
			v.ids[i], v.revisions[i] = wire.String(f.Item, "id"), attachmentRevision(f)
		}
		return v
	}, func(v selection) {
		if a.thread != th || v.count == 0 {
			return
		}
		if v.count == 1 {
			ui.Column().Style(s.MarginX(13), s.Shrink(0)).Children(func() { a.draftFileCard(c, th.files[0], 0, 62) })
			return
		}
		viewport.Strip(c).Style(s.Height(62), s.Shrink(0)).Children(func() {
			ui.Row().Style(s.PaddingX(13), s.Gap(8)).Children(func() {
				for i, f := range th.files {
					ui.Column().Key(i).Style(s.Width(276)).Children(func() { a.draftFileCard(c, f, i, 62) })
				}
			})
		})
	})
}

func fileBadge(c *ui.Context, f inbox.Attachment) {
	t := &s.Palette
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(f.Name()), "."))
	if len(ext) < 1 || len(ext) > 4 {
		mark := fileIcon
		if strings.HasPrefix(f.MediaType(), "image/") {
			mark = photoIcon
		}
		ui.Box().Style(s.Size(42), s.Shrink(0), s.Radius(13), s.Background(t.Accent.Alpha(.11)), mediaCenter).Children(func() {
			icon(c, mark, 24, t.Accent)
		})
		return
	}
	ui.Box().Style(s.Size(42, 44), mediaCenter, s.Shrink(0)).Children(func() {
		icon(c, paper, 44, t.Accent.Alpha(.14)).Style(s.Position(s.Absolute))
		label(c, ext, 12, t.Accent).Style(s.MarginTop(9), s.MaxWidth(38))
	})
}

func (a *app) draftFileCard(c *ui.Context, f inbox.Attachment, index int, height float32) {
	a.fileCard(c, f, index, height, func() { a.openMedia(f, "", "") })
}

func (a *app) thumbnail(c *ui.Context, f inbox.Attachment, show func(*ui.Bitmap)) {
	if !strings.HasPrefix(f.MediaType(), "image/") {
		show(nil)
		return
	}
	th := a.thread
	var initial *ui.Bitmap
	if v, _ := a.cachedMedia(f, a.canTransfer(f) && wire.AttachmentSize(f.Item) <= wire.AutoMediaBytes); v != nil {
		initial = v.bitmap
	}
	bitmap := ui.NewSignal(initial)
	a.watchMedia(c, nil, func() {
		if th == nil || a.thread != th || th.ctx.Err() != nil {
			return
		}
		var next *ui.Bitmap
		if v := a.mediaAsset(c.Now(), f, false); v != nil {
			next = v.bitmap
		}
		bitmap.Set(next)
	})
	ui.DynamicOn(bitmap.Get, show)
}

func (a *app) fileCard(c *ui.Context, f inbox.Attachment, draftIndex int, height float32, open func()) {
	t, name := &s.Palette, attachmentName(f)
	row := ui.Row().Style(s.Width(s.Fill), s.Height(height), s.Shrink(0), s.Radius(20), s.Background(t.Surface), s.Align(s.Center))
	if draftIndex < 0 {
		row.Style(s.PaddingRight(14))
	}
	row.Children(func() {
		preview := button(ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(height), s.Align(s.Center), s.Gap(10), s.PaddingLeft(12)), i18n.With("attachment_preview_name", "file", name), a.action(open))
		if draftIndex < 0 && strings.HasPrefix(f.MediaType(), "image/") {
			preview.PopoverMenu(a.imageActions(f))
		}
		preview.Children(func() {
			if draftIndex < 0 {
				fileBadge(c, f)
			} else {
				a.thumbnail(c, f, func(b *ui.Bitmap) {
					if b == nil {
						fileBadge(c, f)
						return
					}
					ui.Image(b).Fit(ui.Cover).Style(s.Size(44), s.Radius(11), s.Shrink(0))
				})
			}
			label(c, name, 16, t.Text).Style(s.Grow(1), s.Basis(0))
			if size := attachmentSize(f); size != "" {
				label(c, size, 14, t.TextMuted).Style(s.Shrink(0))
			}
		})
		if draftIndex >= 0 {
			th := a.thread
			remove := ui.Box().Style(s.Size(44), mediaCenter, s.Shrink(0)).Disabled(func() bool { a.observe(); return a.thread != th || th.locked() })
			button(remove, i18n.With("attachment_remove_name", "file", name), a.action(func() { a.removeFile(draftIndex, f) })).Children(func() { icon(c, closeIcon, 19, t.TextMuted) })
		}
	})
}

func (a *app) attachmentView(c *ui.Context, f inbox.Attachment, message *inbox.Message) {
	turn, tree, user := message.Turn, message.Worktree, message.User
	open := func() { a.openMedia(f, turn, tree) }
	a.thumbnail(c, f, func(bitmap *ui.Bitmap) {
		if bitmap != nil {
			w, h := bitmap.Size()
			scale := min(216/float32(w), 240/float32(h))
			button(ui.Box().Style(s.Width(max(48, float32(w)*scale)), s.Height(max(48, float32(h)*scale)), s.MaxWidth(s.Fill), s.Radius(16), s.Overflow(s.Clip)), i18n.With("attachment_preview_name", "file", attachmentName(f)), a.action(open)).PopoverMenu(a.imageActions(f)).Children(func() {
				ui.Image(bitmap).Fit(ui.Contain).Style(s.Size(s.Fill), s.Radius(16))
			})
			return
		}
		row := ui.Column().Style(s.Width(s.Fill))
		if user {
			row.Style(s.MaxWidth(s.Percent(87)))
		}
		row.Children(func() { a.fileCard(c, f, -1, 62, open) })
	})
}

// Cache promotion and transfers are actions, never memo or layout reads.
// Watch runs immediately on mount, so coalesce requests in the window queue
// and ignore work for rows that disappeared before the queue drained.
func (a *app) watchMedia(c *ui.Context, p *linkedDocument, update func()) {
	type request struct {
		version                                                 uint64
		loading                                                 int
		connected, modal, zoomed, downloading, failed, original bool
		revision                                                string
		size                                                    int64
	}
	live, queued := true, false
	ui.OnCleanup(func() { live = false })
	ui.Watch(func() request {
		a.observe()
		r := request{connected: a.overview.Connected, modal: a.reader != nil}
		if th := a.thread; th != nil {
			r.version, r.loading = th.media.version, th.media.loading
		}
		if p != nil {
			r.zoomed, r.downloading, r.failed, r.original = p.box.zoom > 1, p.loading, p.issue != nil, p.original != nil
			r.revision, r.size = attachmentRevision(*p.attachment), wire.AttachmentSize(p.attachment.Item)
		}
		return r
	}, func(_, _ request) {
		if queued {
			return
		}
		queued = true
		c.Post(func() {
			queued = false
			if live {
				update()
			}
		})
	})
}

func (a *app) mediaSheet(c *ui.Context, p *linkedDocument, back func()) {
	if a.pdfSheet(c, p, back) {
		return
	}
	f := *p.attachment
	name := attachmentName(f)
	format := document.Type(name, f.MediaType())
	if isVisual(format) || strings.HasPrefix(f.MediaType(), "image/") {
		a.attachmentLightbox(c, p, f, format, back)
		return
	}
	type preview struct {
		asset                                            *mediaAsset
		ready, waiting, online, failed, empty, connected bool
	}
	project := func(file inbox.Attachment, v *mediaAsset) preview {
		st := preview{asset: v, online: a.canTransfer(file), connected: a.overview.Connected, waiting: v == nil && textPreview(file)}
		if v != nil {
			st.ready, st.waiting, st.failed, st.empty = len(v.data) > 0, v.loading, v.failed, v.data != nil && len(v.data) == 0
		}
		return st
	}
	var cached *mediaAsset
	if textPreview(f) {
		cached, _ = a.cachedMedia(f, a.canTransfer(f))
	}
	state := ui.NewSignal(project(f, cached))
	a.watchMedia(c, p, func() {
		if p.ctx.Err() != nil || a.reader != p || a.thread == nil {
			return
		}
		file := *p.attachment
		state.Set(project(file, a.mediaAsset(c.Now(), file, true)))
	})
	p.textReady = func() bool { return state.Get().ready }
	p.readingPage(c, format, name, attachmentSize(f), state.Peek().ready, .76, back, func() {
		ui.DynamicOn(func() *mediaAsset {
			if st := state.Get(); st.ready {
				return st.asset
			}
			return nil
		}, func(asset *mediaAsset) {
			if asset == nil {
				return
			}
			origin := a.origin(p.source.Session, p.source.Turn, p.source.Worktree, "")
			content := document.Content{Format: format, Text: string(asset.data)}
			p.view.View(c, a.win, content, a.links(p.ctx, origin))
		})
		ui.Show(func() bool { return !state.Get().ready }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), mediaCenter, s.Gap(10)).Children(func() {
				ui.DynamicOn(state.Get, func(st preview) {
					t := &s.Palette
					switch {
					case format.IsMarkup() && wire.AttachmentSize(p.attachment.Item) > format.Limit():
						fileBadge(c, f)
						ui.Text(format.LimitMessage()).Style(s.FontSize(15), s.TextColor(t.TextMuted))
					case !st.online && !st.empty && (st.asset == nil || !st.waiting):
						fileBadge(c, f)
						info := i18n.T("attachment_not_available_offline")
						if st.connected {
							info = i18n.T("attachment_unavailable")
						}
						label(c, info, 15, t.TextMuted)
					case st.failed:
						fileBadge(c, f)
						label(c, i18n.T("attachment_preview_failed"), 15, t.TextMuted)
						title := i18n.T("attachment_retry_preview")
						button(ui.Box().Style(s.Height(44), s.PaddingX(16), s.Radius(16), s.Background(t.Accent.Alpha(.1)), mediaCenter), title, a.action(func() {
							a.retryThumbnail(p, st.asset)
						})).Children(func() { label(c, title, 15, t.Accent) })
					case st.waiting:
						ui.Spinner().Style(s.Size(22), s.TextColor(t.Accent)).Label(i18n.T("attachment_loading_preview"))
					default:
						fileBadge(c, f)
						info := i18n.T("attachment_preview_unavailable")
						if st.empty {
							info = i18n.T("attachment_empty_file")
						}
						label(c, info, 15, t.TextMuted)
					}
				})
			})
		})
		a.readerSave(c, p, func() bool {
			st := state.Get()
			return st.waiting || !st.online && !st.ready && !st.empty
		}, func() {
			var data []byte
			if v := state.Peek().asset; v != nil {
				data = v.data
			}
			a.saveMedia(p, data)
		})
	})
}

func (a *app) readerSave(c *ui.Context, p *linkedDocument, unavailable func() bool, save func()) {
	type status struct {
		saveState
		unavailable bool
	}
	ui.DynamicOn(func() status { a.observe(); return status{p.saveState, unavailable()} }, func(st status) {
		st.button(c, st.unavailable, a.action(save))
	})
}

func (p *saveState) button(c *ui.Context, unavailable bool, onSave func()) {
	title, mark := i18n.T("attachment_save"), saveIcon
	switch {
	case p.saving:
		title = i18n.T("common_saving")
	case p.saved:
		title, mark = i18n.T("attachment_saved"), check
	case p.failed:
		title = i18n.T("attachment_retry_save")
	}
	disabled := p.saving || p.saved || unavailable
	action := ui.Row().Style(s.Height(52), s.Shrink(0), s.Width(s.Fill), mediaCenter, s.Gap(8), s.Radius(17), s.Background(func() s.Color { return accentFill(c.Theme()) })).Disabled(disabled)
	if disabled && !p.saved {
		action.Style(s.Opacity(.48))
	}
	button(action, title, onSave).Children(func() {
		if p.saving {
			ui.Spinner().Style(s.Size(18), s.TextColor(outgoingText))
		} else {
			icon(c, mark, 20, outgoingText)
		}
		label(c, title, 16, outgoingText)
	})
}
