package document

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type readerState struct {
	mode           *ui.Signal[bool]
	scroll, source *ui.ScrollState
	lines          *ui.ListElement[int, int]
}

// Page keeps navigation with the caller while the safe area changes in place.
func Page(c *ui.Context, title string, back, body func()) {
	ui.Overlay(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Insets(0), s.Background(s.Palette.Background), s.Gap(8), s.Padding(func() s.Edges {
			in := c.SafeArea().Get()
			return s.Pad(in.Top+4, in.Right+12, in.Bottom+10, in.Left+12)
		})).Modal().Role(ui.RoleDialog).Label(title).OverlayShortcut(0, ui.KeyEscape, back).Children(body)
	})
}

// The caller can choose a mode before mounting or returning to this reader.
func (r *Reader) sourceMode() *ui.Signal[bool] {
	if r.mode == nil || r.mode.Peek() != r.ShowSource {
		r.mode = ui.NewSignal(r.ShowSource)
	}
	return r.mode
}

func (r *Reader) Toggle(_ *ui.Context) {
	mode := r.sourceMode()
	title := func() string { return toggleTitle(mode.Get()) }
	ui.Box().Key("source-toggle").Style(s.Height(44), s.MinWidth(44), s.Shrink(0), s.Align(s.Center), s.Justify(s.Center)).Role(ui.RoleButton).Label(title).
		OnClick(func() {
			r.ShowSource = !mode.Peek()
			mode.Set(r.ShowSource)
		}).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.TextColor(s.Palette.Accent))
	})
}

func (r *Reader) sourceView(c *ui.Context, text string) {
	if r.source == nil {
		r.source = ui.NewScrollState()
	}
	lines, _ := SplitSource(text)
	viewport.Frame(c).Key("source").Children(func() {
		rows := make([]int, len(lines))
		for i := range rows {
			rows[i] = i
		}
		r.lines = ui.List(rows, func(i int) int { return i }, func(i int, _ ui.ListRow) {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 16), s.MinHeight(23)).Children(func() {
				ui.Text(lines[i]).Style(s.Font("monospace"), s.FontSize(15), s.FixedLineHeight(23), s.TextColor(s.Palette.Text)).Selectable()
			})
		})
		ui.OnCleanup(func() { r.lines = nil })
		viewport.Surface(c, r.lines.Element, r.source, 0).Style(s.Size(s.Fill)).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3))
	})
}

// ViewWithSource only switches the reading pane. In particular a search hit
// may show HTML source first without creating a web view until Preview.
func (r *Reader) ViewWithSource(c *ui.Context, window *mygo.Window, body Content, links Links, source func()) {
	mode := r.sourceMode()
	if body.Format == HTML && body.Text != "" {
		opened := ui.NewSignal(!mode.Peek())
		ui.Watch(mode.Get, func(showSource, _ bool) {
			if !showSource {
				opened.Set(true)
			}
		})
		ui.Show(mode, source)
		ui.Show(opened, func() {
			viewport.Frame(c).Key("preview").Hidden(mode).Children(func() { HTMLView(c, window, body.Text) })
		})
		return
	}
	ui.Show(mode, source, func() {
		viewport.Frame(c).Key("preview").Children(func() {
			switch {
			case body.Bitmap != nil:
				ui.Image(body.Bitmap).Fit(ui.Contain).Style(s.Size(s.Fill))
			case body.Vector != nil:
				ui.Icon(body.Vector).Style(s.Size(s.Fill))
			case body.Text == "":
				ui.Box().Style(s.Size(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text(i18n.T("attachment_empty_file")).Style(s.TextColor(s.Palette.TextMuted)) })
			default:
				r.textView(c, body, links)
			}
		})
	})
}

func (r *Reader) textView(c *ui.Context, body Content, links Links) {
	if r.scroll == nil {
		r.scroll = ui.NewScrollState()
	}
	viewport.Surface(c, ui.ScrollView(), r.scroll, 0).Style(s.Size(s.Fill)).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3)).Children(func() {
		col := ui.Column().Style(s.Width(s.Fill), s.Padding(16))
		col.Children(func() {
			if body.Format != Markdown {
				ui.Text(body.Text).Style(s.Font("monospace"), s.FontSize(15), s.LineHeight(1.5), s.TextColor(s.Palette.Text)).Selectable()
				return
			}
			// The reader fixes the type size and radius. Palette tokens repaint
			// in place, so only a new font requires a new Markdown layout.
			opts := links.markdown(c, readerTheme)
			ui.DynamicOn(func() string { return c.Theme().Font }, func(string) {
				md := markdown.View(body.Text, opts)
				if r.Anchor != "" {
					md.ScrollToAnchor(r.Anchor)
					r.Anchor = ""
				}
			})
		})
	})
}
