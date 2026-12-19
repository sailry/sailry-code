//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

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
		a.lightboxView(c.Key(p), p, title, p.content, p.loading, p.issue, close, func() { a.loadDocument(p) }, a.documentSaveDisabled(p), func() { a.saveDocument(p) })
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
				message, canRetry := previewFailure(p.issue, format)
				ui.Text(c, message).FontSize(15).TextColor(t.TextMuted)
				if canRetry {
					retry := i18n.T("attachment_retry_preview")
					button(ui.Box(c).Height(44).Center().PaddingX(16).Radius(14).Background(t.Accent.Alpha(.1)), retry, func() { a.loadDocument(p) }).Children(func() { label(c, retry, 15, t.Accent) })
				}
			})
		default:
			d := p.source
			p.view.View(c, a.win, p.content, a.links(p.ctx, a.origin(d.Session, d.Turn, d.Worktree, d.Path)))
		}
		if p.showSave() {
			p.saveState.button(c, !a.overview.Connected && p.source.ArtifactID == "", func() { a.saveDocument(p) })
		}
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
