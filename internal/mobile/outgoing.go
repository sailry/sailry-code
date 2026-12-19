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
	case inbox.Editing:
		return i18n.T("message_edit")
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
	th := a.thread
	pending := a.outbox.Messages(ch.ID)
	pending = append(pending, th.admitted...)
	pending = slices.DeleteFunc(pending, func(p inbox.Outgoing) bool {
		// A host queue row has no control for checking the original request.
		return p.State != inbox.Unconfirmed && slices.ContainsFunc(th.items, p.Matches)
	})
	if d := th.submitting; d != nil && !th.direct.visible(th.items) {
		pending = append(pending, inbox.Outgoing{Text: draftPreview(*d), State: inbox.Sending})
	}
	return pending
}

func draftPreview(d inbox.Draft) string {
	text := previewLine(d.Text)
	if text == "" && len(d.Files) != 0 {
		return attachmentName(d.Files[0])
	}
	return text
}

func (th *thread) rememberSubmission(ch inbox.Chat, draft inbox.Draft) {
	p := inbox.Outgoing{Session: ch.ID, Text: draftPreview(draft), Turn: ch.ReceiptTurn(), State: inbox.Sent}
	if p.Turn != "" && !slices.ContainsFunc(th.items, p.Matches) {
		th.admitted = append(th.admitted, p)
	}
}

func (a *app) deliveryControl(c *ui.Context, p inbox.Outgoing, compact bool) {
	t, th := c.Theme(), a.thread
	ui.Row(c).AlignItems(ui.Center).Gap(6).MinHeight(44).Children(func() {
		color := t.TextMuted
		if p.State == inbox.NotSent || p.State == inbox.VerifyOnHost {
			color = t.Danger
			icon(c, infoIcon, 15, color)
		} else if p.State == inbox.Waiting {
			icon(c, clockIcon, 15, color)
		}
		if !compact || p.State == inbox.Sending || p.State == inbox.Checking || p.State == inbox.Sent {
			label(c, deliveryLabel(p.State), 14, color)
		}
		switch p.State {
		case inbox.Waiting, inbox.NotSent:
			title := i18n.T("message_edit")
			if p.State == inbox.NotSent {
				// A definite failure may be a revision conflict. Review the
				// current settings and draft before creating a new request.
				title = i18n.T("message_edit_and_retry")
			}
			canEdit := func() bool { return th.editing == 0 && th.empty() && !th.locked() && th.pending == nil }
			button(ui.Box(c).Height(44).MinWidth(44).Center().Disabled(!canEdit()), title, func() {
				if canEdit() && a.outbox.Edit(p.ID) {
					th.inputSeq++
					th.statusPanel = ""
					th.editing, th.draft, th.issue, th.menu, th.mentions = p.ID, p.Text, "", "", nil
				}
			}).Children(func() { label(c, title, 14, t.Accent) })
			if p.State != inbox.NotSent || compact {
				return
			}
			fallthrough
		case inbox.Editing:
			title := i18n.T("contact_remove")
			button(ui.Box(c).Height(44).MinWidth(44).Center(), title, func() {
				if a.outbox.Discard(p.ID) && th.editing == p.ID {
					th.inputSeq++
					th.editing, th.draft, th.issue = 0, "", ""
				}
			}).Children(func() { label(c, title, 14, t.Danger) })
		case inbox.Unconfirmed:
			title := i18n.T("chat_check_status")
			button(ui.Box(c).Height(44).Center().Disabled(!a.overview.Connected), title, func() { a.outbox.Check(p.ID) }).Children(func() { label(c, title, 14, t.Accent) })
		case inbox.VerifyOnHost:
			title := i18n.T("message_dismiss")
			button(ui.Box(c).Height(44).Center(), title, func() { a.outbox.Discard(p.ID) }).Children(func() { label(c, title, 14, t.Accent) })
		}
	})
}
