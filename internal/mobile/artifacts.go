package mobile

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type artifactsPage struct {
	cancel          context.CancelFunc
	items           []inbox.Publication
	loading, failed bool
	scroll          ui.ListState
}

// Published files belong to loaded turns. The separate artifact catalog also
// contains older documents whose turns have not been paged into the chat.
func publications(messages []inbox.Message, catalog []inbox.Publication) []inbox.Publication {
	seen := map[string]bool{}
	items := make([]inbox.Publication, 0, len(catalog))
	for _, d := range catalog {
		items = append(items, d)
		seen[d.ArtifactID] = true
	}
	for i := len(messages) - 1; i >= 0; i-- {
		for _, d := range messages[i].Deliveries {
			if d.ArtifactID != "" {
				if seen[d.ArtifactID] {
					continue
				}
				seen[d.ArtifactID] = true
			}
			items = append(items, d)
		}
	}
	return items
}

// Index immutable publication slices once per timeline snapshot. The host
// attaches all deliveries to the last visible message in each turn.
func (th *thread) turnPublications(turn string) []inbox.Publication {
	if th.byTurn == nil {
		th.byTurn = make(map[string][]inbox.Publication)
		for i := range th.items {
			m := &th.items[i]
			if len(m.Deliveries) > 0 {
				th.byTurn[m.Turn] = m.Deliveries
			}
		}
	}
	return th.byTurn[turn]
}

func (a *app) showArtifacts() {
	th := a.thread
	if th.artifacts != nil {
		th.artifacts.cancel()
	}
	ctx, cancel := context.WithCancel(th.ctx)
	state := &artifactsPage{cancel: cancel, items: publications(th.items, nil)}
	th.artifacts, th.menu = state, "artifacts"
	if a.demo != nil {
		return
	}
	if a.client == nil || !a.overview.Connected {
		state.failed = true
		return
	}
	state.loading = true
	client, session := a.client, th.chat.ID
	go func() {
		read, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		items, err := document.Artifacts(read, client, session)
		a.post(ctx, func() {
			state.loading, state.failed = false, err != nil
			if err == nil {
				state.items = publications(th.items, items)
			}
		})
	}()
}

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
