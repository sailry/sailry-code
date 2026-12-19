//go:build !mygo1

package mobile

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type transcriptScroll = ui.ListState

// A history gesture belongs to the mounted list. The observer publishes
// the completed page after acknowledging the request.
func (a *app) pullHistory(list ui.Element) {
	th := a.thread
	refresh := ui.Local(list, "history", func() ui.RefreshState { return ui.RefreshState{} })
	// A pull arms the request. The header owns the only busy indicator.
	if th.older && th.observer != nil && list.PullToRefresh(refresh) {
		a.loadHistory()
	}
}

func (a *app) chatView(c *ui.Context) {
	th := a.thread
	t := c.Theme()
	ch := a.currentChat()
	if th.menu != "" && th.menu != "attach" && th.menu != "members" && th.menu != "quick" && th.menu != "queue" && th.menu != "message" {
		a.chatMenu(c, ch)
		return
	}
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	headerHeight := float32(56)
	if height-top-bottom < 185 {
		headerHeight = 44
	}
	room := height - top - bottom - headerHeight
	ui.Row(c).Height(headerHeight).Shrink(0).AlignItems(ui.Center).PaddingX(12).Gap(10).Children(func() {
		circle(c, i18n.T("common_back"), arrow, a.back)
		title := ui.Row(c).Grow(1).Basis(0).MinWidth(0).Height(44).Gap(8).Center()
		bot := a.chatBot(ch)
		if bot.ID != "" {
			open := i18n.T("chat_assistant_profile")
			if bot.Group {
				open = i18n.T("chat_group_profile")
			}
			button(title, open, func() { a.openProfile(bot) })
		}
		title.Children(func() {
			a.chatAvatar(c, ch, 30)
			var project string
			if ch.ProjectID != "" {
				project = wire.String(a.overview.Project(ch.ProjectID), "name")
			}
			name := cmp.Or(strings.TrimSpace(project), strings.TrimSpace(bot.Name), strings.TrimSpace(ch.Title), i18n.T("chat_conversation"))
			label(c, name, 17, t.Text).Shrink(1).Ellipsis("…")
			if a.recovering() || a.overview.Connected && (th.opening || th.loading) {
				viewport.HeaderSpinner(c)
			}
		})
		if ch.ReadOnly {
			label(c, i18n.T("chat_read_only"), 14, t.TextMuted)
		} else {
			circle(c, i18n.T("chat_settings"), moreIcon, func() { th.menu = "options" })
		}
	})
	if a.showOffline() && room >= 168 {
		room -= 72
		ui.Row(c).Shrink(0).MinHeight(42).Margin(6, 15).Padding(8, 13).Gap(9).Background(t.Warning.Alpha(.11)).Radius(16).AlignItems(ui.Center).Children(func() {
			icon(c, offlineIcon, 17, t.Warning)
			info := i18n.T("chat_computer_offline")
			if a.canQueueText(ch, "") {
				info = i18n.T("chat_send_when_online")
			}
			ui.Text(c, info).FontSize(14).TextColor(t.Warning).Grow(1).Basis(0)
			retry := i18n.T("home_reconnect")
			button(ui.Box(c).MinWidth(44).Height(44).Center().Shrink(0), retry, func() {
				a.beginRecovery()
				a.reconnect()
			}).Children(func() { label(c, retry, 14, t.Warning) })
		})
	}
	if ch.ID == "" && th.submitting == nil && len(th.items) == 0 && height-top-bottom >= 425 {
		room -= 130
		ui.Column(c.Key("start")).AlignItems(ui.Center).Gap(10).MarginTop(42).Children(func() {
			squareIcon(c, messages, t.Accent, 54)
			label(c, i18n.T("chat_new"), 17, t.Text)
		})
	}
	th.scroll.FollowEnd = true
	count := th.transcriptCount(ch)
	prefix := 0
	if th.older && th.observer != nil {
		prefix = 1
	}
	ui.Column(c.Key(th)).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		list := viewport.ChatFade(c, ui.List(c.Key("transcript"), &th.scroll, prefix+count)).Grow(1).Basis(0).MinHeight(0)
		a.pullHistory(list)
		list.ItemKey(func(i int) any {
			if i < prefix {
				return "history:before"
			}
			return th.items[i-prefix].ID
		}).Rows(func(row ui.ListRow) {
			if row.Index < prefix {
				ui.Row(row.Context).Height(44).Center().Children(func() {
					if !th.loading {
						inlineAction(row.Context, i18n.T("chat_history_more"), nil, a.loadHistory)
					}
				})
				return
			}
			a.message(row.Context, ch, row.Index-prefix, count)
		})
		a.readingControls(c, ch, list, prefix+count)
	})
	if th.menu == "message" {
		a.messageSheet(c)
	}
	if ch.ReadOnly {
		return
	}
	if room >= 220 && ch.Pending && (count == 0 || th.items[count-1].User) {
		room -= 46
		title := i18n.T("chat_review_pending_requests")
		button(ui.Row(c).Shrink(0).Height(46).MarginX(12).PaddingX(15).Gap(10).Background(t.Warning.Alpha(.11)).Radius(16).AlignItems(ui.Center), title, a.tasksForChat).Children(func() {
			icon(c, tasksIcon, 20, t.Warning)
			label(c, title, 15, t.Text).Grow(1)
			icon(c, arrow, 16, t.TextMuted)
		})
	}
	room -= a.statusBar(c, ch, count, room)
	a.composerView(c, ch, room)
	if th.menu == "quick" && th.cfg != nil {
		a.valueSheet(c, th.cfg)
	}
	if th.menu == "queue" {
		a.queueSheet(c)
	}
}

