package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// A reader's shell stays mounted from the first loading frame through retries.
// The source toggle and metadata can arrive after the shell, independently.
func (p *linkedDocument) readingPage(c *ui.Context, format document.Format, title, info string, ready bool, fraction float32, back, body func()) {
	if !format.IsMarkup() {
		viewport.Drawer(c, title, fraction, back, func() {
			viewport.DrawerHeader(c, title, info, back)
			body()
		})
		return
	}
	document.Page(c, title, back, func() {
		t := &s.Palette
		ui.Row().Style(s.Width(s.Fill), s.Height(46), s.Shrink(0), s.Align(s.Center), s.Gap(8)).Children(func() {
			viewport.DrawerClose(c, i18n.T("common_close"), false, back)
			type heading struct{ title, info string }
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.DynamicOn(func() heading {
					p.owner.observe()
					if p.attachment != nil {
						return heading{attachmentName(*p.attachment), attachmentSize(*p.attachment)}
					}
					if p.source.ArtifactID != "" {
						return heading{publicationName(p.source), publicationInfo(p.source)}
					}
					return heading{title, info}
				}, func(h heading) {
					label(c, h.title, 17, t.Text).Style(s.Ellipsis("…"))
					if h.info != "" {
						label(c, h.info, 14, t.TextMuted).Style(s.Ellipsis("…"))
					}
				})
			})
			// A same-file jump can force Preview from Source. Toggle and View
			// must then acquire the same reader mode, even for repeated anchors.
			ui.DynamicOn(func() uint64 {
				p.owner.observe()
				return p.navigation
			}, func(uint64) {
				ui.Show(func() bool {
					if p.textReady != nil {
						return p.textReady()
					}
					p.owner.observe()
					return !p.loading && p.issue == nil && (ready || p.content.Text != "")
				}, func() { p.view.Toggle(c) })
			})
		})
		body()
	})
}

func (a *app) documentSheet(c *ui.Context, p *linkedDocument) {
	p.owner = a
	ui.OnCleanup(func() { p.textReady = nil })
	close := func() {
		if a.reader == p {
			a.back()
		}
	}
	if p.attachment != nil {
		a.mediaSheet(c, p, close)
		return
	}
	if a.pdfSheet(c, p, close) {
		return
	}
	title := publicationName(p.source)
	format := document.Type(p.source.Path, p.source.MediaType)
	if p.source.ArtifactID != "" {
		format = document.HTML
	}
	if isVisual(format) {
		a.lightboxView(c, p, title, func() visualPreview {
			a.observe()
			return visualPreview{p.content, p.loading, p.issue, a.documentSaveDisabled(p)}
		}, close, func() { a.loadDocument(p) }, func() { a.saveDocument(p) })
		return
	}
	p.readingPage(c, format, title, publicationInfo(p.source), p.content.Text != "", .87, close, func() {
		type pane struct {
			loading    bool
			failure    string
			retry      bool
			text       string
			navigation uint64
		}
		ui.DynamicOn(func() pane {
			a.observe()
			switch {
			case p.loading:
				return pane{loading: true}
			case p.issue != nil:
				message, retry := previewFailure(p.issue, format)
				return pane{failure: message, retry: retry}
			default:
				// The reader consumes Anchor once and clears it. Count explicit
				// same-file jumps, not incidental saves, connection or theme changes.
				return pane{text: p.content.Text, navigation: p.navigation}
			}
		}, func(v pane) {
			switch {
			case v.loading:
				ui.Box().Style(s.Width(s.Fill), s.Grow(1), mediaCenter).Children(func() { ui.Spinner().Style(s.Size(24)).Label(i18n.T("common_loading")) })
			case v.failure != "":
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), mediaCenter, s.Gap(12)).Children(func() {
					t := &s.Palette
					icon(c, infoIcon, 24, t.TextMuted)
					ui.Text(v.failure).Style(s.FontSize(15), s.TextColor(t.TextMuted))
					if v.retry {
						retry := i18n.T("attachment_retry_preview")
						button(ui.Box().Style(s.Height(44), mediaCenter, s.PaddingX(16), s.Radius(14), s.Background(t.Accent.Alpha(.1))), retry, a.action(func() { a.loadDocument(p) })).Children(func() { label(c, retry, 15, t.Accent) })
					}
				})
			default:
				d := p.source
				p.view.View(c, a.win, p.content, a.links(p.ctx, a.origin(d.Session, d.Turn, d.Worktree, d.Path)))
			}
		})
		ui.Show(func() bool { a.observe(); return p.showSave() }, func() {
			a.readerSave(c, p, func() bool { return !a.overview.Connected && p.source.ArtifactID == "" }, func() { a.saveDocument(p) })
		})
	})
}

func (a *app) publicationCard(c *ui.Context, d inbox.Publication) {
	t, title, info := &s.Palette, publicationName(d), publicationInfo(d)
	button(ui.Row().Style(s.Width(s.Fill), s.MinHeight(68), s.Padding(10, 14), s.Gap(11), s.Radius(17), s.Align(s.Center), s.Background(t.Surface)),
		i18n.With("attachment_preview_name", "file", title), func() { a.openDocument(d, "") }).Children(func() {
		mark := fileIcon
		if f := document.Type(d.Path, d.MediaType); f == document.Image || f == document.Vector {
			mark = photoIcon
		}
		squareIcon(c, mark, t.Accent, 40)
		ui.Column().Style(s.MinWidth(0), s.Grow(1), s.Basis(0), s.Gap(4)).Children(func() {
			label(c, title, 16, t.Text)
			if info != "" {
				label(c, info, 14, t.TextMuted)
			}
		})
		icon(c, arrow, 16, t.TextMuted)
	})
}
