//go:build !mygo1

package document

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type readerState struct {
	scroll ui.ScrollState
	source ui.ListState
}

// Page covers the current screen without replacing its navigation owner.
// Back therefore still goes through the caller's edit and nesting guards.
func Page(c *ui.Context, title string, back, body func()) {
	top, right, bottom, left := c.SafeArea()
	ui.Overlay(c, func() {
		page := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().Role(ui.RoleDialog).Label(title).
			Background(c.Theme().Background).Padding(top+4, right+12, bottom+10, left+12).Gap(8)
		if page.OverlayShortcut(0, ui.KeyEscape) {
			back()
			return
		}
		page.Children(body)
	})
}

func (r *Reader) Toggle(c *ui.Context) {
	title := toggleTitle(r.ShowSource)
	ui.Box(c.Key("source-toggle")).Height(44).MinWidth(44).Shrink(0).Center().Role(ui.RoleButton).Label(title).
		OnClick(func() { r.ShowSource = !r.ShowSource }).Children(func() {
		ui.Text(c, title).FontSize(15).TextColor(c.Theme().Accent)
	})
}

func (r *Reader) sourceView(c *ui.Context, text string) {
	frame := viewport.Frame(c.Key("source"))
	lines := ui.Local(frame, "lines", func() []string {
		chunks, _ := SplitSource(text)
		return chunks
	})
	frame.Children(func() {
		viewport.List(c, &r.source, len(*lines), func(i int) {
			ui.Column(c).FillWidth().PaddingX(16).MinHeight(23).Children(func() {
				ui.Text(c, (*lines)[i]).Font("monospace").FontSize(15).FixedLineHeight(23).TextColor(c.Theme().Text).Selectable()
			})
		}).Fill().Clip().Scrollbars(true).ScrollbarInsets(14, 3)
	})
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
						opts := links.Markdown(c, col)
						readerTheme(c.Theme(), opts.Theme)
						if r.Anchor != "" {
							opts.Anchor, r.Anchor = r.Anchor, ""
							opts.AnchorVersion++
						}
						markdown.View(c, body.Text, opts).Selectable()
					} else {
						ui.Text(c, body.Text).Font("monospace").FontSize(15).LineHeight(1.5).TextColor(c.Theme().Text).Selectable()
					}
				})
			})
		}
	})
}
