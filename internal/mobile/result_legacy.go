//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func retryRow(c *ui.Context, retry *inbox.Retry) {
	t := c.Theme()
	title := retryTitle(retry)
	ui.Row(c).Padding(5, 3).Gap(7).AlignItems(ui.Center).Children(func() {
		icon(c, branchIcon, 16, t.TextMuted)
		ui.Text(c, title).FontSize(14).TextColor(t.TextMuted).Shrink(1)
	})
}

func (a *app) turnResultView(c *ui.Context, m inbox.Message) {
	r, t := m.Result, c.Theme()
	status, tone := i18n.T("chat_turn_failed"), t.Danger
	switch r.Status {
	case "cancelled":
		status, tone = i18n.T("chat_turn_stopped"), t.TextMuted
	case "interrupted":
		status, tone = i18n.T("chat_turn_interrupted"), t.Warning
	}
	ui.Text(c, resultStatus(status, r)).FontSize(14).TextColor(tone).Padding(4, 3)
	if r.Status == "cancelled" || r.Status == "interrupted" && m.Text == "" && r.Code == "" {
		return
	}
	title := failureTitle(r)
	text := func() string { return resultText(title, m) }
	card := ui.Column(c).FillWidth().Padding(1, 13, 13, 13).Gap(5).Radius(16).Background(tone.Alpha(.085)).Border(1, tone.Alpha(.28))
	selectText := func(body ui.Element) {
		if body.LongPressed() {
			a.thread.selectMessage(text())
		}
	}
	selectText(card)
	card.Children(func() {
		ui.Row(c).FillWidth().MinHeight(44).AlignItems(ui.Center).Gap(7).Children(func() {
			icon(c, alertIcon, 17, tone)
			ui.Text(c, title).FontSize(15).TextColor(tone).MinWidth(0).Grow(1).Basis(0)
			button(ui.Box(c).Size(44, 44).MarginRight(-9).Center().Shrink(0), i18n.T("common_copy"), func() {
				viewport.CopyText(c, a.thread.ctx, text(), func(notice string) { a.alerts.toast = notice })
			}).Children(func() { icon(c, viewport.CopyIcon, 18, t.Text) })
		})
		if r.Code != "" {
			ui.Row(c).FillWidth().Gap(8).Children(func() {
				label(c, i18n.T("chat_turn_error_code"), 14, t.TextMuted).Shrink(0)
				selectText(ui.Text(c, r.Code).Font("monospace").FontSize(14).TextColor(t.Text).MinWidth(0).Grow(1).Basis(0).Selectable())
			})
		}
		if m.Text != "" {
			selectText(ui.Text(c, m.Text).FillWidth().FontSize(15).LineHeight(1.45).TextColor(t.Text).Selectable())
		}
	})
}
