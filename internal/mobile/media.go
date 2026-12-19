package mobile

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var (
	fileIcon   = glyph("<path d='M5 2h9l5 5v15H5ZM14 2v6h5M9 12h6m-6 4h6'/>")
	photoIcon  = glyph("<rect x='3' y='3' width='18' height='18' rx='4'/><circle cx='9' cy='9' r='2'/><path d='m4 18 5-5 3 3 4-5 5 5'/>")
	cameraIcon = glyph("<path d='M3 7h4l2-3h6l2 3h4v13H3Z'/><circle cx='12' cy='13' r='4'/>")
	saveIcon   = glyph("<path d='M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5'/>")
	paper      = glyph("<path fill='currentColor' stroke='none' d='M2 4Q2 1 5 1h9l8 8v11q0 3-3 3H5q-3 0-3-3Z'/><path fill='white' opacity='.7' stroke='none' d='M14 1v5q0 3 3 3h5Z'/>")
)

type mediaClient interface {
	Upload(context.Context, string, string) (wire.Object, error)
	Attachment(context.Context, string, wire.Object, wire.Object, bool, io.Writer) error
}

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

func pickFile(ctx context.Context, source string) (string, error) {
	var paths []string
	var err error
	switch source {
	case "photos":
		paths, err = imagepicker.Pick(ctx, imagepicker.Options{Kind: imagepicker.Images, Limit: 1})
	case "camera":
		return imagepicker.Capture(ctx)
	default:
		paths, err = mygo.Dialog.Open(mygo.OpenDialogOptions{})
	}
	if len(paths) > 0 {
		return paths[0], err
	}
	return "", err
}

func (a *app) pick(source string) {
	th := a.thread
	if th.locked() || th.pending != nil {
		return
	}
	th.menu, th.issue = "", ""
	if len(th.files) >= inbox.MaxAttachments {
		th.issue = i18n.With("attachment_limit", "limit", inbox.MaxAttachments)
		return
	}
	if a.demo != nil {
		th.files = append(th.files, sampleAttachment(source))
		return
	}
	client, ok := a.client.(mediaClient)
	if !ok || !a.overview.Connected {
		th.issue = i18n.T("attachment_reconnect")
		return
	}
	th.attaching = true
	ch := a.currentChat()
	// The host adopts draft-tree references atomically on start_session.
	// Even a new project chat has no owning session yet.
	tree := ch.Worktree
	if ch.ID == "" {
		tree = ""
	}
	host := a.host
	go func() {
		path, pickErr := pickFile(th.ctx, source)
		if path != "" && (runtime.GOOS == "ios" || runtime.GOOS == "android") {
			// Both mobile system pickers return temporary copies owned by this app.
			defer os.Remove(path)
		}
		var item wire.Object
		var uploadErr error
		if path != "" && pickErr == nil && th.ctx.Err() == nil {
			ctx, cancel := context.WithTimeout(host, 3*time.Minute)
			defer cancel()
			item, uploadErr = client.Upload(ctx, tree, path)
		}
		a.post(host, func() { a.finishAttachment(th, item, pickErr, uploadErr) })
	}()
}

func (a *app) finishAttachment(th *thread, item wire.Object, pickErr, uploadErr error) {
	defer a.finishFailure()
	d := th.composer
	d.attaching = false
	// Closing the thread cancels only the picker. A host upload can finish
	// after the same draft has been reopened on a new thread.
	if uploadErr != nil || pickErr != nil && th.ctx.Err() == nil {
		d.issue = i18n.T("attachment_upload_failed")
		return
	}
	if item != nil && !slices.ContainsFunc(d.files, func(v inbox.Attachment) bool { return v.Item["id"] == item["id"] }) {
		d.files = append(d.files, inbox.Attachment{Item: item})
	}
}

func (a *app) removeFile(index int, file inbox.Attachment) {
	d := a.thread.composer
	if d.locked() || index < 0 || index >= len(d.files) || d.files[index].Item["id"] != file.Item["id"] {
		return
	}
	d.files = slices.Delete(d.files, index, index+1)
	if a.demo != nil || a.client == nil {
		return
	}
	client, host := a.client, a.host
	go func() {
		ctx, cancel := context.WithTimeout(host, 15*time.Second)
		defer cancel()
		if err := wire.Discard(ctx, client, file.Item); err != nil {
			a.post(host, func() {
				d.issue = i18n.T("attachment_cleanup_unconfirmed")
			})
		}
	}()
}

func attachmentName(f inbox.Attachment) string {
	name := filepath.Base(strings.ReplaceAll(f.Name(), "\\", "/"))
	if name == "" || name == "." || name == ".." || name == "/" {
		return i18n.T("attachment_title")
	}
	return name
}

func attachmentSize(f inbox.Attachment) string {
	return fileSize(wire.AttachmentSize(f.Item))
}

func fileSize(n int64) string {
	if n < 0 {
		return ""
	}
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	unit, scale := "KB", 1024.0
	if n >= 1<<20 {
		unit, scale = "MB", 1<<20
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/scale), ".0") + " " + unit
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

