package mobile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type linkedDocument struct {
	ctx        context.Context
	cancel     context.CancelFunc
	from       *linkedDocument
	source     document.Source
	attachment *inbox.Attachment
	view       document.Reader
	content    document.Content
	loading    bool
	localMiss  bool
	original   []byte // Verified attachment bytes, never a thumbnail.
	issue      error
	box        lightbox
	saveState
}

func (a *app) origin(session, turn, tree, name string) document.Origin {
	origin := document.Origin{Session: session, Turn: turn, Worktree: tree, Path: name}
	if tree != "" {
		for _, item := range a.overview.Worktrees {
			if item["id"] == tree {
				origin.Root = wire.String(item, "path")
				break
			}
		}
	}
	return origin
}

func (a *app) links(ctx context.Context, o document.Origin) document.Links {
	links := document.Links{Context: ctx, Client: a.client, Origin: o, Open: a.openLink}
	if th := a.thread; th != nil && o.Session == th.chat.ID && o.Turn != "" {
		links.Published = th.turnPublications(o.Turn)
	}
	return links
}

func (a *app) openLink(c *ui.Context, o document.Origin, raw string) {
	links := a.links(a.host, o)
	target, ok := links.Resolve(raw)
	if !ok || a.host == nil || a.host.Err() != nil {
		a.alerts.toast = i18n.T("common_link_failed")
		return
	}
	switch {
	case target.Web != "":
		host := a.host
		c.OpenURLThen(target.Web, func(err error) {
			if err != nil && host.Err() == nil {
				a.alerts.toast = i18n.T("common_link_failed")
			}
		})
		return
	case target.Task != 0 || target.Session != "":
		if target.Session != "" {
			for _, ch := range a.overview.Chats {
				if ch.ID == target.Session {
					a.closePanels()
					a.jumpChat(ch.ID)
					return
				}
			}
		}
		if a.demo == nil {
			a.push("tasks", wire.Object{"openTask": target.Task, "openSession": target.Session})
			return
		}
	case target.File.Path != "":
		a.openDocument(target.File, target.Anchor)
		return
	case target.Artifact != "":
		a.openDocument(links.Artifact(target.Artifact), "")
		return
	case target.Image != "":
		if th := a.thread; th != nil && o.Session == th.chat.ID {
			for _, m := range th.items {
				if o.Turn == "" || o.Turn != m.Turn {
					continue
				}
				for _, f := range m.Files {
					if f.Reference == target.Image {
						a.openMedia(f, o.Turn, o.Worktree)
						return
					}
				}
			}
		}
	}
	a.alerts.toast = i18n.T("common_link_failed")
}

func (a *app) dismissDocument() {
	if p := a.reader; p != nil {
		p.cancel()
		a.reader = p.from
	}
}

func (a *app) closeDocuments() {
	for a.reader != nil {
		a.dismissDocument()
	}
}

// Follow a link back to an open file without stacking a second copy.
// A different published revision must still be checked with the host.
func (a *app) resumeDocument(d document.Source, anchor string) bool {
	for p := a.reader; p != nil; p = p.from {
		src := p.source
		if src.Session != d.Session || p.ctx.Err() != nil {
			continue
		}
		if d.ArtifactID != "" {
			if d.ArtifactID != src.ArtifactID || d.Revision != src.Revision || d.Turn != src.Turn {
				continue
			}
		} else if d.Worktree != src.Worktree || d.Path == "" || d.Path != src.Path ||
			d.FileRevision != "" && d.FileRevision != src.FileRevision {
			continue
		}
		for a.reader != p {
			a.dismissDocument()
		}
		p.view.Anchor = anchor
		if anchor != "" {
			p.view.ShowSource = false
		}
		return true
	}
	return false
}

