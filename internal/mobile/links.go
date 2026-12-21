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
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type linkedDocument struct {
	owner             *app
	textReady         func() bool
	ctx               context.Context
	cancel            context.CancelFunc
	from              *linkedDocument
	source            document.Source
	attachment        *inbox.Attachment
	attachmentVersion uint64 // Last timeline checked for an authenticated descriptor.
	view              document.Reader
	navigation        uint64
	content           document.Content
	loading           bool
	localMiss         bool
	original          []byte // Verified attachment bytes, never a thumbnail.
	issue             error
	box               lightbox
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
		if th.ctx != nil && ctx == th.ctx {
			links.ImageMenu = func(ref string) func(*ui.Menu) {
				return func(menu *ui.Menu) {
					if a.thread == th && a.transcriptVisible() && th.ctx.Err() == nil {
						if file, ok := th.referencedImage(o, ref); ok {
							a.imageActions(file)(menu)
						}
					}
				}
			}
		}
	}
	return links
}

func (th *thread) referencedImage(o document.Origin, ref string) (inbox.Attachment, bool) {
	if th == nil || o.Session != th.chat.ID || o.Turn == "" || ref == "" {
		return inbox.Attachment{}, false
	}
	for _, m := range th.items {
		if m.Turn != o.Turn {
			continue
		}
		for _, f := range m.Files {
			if f.Reference == ref {
				return f, true
			}
		}
	}
	return inbox.Attachment{}, false
}

func (a *app) openLink(c *ui.Context, o document.Origin, raw string) {
	defer a.changed()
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
				a.changed()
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
		if file, ok := a.thread.referencedImage(o, target.Image); ok {
			a.openMedia(file, o.Turn, o.Worktree)
			return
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
			p.navigation++
		}
		return true
	}
	return false
}

func (a *app) openDocument(d document.Source, anchor string) {
	// The resource browser can call OpenPreview outside the app's handlers.
	defer a.changed()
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
	if a.reader != p || p.loading || p.ctx.Err() != nil {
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

func (a *app) documentSaveDisabled(p *linkedDocument) bool {
	return !a.overview.Connected || p.loading || errors.Is(p.issue, wire.ErrFileChanged) || p.source.Size > wire.MaxAttachmentBytes
}

func (p *linkedDocument) showSave() bool {
	return !p.loading && !errors.Is(p.issue, wire.ErrFileChanged) && (p.source.ArtifactID != "" && p.issue == nil || p.source.Path != "" && p.source.Size <= wire.MaxAttachmentBytes)
}

func previewFailure(issue error, format document.Format) (string, bool) {
	switch {
	case errors.Is(issue, wire.ErrFileChanged):
		return i18n.T("file_changed_remotely"), false
	case errors.Is(issue, document.ErrPreviewTooLarge):
		return format.LimitMessage(), !errors.Is(issue, document.ErrUnavailable)
	case errors.Is(issue, document.ErrUnavailable):
		return i18n.T("attachment_preview_unavailable"), false
	default:
		return i18n.T("attachment_preview_failed"), true
	}
}

// PDF handoff and Save a copy must use the same captured file revision.
func downloadDocument(ctx context.Context, client wire.Client, d document.Source, w io.Writer) (string, error) {
	desc, err := wire.DownloadPublished(ctx, client, d.Session, d.Worktree, d.Path, d.FileRevision, wire.MaxAttachmentBytes, w)
	if err != nil {
		return "", err
	}
	return wire.String(desc, "revision"), nil
}

// Save an authenticated original. A rendered bitmap or truncated preview
// must never be written as the source file.
func (a *app) saveDocument(p *linkedDocument) {
	if a.reader != p || p.ctx.Err() != nil {
		return
	}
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
			_, err := downloadDocument(ctx, client, d, w)
			return err
		}, mygo.Dialog.SaveCopy)
	})
}
