package document

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Reader belongs to a single document. Returning from a nested link
// restores the reading position without reapplying the initial anchor.
type Reader struct {
	Anchor     string
	ShowSource bool
	scroll     ui.ScrollState
	source     ui.ListState
}

// View keeps the scroll region between the fixed title and any action bar.
func (r *Reader) View(c *ui.Context, window *mygo.Window, body Content, links Links) {
	r.ViewWithSource(c, window, body, links, func() { r.sourceView(c, body.Text) })
}

// ViewWithSource lets the file browser keep its numbered, highlighted search
// results. An already opened HTML page stays mounted while viewing its source;
// opening a search hit directly in source mode must not execute the page.
func (r *Reader) ViewWithSource(c *ui.Context, window *mygo.Window, body Content, links Links, source func()) {
	if r.ShowSource {
		source()
		if body.Format != HTML {
			return
		}
	}
	frame := viewport.Frame(c.Key("preview")).Hidden(r.ShowSource)
	frame.Children(func() {
		switch {
		case body.Bitmap != nil:
			ui.Image(c, body.Bitmap).Fill().Fit(ui.Contain)
		case body.Vector != nil:
			ui.Icon(c, body.Vector).Fill()
		case body.Text == "":
			ui.Box(c).Fill().Center().Children(func() { ui.Text(c, i18n.T("attachment_empty_file")).TextColor(c.Theme().TextMuted) })
		case body.Format == HTML:
			opened := ui.Local(frame, "opened", func() bool { return false })
			if !r.ShowSource || *opened {
				*opened = true
				HTMLView(c, window, body.Text)
			}
		default:
			viewport.Surface(c, ui.Scroll(c), &r.scroll, 0).Fill().Scrollbars(true).ScrollbarInsets(14, 3).Children(func() {
				col := ui.Column(c).FillWidth().Padding(16)
				col.Children(func() {
					if body.Format == Markdown {
						r.markdown(c, col, links, body.Text)
					} else {
						ui.Text(c, body.Text).Font("monospace").FontSize(15).LineHeight(1.5).TextColor(c.Theme().Text).Selectable()
					}
				})
			})
		}
	})
}

func (r *Reader) markdown(c *ui.Context, col ui.Element, links Links, text string) {
	opts := links.Markdown(c, col)
	t, theme := c.Theme(), opts.Theme
	theme.FontSize = 15
	theme.Text = t.TextMuted
	theme.Code, theme.Link = t.Text, t.Accent
	theme.CodeSize = .93
	theme.LineHeight = 1.55
	theme.BlockSpacing = .9
	theme.CodeBlockRadius = 14
	theme.CodeBlockBackground = t.TextMuted.Alpha(.08)
	for i := range theme.Headings {
		theme.Headings[i].Color = t.Text
		theme.Headings[i].Size = []float32{1.65, 1.23, 1.12, 1.06, 1, 1}[i]
		theme.Headings[i].Rule = false
	}
	if r.Anchor != "" {
		opts.Anchor, r.Anchor = r.Anchor, ""
		opts.AnchorVersion++
	}
	markdown.View(c, text, opts).Selectable()
}