func (a *app) message(c *ui.Context, ch inbox.Chat, index, count int) {
	th, t := a.thread, c.Theme()
	m, joined, hidden := a.messageGroup(ch, index, count)
	if hidden {
		return
	}
	gap := float32(15)
	if joined {
		gap = 5
	}
	bottom := float32(0)
	if index == count-1 {
		bottom = 16
	}
	ui.Column(c).FillWidth().Padding(gap, 17, bottom, 17).Children(func() {
		if stamp := th.timeBreak(index); stamp != "" {
			label(c, stamp, 14, t.TextMuted).AlignSelf(ui.Center).MarginBottom(16)
		}
		if !m.User {
			pending := a.messagePrompt(ch, index, count, &m)
			a.reply(c, ch, m, joined, pending)
			if m.Result == nil && th.stopped != "" && th.stopped == m.Turn && !m.Running && (index+1 == count || th.items[index+1].Turn != m.Turn) {
				label(c, i18n.T("chat_stopped_keep_progress"), 14, t.TextMuted).AlignSelf(ui.Center).MarginTop(16)
			}
			if !m.Running && len(m.Deliveries) > 0 {
				ui.Column(c.Key("deliveries")).WidthPercent(replyWidthPercent).AlignSelf(ui.Start).MarginTop(5).Gap(5).Children(func() {
					for i, d := range m.Deliveries {
						a.publicationCard(c.Key(i), d)
					}
				})
			}
			return
		}
		ui.Column(c).FillWidth().AlignItems(ui.End).Gap(6).Children(func() {
			if m.Text != "" {
				th.messagePress(outgoingBubble(c, m.Text), m.Text)
			}
			for i, f := range m.Files {
				a.attachmentView(c.Key(i), f, &m)
			}
		})
	})
}

func outgoingBubble(c *ui.Context, text string) ui.Element {
	color := accentFill(c.Theme())
	return ui.Text(c, text).MaxWidthPercent(81).FontSize(16).LineHeight(1.5).Padding(10, 14).
		Background(color).TextColor(outgoingText).Radius(18, 18, 5, 18).Selectable()
}

func (a *app) requestCard(c *ui.Context, q inbox.QuestionPreview) {
	t := c.Theme()
	glyph, heading := tasksIcon, i18n.T("chat_needs_your_input")
	title := i18n.T("chat_review_pending_requests")
	if q.ID != "" {
		glyph, heading = messages, i18n.T("request_reply_title")
		title = i18n.T("chat_view_question")
	}
	ui.Column(c).FillWidth().Gap(10).Padding(14).Radius(17).Background(t.Surface).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			icon(c, glyph, 18, t.TextMuted)
			label(c, heading, 15, t.TextMuted)
		})
		if q.Prompt != "" {
			ui.Text(c, q.Prompt).FillWidth().FontSize(16).MaxLines(2).Ellipsis("…").TextColor(t.Text)
		}
		button(ui.Box(c).FillWidth().Height(44).Center().Radius(13).Background(t.Accent.Alpha(.11)), title, func() {
			a.openChatRequests(q.ID)
		}).Children(func() {
			label(c, title, 15, t.Accent)
		})
	})
}

func (a *app) reply(c *ui.Context, ch inbox.Chat, m inbox.Message, joined bool, pending *inbox.QuestionPreview) {
	th, t := a.thread, c.Theme()
	ui.Column(c).WidthPercent(replyWidthPercent).AlignSelf(ui.Start).Gap(5).AlignItems(ui.Start).Children(func() {
		if !joined {
			name := a.replyName(ch, m)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
				a.chatAvatar(c, a.authorChat(ch, m.Author), 26)
				label(c, name, 14, t.TextMuted).Shrink(1).Ellipsis("…")
			})
		}
		if m.Result != nil {
			a.turnResultView(c, m)
		} else if m.Retry != nil {
			retryRow(c, m.Retry)
		} else if m.Text != "" {
			corner := float32(6)
			if joined {
				corner = 9
			}
			bubble := ui.Box(c).MaxWidthPercent(100).MinWidth(0).Padding(10, 14).Background(t.Surface).Radius(corner, 17, 17, 17)
			origin := a.origin(ch.ID, m.Turn, cmp.Or(m.Worktree, ch.Worktree), "")
			md := a.links(th.ctx, origin).Markdown(c, bubble)
			th.messagePress(bubble, m.Text)
			bubble.Children(func() {
				// Keep the Markdown selection owner for mouse and keyboard copy.
				if m.Running {
					th.messagePress(markdown.Stream(c, m.Text, md), m.Text)
				} else {
					th.messagePress(markdown.View(c, m.Text, md), m.Text)
				}
			})
		}
		for i, f := range m.Files {
			a.attachmentView(c.Key(i), f, &m)
		}
		working := false
		if len(m.Activity) > 0 {
			working = th.activityRow(c, m)
		}
		if len(m.Steps) > 0 {
			if tasks := th.liveTasks(ch, th.transcriptCount(ch)); tasks != nil && tasks.ID == m.ID {
				working = true
			} else {
				working = th.checklist(c, m) || working
			}
		}
		if pending != nil {
			a.requestCard(c, *pending)
		} else if m.Running && m.Turn != th.stopped && !ch.Pending && !working && m.Result == nil && m.Retry == nil &&
			(m.Turn == th.thinkingTurn || m.Text == "" && len(m.Files) == 0 && len(m.Deliveries) == 0) {
			ui.Row(c).Height(32).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Spinner(c).Size(14, 14).TextColor(t.TextMuted)
				label(c, i18n.T("chat_thinking"), 14, t.TextMuted)
			})
		}
	})
}