func (a *app) openDocument(d document.Source, anchor string) {
	ctx := a.host
	if a.panel != nil {
		ctx = a.panel.ctx
	} else if a.thread != nil {
		ctx = a.thread.ctx
		if d.Session != "" && d.Session != a.thread.chat.ID {
			a.alerts.toast = i18n.T("common_link_failed")
			return
		}
	}
	if ctx == nil || ctx.Err() != nil || a.client == nil || !a.overview.Connected {
		a.alerts.toast = i18n.T("attachment_not_available_offline")
		return
	}
	if d.ArtifactID == "" {
		location, ok := a.origin(d.Session, d.Turn, d.Worktree, "").File(d.Path)
		if !ok {
			a.alerts.toast = i18n.T("common_link_failed")
			return
		}
		d.Path = location.Path
		d.Name = cmp.Or(d.Name, path.Base(d.Path))
	}
	if a.resumeDocument(d, anchor) {
		return
	}
	if p := a.pushReader(ctx, d); p != nil {
		p.view.Anchor = anchor
		if d.ArtifactID != "" || !isPDF(d.Path, d.MediaType) && !isPDF(d.Name, "") {
			a.loadDocument(p)
		}
	}
}

// All previews share the same back stack, including images opened from a
// published document. Returning to a parent keeps its view and scroll state.
func (a *app) pushReader(ctx context.Context, d document.Source) *linkedDocument {
	depth := 0
	for prior := a.reader; prior != nil; prior = prior.from {
		depth++
		if depth >= 4 {
			a.alerts.toast = i18n.T("common_link_failed")
			return nil
		}
	}
	child, cancel := context.WithCancel(ctx)
	p := &linkedDocument{ctx: child, cancel: cancel, from: a.reader, source: d}
	a.reader = p
	return p
}

func (a *app) loadDocument(p *linkedDocument) {
	if p.loading || p.ctx.Err() != nil {
		return
	}
	p.loading, p.issue = true, nil
	client, source := a.client, p.source
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 30*time.Second)
		defer cancel()
		var content document.Content
		var err error
		if source.ArtifactID != "" && source.Turn == "" && source.Revision == 0 {
			source, err = document.LookupArtifact(ctx, client, source.Session, source.ArtifactID)
		}
		if err == nil {
			content, err = document.Read(ctx, client, source)
		}
		a.post(p.ctx, func() {
			p.loading, p.issue, p.content = false, err, content
			if source.ArtifactID != "" && source.Revision != 0 {
				p.source = source
			}
			if err == nil && content.FileRevision != "" {
				// Pin a plain link to the bytes that actually reached the preview.
				p.source.FileRevision = content.FileRevision
			}
		})
	}()
}

func publicationName(d document.Source) string {
	name := strings.TrimSpace(d.Name)
	if name == "" && d.Path != "" {
		name = path.Base(d.Path)
	}
	return cmp.Or(name, i18n.T("attachment_title"))
}

func publicationInfo(d document.Source) string {
	parts := []string{}
	if d.ArtifactID != "" && d.Revision != 0 {
		parts = append(parts, "HTML", fmt.Sprintf("v%d", d.Revision))
	}
	if d.Size > 0 {
		parts = append(parts, fileSize(d.Size))
	}
	return strings.Join(parts, "  ")
}

// Markup gets a full reading page, including while the document is loading.
// Other attachments keep their existing drawers and actions.
func (p *linkedDocument) readingPage(c *ui.Context, format document.Format, title, info string, ready bool, fraction float32, back, body func()) {
	if !format.IsMarkup() {
		viewport.Drawer(c, title, fraction, back, func() {
			viewport.DrawerHeader(c, title, info, back)
			body()
		})
		return
	}
	document.Page(c, title, back, func() {
		t := c.Theme()
		ui.Row(c).FillWidth().Height(46).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			viewport.DrawerClose(c, i18n.T("common_close"), false, back)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
				label(c, title, 17, t.Text).Ellipsis("…")
				if info != "" {
					label(c, info, 14, t.TextMuted).Ellipsis("…")
				}
			})
			if ready {
				p.view.Toggle(c)
			}
		})
		body()
	})
}

