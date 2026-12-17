package mobile

import (
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (a *app) canQueueText(ch inbox.Chat, turn string) bool {
	d := a.thread.composer
	return !ch.ReadOnly && a.outbox != nil && a.demo == nil && ch.ID != "" && ch.Revision() > 0 && turn == "" && d.request == "" && len(d.files) == 0 && d.pending == nil &&
		!slices.ContainsFunc(d.mentions, func(b inbox.Bot) bool { return b.Mentioned(d.draft) })
}

func deliveryLabel(state inbox.Delivery) string {
	switch state {
	case inbox.Sending:
		return i18n.T("message_sending")
	case inbox.Checking:
		return i18n.T("common_checking_result")
	case inbox.Unconfirmed:
		return i18n.T("message_unconfirmed")
	case inbox.NotSent:
		return i18n.T("message_send_failed")
	case inbox.VerifyOnHost:
		return i18n.T("message_check_on_computer")
	case inbox.Sent:
		return i18n.T("message_sent")
	default:
		return i18n.T("message_waiting_to_send")
	}
}

func (a *app) pendingMessages(ch inbox.Chat) []inbox.Outgoing {
	if ch.ReadOnly {
		return nil
	}
	return slices.DeleteFunc(a.outbox.Messages(ch.ID), func(p inbox.Outgoing) bool {
		return p.Turn != "" && slices.ContainsFunc(a.thread.items, func(m inbox.Message) bool { return m.User && m.Turn == p.Turn })
	})
}

func (a *app) pendingBubble(c *ui.Context, p inbox.Outgoing) {
	t, th := c.Theme(), a.thread
	ui.Column(c).FillWidth().Padding(10, 17, 8, 17).AlignItems(ui.End).Children(func() {
		outgoingBubble(c, p.Text)
		ui.Row(c).AlignItems(ui.Center).Gap(8).MinHeight(34).Children(func() {
			color := t.TextMuted
			if p.State == inbox.NotSent || p.State == inbox.VerifyOnHost {
				color = t.Danger
				icon(c, infoIcon, 15, color)
			} else if p.State == inbox.Waiting {
				icon(c, clockIcon, 15, color)
			}
			label(c, deliveryLabel(p.State), 14, color)
			switch p.State {
			case inbox.Waiting, inbox.NotSent:
				title := i18n.T("message_edit")
				if p.State == inbox.NotSent {
					// A definite failure may be a revision conflict. Review the
					// current settings and draft before creating a new request.
					title = i18n.T("message_edit_and_retry")
				}
				button(ui.Box(c).Height(44).MinWidth(44).Center().Disabled(!th.empty() || th.locked() || th.pending != nil), title, func() {
					if th.empty() && !th.locked() && th.pending == nil && a.outbox.Edit(p.ID) {
						th.inputSeq++
						th.draft, th.issue = p.Text, ""
					}
				}).Children(func() { label(c, title, 14, t.Accent) })
			case inbox.Unconfirmed:
				title := i18n.T("chat_check_status")
				button(ui.Box(c).Height(44).Center().Disabled(!a.overview.Connected), title, func() { a.outbox.Check(p.ID) }).Children(func() { label(c, title, 14, t.Accent) })
			case inbox.VerifyOnHost:
				title := i18n.T("message_dismiss")
				button(ui.Box(c).Height(44).Center(), title, func() { a.outbox.Edit(p.ID) }).Children(func() { label(c, title, 14, t.Accent) })
			}
		})
	})
}
