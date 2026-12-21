package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func retryRow(c *ui.Context, retry *inbox.Retry) {
	t := &s.Palette
	ui.Row().Style(s.Padding(5, 3), s.Gap(7), s.Align(s.Center)).Children(func() {
		icon(c, branchIcon, 16, t.TextMuted)
		ui.Text(retryTitle(retry)).Style(s.FontSize(14), s.TextColor(t.TextMuted), s.Shrink(1))
	})
}

func (a *app) turnResultView(c *ui.Context, m inbox.Message) {
	th, r, t := a.thread, m.Result, &s.Palette
	status, tone := i18n.T("chat_turn_failed"), t.Danger
	switch r.Status {
	case "cancelled":
		status, tone = i18n.T("chat_turn_stopped"), t.TextMuted
	case "interrupted":
		status, tone = i18n.T("chat_turn_interrupted"), t.Warning
	}
	ui.Text(resultStatus(status, r)).Style(s.FontSize(14), s.TextColor(tone), s.Padding(4, 3))
	if r.Status == "cancelled" || r.Status == "interrupted" && m.Text == "" && r.Code == "" {
		return
	}
	title := failureTitle(r)
	text := resultText(title, m)
	card := ui.Column().Style(s.Width(s.Fill), s.Padding(1, 13, 13, 13), s.Gap(5), s.Radius(16), s.Background(tone.Alpha(.085)), s.BorderWidth(1), s.BorderColor(tone.Alpha(.28)))
	card.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Gap(7)).Children(func() {
			icon(c, alertIcon, 17, tone)
			th.resultPress(ui.Text(title).Style(s.FontSize(15), s.LineHeight(1.45), s.TextColor(tone), s.MinWidth(0), s.Grow(1), s.Basis(0)).Selectable(), title, text, false)
			button(ui.Box().Style(s.Size(44), s.MarginRight(-9), centerContent, s.Shrink(0)), i18n.T("common_copy"), func() {
				if a.thread != th {
					return
				}
				viewport.CopyText(c, th.ctx, text, func(notice string) {
					if a.thread == th {
						a.alerts.toast = notice
						a.changed()
					}
				})
			}).Children(func() { icon(c, viewport.CopyIcon, 18, t.Text) })
		})
		if r.Code != "" {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				label(c, i18n.T("chat_turn_error_code"), 14, t.TextMuted).Style(s.Shrink(0))
				th.resultPress(ui.Text(r.Code).Style(s.Font("monospace"), s.FontSize(14), s.TextColor(t.Text), s.MinWidth(0), s.Grow(1), s.Basis(0)).Selectable(), r.Code, text, true)
			})
		}
		if m.Text != "" {
			th.resultPress(ui.Text(m.Text).Style(s.Width(s.Fill), s.FontSize(15), s.LineHeight(1.45), s.TextColor(t.Text)).Selectable(), m.Text, text, false)
		}
	})
}
