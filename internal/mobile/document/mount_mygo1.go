//go:build mygo1

package document

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type viewColor = s.Color

func watchTheme(c *ui.Context, apply func(*ui.Theme)) {
	ui.Watch(c.Theme, func(theme, _ *ui.Theme) { apply(theme) })
}

// Components run once per mount. The current branch owns cleanup, not a frame key.
func mountState[T any](ui.Element, string) *T { return new(T) }
func onUnmount(_ ui.Element, close func())    { ui.OnCleanup(close) }
func webSlot(*ui.Context) ui.Element          { return ui.Box().Style(s.Size(s.Fill), s.Overflow(s.Clip)) }
func showWebView(_ *ui.Context, view *mygo.WebView) {
	if view != nil {
		ui.WebView(view).Style(s.Size(s.Fill))
		return
	}
	ui.Column().Style(s.Size(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(16)).Children(func() {
		ui.Text(i18n.T("attachment_preview_failed")).Style(s.TextColor(s.Palette.TextMuted), s.FontSize(15))
	})
}

// A failed native player must release its resources and show a fallback even
// when nothing in its parent changes. Callbacks may arrive from movieUpdates.
func movieFailure(c *ui.Context, _ *mygo.Window, slot ui.Element, state *moviePlayer) func() {
	failed := ui.NewSignal(false)
	slot.Hidden(failed)
	ui.Show(failed, func() {
		state.close()
		showWebView(c, nil)
	})
	return func() {
		c.Post(func() {
			if slot.Valid() {
				failed.Set(true)
			}
		})
	}
}

func (l Links) bindImages(c *ui.Context, o, images *markdown.Options) {
	o.Block = func(d *parser.Document, i int) bool { return l.imageBlock(c, images, d, i) }
}
func anchorLink(o *markdown.Options) func(string) {
	anchor := ui.NewSignal("")
	o.Anchor = anchor.Get
	return func(name string) {
		// Both spellings name the same heading. A repeat tap must also scroll.
		if name == anchor.Peek() {
			name = "#" + name
		}
		anchor.Set(name)
	}
}
func imageRow(_ *ui.Context, gap float32) ui.Element {
	return ui.Row().Style(s.Wrap(true), s.Gap(gap), s.AlignSelf(s.Stretch))
}
func imageView(_ *ui.Context, text string, o *markdown.Options) ui.Element {
	return markdown.View(text, o).Style(s.MaxWidth(s.Percent(100)))
}
