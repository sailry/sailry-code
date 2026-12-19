//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type artifactScroll = *ui.ScrollState

func (a *app) artifactList(c *ui.Context) {
	th := a.thread
	ui.DynamicOn(func() *artifactsPage {
		a.observe()
		return th.artifacts
	}, func(page *artifactsPage) {
		if page == nil {
			return
		}
		if page.scroll == nil {
			page.scroll = ui.NewScrollState()
		}
		t := &s.Palette
		ui.Show(func() bool { a.observe(); return page.loading }, func() {
			ui.Spinner().Style(s.Size(20), s.AlignSelf(s.Center), s.TextColor(t.Accent)).Label(i18n.T("common_loading"))
		})
		ui.Show(func() bool { a.observe(); return page.failed }, func() {
			action := i18n.T("common_retry")
			ui.Row().Style(s.MinHeight(44), s.Gap(12), s.Align(s.Center)).Children(func() {
				ui.Text(i18n.T("chat_artifacts_failed")).Style(s.Grow(1), s.Basis(0), s.FontSize(14), s.TextColor(t.TextMuted))
				button(ui.Box().Style(s.Height(44), s.PaddingX(12), mediaCenter), action, a.action(a.showArtifacts)).Children(func() { label(c, action, 15, t.Accent) })
			})
		})
		ui.Show(func() bool { a.observe(); return !page.loading && !page.failed && len(page.items) == 0 }, func() {
			ui.Column().Style(s.Size(s.Fill), mediaCenter, s.Gap(12)).Children(func() {
				icon(c, fileIcon, 36, t.TextMuted)
				label(c, i18n.T("chat_artifacts_empty"), 16, t.TextMuted)
			})
		})
		// The catalog replaces the snapshot, sometimes without changing its length.
		ui.DynamicOn(func() *inbox.Publication {
			a.observe()
			if len(page.items) == 0 {
				return nil
			}
			return &page.items[0]
		}, func(first *inbox.Publication) {
			if first == nil {
				return
			}
			items := page.items
			viewport.CardList(c, page.scroll, len(items), func(i int) {
				ui.Column().Style(s.Width(s.Fill), s.PaddingBottom(8)).Children(func() { a.publicationCard(c, items[i]) })
			})
		})
	})
}
