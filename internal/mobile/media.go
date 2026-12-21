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
	if th.locked() || th.pending != nil || a.currentChat().ReadOnly {
		return
	}
	th.menu, th.issue = "", ""
	if th.attachmentCount() >= inbox.MaxAttachments {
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
	if d.retired && !d.attaching {
		return
	}
	d.attaching = false
	if d.retired {
		a.retiringDrafts--
		if item != nil {
			a.discardStaged(d, inbox.Attachment{Item: item})
		}
		return
	}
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
	a.discardStaged(d, file)
}

func (a *app) discardStaged(d *composer, file inbox.Attachment) {
	if a.demo != nil || a.client == nil {
		return
	}
	client, host, retiring := a.client, a.host, d.retired
	if retiring {
		a.retiringDrafts++
	}
	go func() {
		ctx, cancel := context.WithTimeout(host, 15*time.Second)
		defer cancel()
		err := wire.Discard(ctx, client, file.Item)
		if retiring || err != nil {
			a.post(host, func() {
				if retiring {
					a.retiringDrafts--
					a.finishFailure()
				} else if !d.retired && d.issue == "" {
					d.issue = i18n.T("attachment_cleanup_unconfirmed")
				}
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
	recent    []*mediaAsset
	loading   int
	exporting bool
	version   uint64 // Completed transfers and explicit retries, independent of slot count.
}

func (a *app) openMedia(f inbox.Attachment, turn, tree string) {
	th := a.thread
	if th == nil || th.ctx.Err() != nil {
		return
	}
	d := document.Source{Session: th.chat.ID, Turn: turn, Worktree: cmp.Or(tree, th.chat.Worktree)}
	if p := a.pushReader(th.ctx, d); p != nil {
		f = th.liveAttachment(f)
		p.attachment, p.attachmentVersion = &f, th.timelineVersion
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

// Read-only lookup for the initial frame. Only the posted action promotes a hit.
func (a *app) cachedMedia(f inbox.Attachment, online bool) (*mediaAsset, int) {
	if a.demo != nil {
		v, _ := f.Item["sample"].(*mediaAsset)
		return v, -1
	}
	if a.thread == nil {
		return nil, -1
	}
	m := &a.thread.media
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
		return v, i
	}
	return nil, -1
}

func (a *app) mediaAsset(now time.Time, f inbox.Attachment, selected bool) *mediaAsset {
	photo := strings.HasPrefix(f.MediaType(), "image/")
	if a.demo == nil && !photo && (!selected || !textPreview(f)) {
		return nil
	}
	// Scrolling past a large file can reuse an existing local thumbnail,
	// but must not request even a thumbnail from the host until tapped.
	online := a.canTransfer(f) && (selected || wire.AttachmentSize(f.Item) <= wire.AutoMediaBytes)
	th := a.thread
	if v, i := a.cachedMedia(f, online); v != nil || a.demo != nil {
		if i >= 0 {
			m := &th.media
			copy(m.recent[1:i+1], m.recent[:i])
			m.recent[0], v.shown = v, now
		}
		return v
	}
	m := &th.media
	// Don't let newly visible rows under a modal consume the next slot
	// while the selected document or image is waiting for it.
	if a.reader != nil && !selected {
		return nil
	}
	local, _ := a.client.(*wire.Connection)
	id, revision := wire.String(f.Item, "id"), attachmentRevision(f)
	fingerprint := wire.AttachmentFingerprint(f.Item, f.Image)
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
			m.version++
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
	if a.reader != p || p.saving || p.saved || p.ctx.Err() != nil || data == nil && !a.canTransfer(*p.attachment) {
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
