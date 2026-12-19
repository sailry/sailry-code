package mobile

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// The SDK appends the host queue in its own order, after the transcript.
// Keep the backing slice intact for queue commands and revision checks.
func (th *thread) transcriptCount(ch inbox.Chat) int {
	n := len(th.items)
	if !ch.ReadOnly {
		for n > 0 {
			m := th.items[n-1]
			// Offline pages retain the SDK row ID but strip queue authority.
			// Keep the preview in the bar without restoring any action.
			if !m.Queued && !(m.User && m.Turn != "" && m.ID == m.Turn+"/queued") {
				break
			}
			n--
		}
	}
	return n
}

func queueWithoutDuplicates(queued []inbox.Message, pending []inbox.Outgoing) []inbox.Message {
	for _, p := range pending {
		if p.State != inbox.Unconfirmed {
			continue
		}
		if i := slices.IndexFunc(queued, p.Matches); i >= 0 {
			queued = slices.Concat(queued[:i], queued[i+1:])
		}
	}
	return queued
}

func queuePreview(m inbox.Message) string {
	if text := previewLine(m.Text); text != "" {
		return text
	}
	if len(m.Files) > 0 {
		return attachmentName(m.Files[0])
	}
	return i18n.T("chat_queued_message")
}

func (a *app) queueDetails(c *ui.Context, queued []inbox.Message, pending []inbox.Outgoing) {
	t := c.Theme()
	viewport.Scroll(c.Key("messages")).PaddingX(12).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		for _, m := range queued {
			row := c.Key(m.ID)
			line(row, 0)
			ui.Row(row).MinHeight(63).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(row, queuePreview(m)).FontSize(15).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).MaxLines(2)
				a.queueAction(row, m, false)
			})
			for i, f := range m.Files {
				a.attachmentView(row.Key(i), f, &m)
			}
		}
		for _, p := range pending {
			row := c.Key(p.ID)
			if p.Turn != "" {
				row = c.Key(p.Turn)
			}
			line(row, 0)
			ui.Row(row).MinHeight(63).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(row, p.Text).FontSize(15).TextColor(t.Text).Grow(1).Basis(0).MinWidth(0).MaxLines(2)
				a.deliveryControl(row, p, false)
			})
		}
	})
}
