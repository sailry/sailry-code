package mobile

import (
	"context"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/document"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

type artifactsPage struct {
	cancel          context.CancelFunc
	items           []inbox.Publication
	loading, failed bool
	scroll          artifactScroll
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