type mediaAsset struct {
	id, revision    string
	fingerprint     string
	localOnly       bool
	shown           time.Time
	loading, failed bool
	bitmap          *ui.Bitmap
	// Keep small text originals and local examples only. Network image
	// thumbnails are never eligible for saving as the original.
	data []byte
}

type saveState struct{ saving, failed, saved bool }

type mediaState struct {
	recent  []*mediaAsset
	loading int
}

func (a *app) openMedia(f inbox.Attachment, turn, tree string) {
	th := a.thread
	if th == nil || th.ctx.Err() != nil {
		return
	}
	d := document.Source{Session: th.chat.ID, Turn: turn, Worktree: cmp.Or(tree, th.chat.Worktree)}
	if p := a.pushReader(th.ctx, d); p != nil {
		p.attachment = &f
		th.inputSeq++
	}
}

func textPreview(f inbox.Attachment) bool {
	format := document.Type(f.Name(), f.MediaType())
	n := wire.AttachmentSize(f.Item)
	return (format == document.Text || format == document.Markdown || format == document.HTML) && n >= 0 && n <= format.Limit()
}

func attachmentRevision(f inbox.Attachment) string {
	spec, _ := f.Item["spec"].(wire.Object)
	return wire.String(spec, "revision")
}

func (a *app) canTransfer(f inbox.Attachment) bool {
	_, ok := a.client.(mediaClient)
	return a.demo == nil && ok && a.overview.Connected && wire.String(f.Item, "id") != "" &&
		attachmentRevision(f) != "" && wire.AttachmentSize(f.Item) >= 0
}

// The cache belongs to one open thread. Never evict transfers or churn
// through more than a screenful of thumbnails on repeated layout passes.
func (m *mediaState) reserve(now time.Time, selected bool) bool {
	if m.loading >= 2 {
		return false
	}
	if len(m.recent) < 16 {
		return true
	}
	for i := len(m.recent) - 1; i >= 0; i-- {
		v := m.recent[i]
		if v.loading || !selected && v.shown == now {
			continue
		}
		m.recent = slices.Delete(m.recent, i, i+1)
		return true
	}
	return false
}

func (a *app) mediaAsset(now time.Time, f inbox.Attachment, selected bool) *mediaAsset {
	if a.demo != nil {
		v, _ := f.Item["sample"].(*mediaAsset)
		return v
	}
	photo := strings.HasPrefix(f.MediaType(), "image/")
	if !photo && (!selected || !textPreview(f)) {
		return nil
	}
	th := a.thread
	m := &th.media
	// Scrolling past a large file can reuse an existing local thumbnail,
	// but must not request even a thumbnail from the host until tapped.
	online := a.canTransfer(f) && (selected || wire.AttachmentSize(f.Item) <= wire.AutoMediaBytes)
	id, revision := wire.String(f.Item, "id"), attachmentRevision(f)
	fingerprint := wire.String(f.Item, "local_fingerprint")
	for i, v := range m.recent {
		if v.id != id {
			continue
		}
		if revision == "" {
			if fingerprint != "" && fingerprint != v.fingerprint {
				continue
			}
		} else if revision != v.revision && (!v.localOnly || v.fingerprint != wire.AttachmentFingerprint(f.Item, f.Image)) {
			continue
		}
		if v.localOnly && v.failed && online {
			continue
		}
		copy(m.recent[1:i+1], m.recent[:i])
		m.recent[0], v.shown = v, now
		return v
	}
	// Don't let newly visible rows under a modal consume the next slot
	// while the selected document or image is waiting for it.
	if a.reader != nil && !selected {
		return nil
	}
	local, _ := a.client.(*wire.Connection)
	fingerprint = wire.AttachmentFingerprint(f.Item, f.Image)
	if (!online && (local == nil || fingerprint == "" || th.chat.ID == "")) || !m.reserve(now, selected) {
		return nil
	}
	v := &mediaAsset{id: id, revision: revision, fingerprint: fingerprint, localOnly: !online, loading: true, shown: now}
	m.recent = append([]*mediaAsset{v}, m.recent...)
	m.loading++
	client, session := a.client.(mediaClient), th.chat.ID
	go func() {
		ctx, cancel := context.WithTimeout(th.ctx, 25*time.Second)
		defer cancel()
		var tmp bytes.Buffer
		var bitmap *ui.Bitmap
		var data []byte
		var err error
		if online {
			err = client.Attachment(ctx, session, f.Item, f.Image, photo, &tmp)
		} else {
			err = local.LocalAttachment(ctx, session, f.Item, f.Image, photo, &tmp)
		}
		if err == nil && ctx.Err() == nil {
			if photo {
				bitmap = document.Thumbnail(tmp.Bytes())
			} else if int64(tmp.Len()) == wire.AttachmentSize(f.Item) && document.ValidText(tmp.Bytes()) {
				data = tmp.Bytes()
				if data == nil {
					data = []byte{}
				}
			}
		}
		failed := err != nil || ctx.Err() != nil || photo && bitmap == nil
		a.post(th.ctx, func() {
			v.bitmap, v.data, v.failed, v.loading = bitmap, data, failed, false
			m.loading--
		})
	}()
	return v
}

