//go:build !mygo1

package document

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type viewColor = ui.Color

func watchTheme(c *ui.Context, apply func(*ui.Theme)) { apply(c.Theme()) }

func mountState[T any](slot ui.Element, key string) *T {
	return ui.Local(slot, key, func() (v T) { return })
}
func onUnmount(slot ui.Element, close func()) { slot.OnUnmount(close) }
func webSlot(c *ui.Context) ui.Element        { return ui.Box(c).Fill().Clip() }
func showWebView(c *ui.Context, view *mygo.WebView) {
	if view != nil {
		ui.WebView(c, view).Fill()
		return
	}
	ui.Column(c).Fill().Center().Padding(16).Children(func() { ui.Text(c, i18n.T("attachment_preview_failed")).TextColor(c.Theme().TextMuted).FontSize(15) })
}

func movieFailure(_ *ui.Context, window *mygo.Window, _ ui.Element, _ *moviePlayer) func() {
	return window.Invalidate
}

func (l Links) bindImages(_ *ui.Context, o, images *markdown.Options) {
	o.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		// In unpatched 0.11 the inner rich text intercepts a link's tap.
		// A standalone plain link can use the native link as its text node.
		if d.Block(i).Kind == parser.Paragraph && o.OnLink != nil {
			in := d.Inlines(i)
			if len(in) == 2 && in[0].Kind == parser.Link && !in[0].Pending && in[0].Next == 2 && in[1].Kind == parser.Text {
				link := in[0]
				el := ui.Link(c, in[1].Text, "").AlignSelf(ui.Start).TextColor(o.Theme.Link)
				if link.Title != "" {
					el.Tooltip(link.Title)
				} else if !link.Auto && !strings.HasPrefix(link.Dest, "#") {
					el.Tooltip(link.Dest)
				}
				el.OnClick(func() { o.OnLink(link.Dest) })
				return true
			}
		}
		return l.imageBlock(c, images, d, i)
	}
}
func anchorLink(o *markdown.Options) func(string) {
	return func(name string) {
		o.Anchor = name
		o.AnchorVersion++
	}
}
func imageRow(c *ui.Context, gap float32) ui.Element {
	return ui.Row(c).Wrap().Gap(gap).AlignSelf(ui.Stretch)
}
func imageView(c *ui.Context, text string, o *markdown.Options) ui.Element {
	return markdown.View(c, text, o).MaxWidthPercent(100)
}
