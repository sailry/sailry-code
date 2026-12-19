//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type artifactScroll = ui.ListState

func (a *app) artifactList(c *ui.Context) {
	s, t := a.thread.artifacts, c.Theme()
	if s == nil {
		return
	}
	if s.loading {
		ui.Spinner(c).Size(20, 20).AlignSelf(ui.Center).TextColor(t.Accent).Label(i18n.T("common_loading"))
	}
	if s.failed {
		action := i18n.T("common_retry")
		ui.Row(c).MinHeight(44).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T("chat_artifacts_failed")).Grow(1).Basis(0).FontSize(14).TextColor(t.TextMuted)
			button(ui.Box(c).Height(44).PaddingX(12).Center(), action, a.showArtifacts).Children(func() { label(c, action, 15, t.Accent) })
		})
	}
	if len(s.items) == 0 {
		if !s.loading && !s.failed {
			ui.Column(c).Fill().Center().Gap(12).Children(func() {
				icon(c, fileIcon, 36, t.TextMuted)
				label(c, i18n.T("chat_artifacts_empty"), 16, t.TextMuted)
			})
		}
		return
	}
	viewport.CardList(c, &s.scroll, len(s.items), func(i int) {
		ui.Column(c.Key(i)).FillWidth().PaddingBottom(8).Children(func() { a.publicationCard(c, s.items[i]) })
	})
}