// An offline page only contains public metadata. Rebind an open sheet to
// the authenticated descriptor when the same attachment reappears.
func (th *thread) liveAttachment(f inbox.Attachment) inbox.Attachment {
	id := wire.String(f.Item, "id")
	if id != "" && th.ready && attachmentRevision(f) == "" {
		for _, item := range th.items {
			for _, live := range item.Files {
				if wire.String(live.Item, "id") == id && attachmentRevision(live) != "" {
					if key := wire.String(f.Item, "local_fingerprint"); key != "" && key != wire.AttachmentFingerprint(live.Item, live.Image) {
						continue
					}
					return live
				}
			}
		}
	}
	return f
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

func (a *app) runSave(parent context.Context, state *saveState, save func(context.Context) (string, error)) {
	if state.saving || state.saved || parent.Err() != nil {
		return
	}
	state.saving, state.failed = true, false
	go func() {
		ctx, cancel := context.WithTimeout(parent, 3*time.Minute)
		defer cancel()
		path, err := save(ctx)
		a.post(parent, func() {
			state.saving, state.failed, state.saved = false, err != nil, err == nil && path != ""
		})
	}()
}

func (a *app) saveMedia(p *linkedDocument, data []byte) {
	if p.saving || p.saved || p.ctx.Err() != nil || data == nil && !a.canTransfer(*p.attachment) {
		return
	}
	client, _ := a.client.(mediaClient)
	session, f := p.source.Session, *p.attachment
	a.runSave(p.ctx, &p.saveState, func(ctx context.Context) (string, error) {
		return saveAttachment(ctx, client, session, f, data, mygo.Dialog.SaveCopy)
	})
}

func saveAttachment(ctx context.Context, client mediaClient, session string, f inbox.Attachment, data []byte, save func(string, string) (string, error)) (string, error) {
	return document.SaveCopy(ctx, attachmentName(f), func(file io.Writer) error {
		switch {
		case data != nil:
			_, err := file.Write(data)
			return err
		case client != nil:
			return client.Attachment(ctx, session, f.Item, f.Image, false, file)
		default:
			return os.ErrNotExist
		}
	}, save)
}

// Local examples never touch a camera, a filesystem picker or the host.
// Keep a single PNG for repeated insertions and save those exact bytes.
func sampleAttachment(source string) inbox.Attachment {
	name, kind := i18n.T("demo_checklist_file"), "text/markdown"
	var v *mediaAsset
	if source == "files" {
		v = &mediaAsset{data: []byte(i18n.T("demo_checklist_markdown"))}
	} else {
		name, kind = i18n.T("demo_sign_in_file"), "image/png"
		v = signInPreview()
	}
	return inbox.Attachment{Item: wire.Object{
		"id": "local-" + source, "sample": v,
		"spec": wire.Object{"name": name, "media_type": kind, "size": len(v.data)},
	}}
}

var signInPreview = sync.OnceValue(func() *mediaAsset {
	_, ribbon, _ := strings.Cut(string(markData), ">")
	ribbon, _, _ = strings.Cut(ribbon, "</svg>")
	panel := func(x int, surface, text, field string) string {
		return fmt.Sprintf(`<g transform="translate(%d 37)">
			<rect y="5" width="144" height="252" rx="21" fill="#5164AD" opacity=".12"/>
			<rect width="144" height="252" rx="21" fill="%s"/>
			<g transform="translate(53 31) scale(.30)">%s</g>
			<text font-family="sans-serif" font-size="13" x="72" y="92" text-anchor="middle" fill="%s">%s</text>
			<rect x="15" y="112" width="114" height="26" rx="8" fill="%s"/>
			<rect x="15" y="145" width="114" height="26" rx="8" fill="%s"/>
			<rect x="15" y="186" width="114" height="29" rx="10" fill="#495FEB"/>
			<text font-family="sans-serif" font-size="11" x="72" y="204" text-anchor="middle" fill="white">%s</text>
		</g>`, x, surface, ribbon, text, i18n.T("demo_sign_in_to_harbor"), field, field, i18n.T("demo_sign_in"))
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" width="360" height="326" viewBox="0 0 360 326">
		<defs><linearGradient id="bg" x1="0%" y1="0%" x2="100%" y2="100%"><stop offset="0" stop-color="#BBEDFF"/><stop offset="1" stop-color="#D5C9FF"/></linearGradient></defs>
		<rect width="360" height="326" fill="url(#bg)"/>` +
		panel(27, "#FFFFFF", "#17223D", "#F0F3F8") + panel(189, "#1C1D22", "#FFFFFF", "#33343D") + "</svg>"
	pixels := ui.MustParseSVG([]byte(svg)).Image(720, 652, nil)
	var buf bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := encoder.Encode(&buf, pixels); err != nil {
		// Keep a usable local preview even if encoding fails.
		return &mediaAsset{bitmap: ui.NewBitmap(pixels)}
	}
	return &mediaAsset{bitmap: ui.NewBitmap(pixels), data: buf.Bytes()}
})