func (a *app) documentSheet(c *ui.Context, p *linkedDocument) {
	close := func() {
		if a.reader == p {
			a.back()
		}
	}
	if p.attachment != nil {
		a.mediaSheet(c.Key(p), p, close)
		return
	}
	if a.pdfSheet(c.Key(p), p, close) {
		return
	}
	title := publicationName(p.source)
	if p.source.ArtifactID == "" && isVisual(document.Type(p.source.Path, p.source.MediaType)) {
		a.lightboxView(c.Key(p), p, title, p.content, p.loading, p.issue, close, func() { a.loadDocument(p) }, !a.overview.Connected || p.loading || errors.Is(p.issue, wire.ErrFileChanged) || p.source.Size > wire.MaxAttachmentBytes, func() { a.saveDocument(p) })
		return
	}
	format := document.Type(p.source.Path, p.source.MediaType)
	if p.source.ArtifactID != "" {
		format = document.HTML
	}
	p.readingPage(c.Key(p), format, title, publicationInfo(p.source), p.content.Text != "", .87, close, func() {
		switch {
		case p.loading:
			ui.Box(c).FillWidth().Grow(1).Center().Children(func() { ui.Spinner(c).Size(24, 24).Label(i18n.T("common_loading")) })
		case p.issue != nil:
			ui.Column(c).FillWidth().Grow(1).Center().Gap(12).Children(func() {
				t := c.Theme()
				icon(c, infoIcon, 24, t.TextMuted)
				message := i18n.T("attachment_preview_failed")
				switch {
				case errors.Is(p.issue, wire.ErrFileChanged):
					message = i18n.T("file_changed_remotely")
				case errors.Is(p.issue, document.ErrPreviewTooLarge):
					message = format.LimitMessage()
				case errors.Is(p.issue, document.ErrUnavailable):
					message = i18n.T("attachment_preview_unavailable")
				}
				ui.Text(c, message).FontSize(15).TextColor(t.TextMuted)
				if !errors.Is(p.issue, wire.ErrFileChanged) && !errors.Is(p.issue, document.ErrUnavailable) {
					retry := i18n.T("attachment_retry_preview")
					button(ui.Box(c).Height(44).Center().PaddingX(16).Radius(14).Background(t.Accent.Alpha(.1)), retry, func() { a.loadDocument(p) }).Children(func() { label(c, retry, 15, t.Accent) })
				}
			})
		default:
			d := p.source
			p.view.View(c, a.win, p.content, a.links(p.ctx, a.origin(d.Session, d.Turn, d.Worktree, d.Path)))
		}
		if !p.loading && !errors.Is(p.issue, wire.ErrFileChanged) && (p.source.ArtifactID != "" && p.issue == nil || p.source.Path != "" && p.source.Size <= wire.MaxAttachmentBytes) {
			p.saveState.button(c, !a.overview.Connected && p.source.ArtifactID == "", func() { a.saveDocument(p) })
		}
	})
}

// Save an authenticated original. A rendered bitmap or truncated preview
// must never be written as the source file.
func (a *app) saveDocument(p *linkedDocument) {
	d, client, source := p.source, a.client, p.content.Text
	name := publicationName(d)
	if d.ArtifactID != "" {
		if source == "" {
			return
		}
		if ext := strings.ToLower(path.Ext(name)); ext != ".html" && ext != ".htm" {
			name += ".html"
		}
	} else if client == nil || !a.overview.Connected {
		return
	}
	a.runSave(p.ctx, &p.saveState, func(ctx context.Context) (string, error) {
		return document.SaveCopy(ctx, name, func(w io.Writer) error {
			if d.ArtifactID != "" {
				_, err := io.WriteString(w, source)
				return err
			}
			_, err := wire.DownloadPublished(ctx, client, d.Session, d.Worktree, d.Path, d.FileRevision, wire.MaxAttachmentBytes, w)
			return err
		}, mygo.Dialog.SaveCopy)
	})
}

func (a *app) publicationCard(c *ui.Context, d inbox.Publication) {
	t, title, info := c.Theme(), publicationName(d), publicationInfo(d)
	button(ui.Row(c).FillWidth().MinHeight(68).Padding(10, 14).Gap(11).Radius(17).AlignItems(ui.Center).Background(t.Surface),
		i18n.With("attachment_preview_name", "file", title), func() { a.openDocument(d, "") }).Children(func() {
		mark := fileIcon
		if f := document.Type(d.Path, d.MediaType); f == document.Image || f == document.Vector {
			mark = photoIcon
		}
		squareIcon(c, mark, t.Accent, 40)
		ui.Column(c).MinWidth(0).Grow(1).Basis(0).Gap(4).Children(func() {
			label(c, title, 16, t.Text)
			if info != "" {
				label(c, info, 14, t.TextMuted)
			}
		})
		icon(c, arrow, 16, t.TextMuted)
	})
}
