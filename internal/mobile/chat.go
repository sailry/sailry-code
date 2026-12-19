package mobile

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/attention"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var offlineIcon = glyph("<path d='M2 2l20 20M2 8a16 16 0 0 1 3-2m4-1a16 16 0 0 1 13 3M5 12a11 11 0 0 1 4-2m5 0a10 10 0 0 1 5 2M8 16c2-2 5-2 7-1M12 20h.01'/>")

type thread struct {
	thinkingTurn string
	artifacts    *artifactsPage
	inputSeq     int
	stopConfig   context.CancelFunc
	*composer
	from                       route
	chat                       inbox.Chat
	lastTask                   inbox.TaskMode
	longChoice                 *taskChoice
	ctx                        context.Context
	cancel                     context.CancelFunc
	items                      []inbox.Message
	admitted                   []inbox.Outgoing
	byTurn                     map[string][]inbox.Publication
	question                   inbox.QuestionPreview
	started                    map[string]int64
	scroll                     ui.ListState
	expanded                   map[string]bool
	older, loading, olderError bool
	observer                   *wire.Observation
	read                       int64
	position                   readingPosition
	ready, reading, opening    bool
	menu, edit                 string
	messageText                *string
	stopped, queueTurn         string
	queueRevision, queueActive string
	confirmSend                bool
	statusPanel                string
	agents                     []inbox.Agent
	cfg                        *configuration
	media                      mediaState
	profile                    *profileOrigin
	query                      string
}

func draftKey(ch inbox.Chat) string {
	if ch.ID != "" {
		return "chat:" + ch.ID
	}
	return "new:" + ch.BotID + "/" + ch.ProjectID
}

func (a *app) openThread(ch inbox.Chat) {
	if th := a.thread; th != nil {
		if th.profile != nil && ch.ID != "" && ch.ID == th.chat.ID {
			a.returnToChat()
			return
		}
		a.closeThread()
	}
	ctx, cancel := context.WithCancel(a.host)
	key := draftKey(ch)
	d := a.drafts[key]
	if d == nil {
		d = &composer{}
		a.drafts[key] = d
	}
	a.thread = &thread{composer: d, from: a.page, chat: ch, ctx: ctx, cancel: cancel, expanded: map[string]bool{}}
	a.page = chat
	if !ch.ReadOnly && ch.ID != "" && a.win != nil && a.demo == nil {
		a.restoreLongChoice()
	}
	if ch.ID != "" {
		a.watchThread()
	}
}

func (a *app) closeThread() {
	if th := a.thread; th != nil {
		th.cancel()
		if a.reader != nil && a.reader.ctx.Err() != nil {
			a.closeDocuments()
		}
		th.media = mediaState{}
		if th.pending != nil {
			th.pending.done = nil
		}
		if th.editing == 0 && th.empty() && !th.locked() && th.config == nil && th.pending == nil && th.worktree == "" {
			delete(a.drafts, draftKey(th.chat))
		}
		a.thread = nil
	}
}

func (a *app) watchThread() {
	th := a.thread
	ch := th.chat
	if a.demo != nil {
		th.items = a.demo[ch.ID]
		if len(th.items) > 0 && !ch.Updated.IsZero() {
			th.started = map[string]int64{th.items[0].Turn: ch.Updated.UnixMilli()}
		}
		for i, v := range a.overview.Chats {
			if v.ID == ch.ID {
				a.overview.Chats[i].Unread = false
			}
		}
		return
	}
	th.opening = true
	client, repo := a.client, a.repo
	if repo == nil {
		repo = inbox.NewRepository(nil)
	} else if cached, ok := repo.Recent(ch.ID); ok {
		th.applyTimeline(cached)
	}
	go func() {
		publish := latest(a, th.ctx, func(v inbox.Timeline) {
			if v.Failed && !th.olderError {
				a.alerts.toast = i18n.T("chat_history_failed")
			}
			th.applyTimeline(v)
			if v.Connected {
				a.outbox.Observe(ch.ID, v.Items)
			}
		})
		err := repo.Follow(th.ctx, client, ch, publish)
		if err != nil {
			a.post(th.ctx, func() {
				th.ready, th.opening = false, false
				th.observer, th.older, th.loading = nil, false, false
				if errors.Is(err, inbox.ErrAccessEnded) {
					a.expireThread(th)
					return
				}
				th.issue = i18n.T("chat_reopen_unavailable")
			})
		}
	}()
}

func (th *thread) applyTimeline(v inbox.Timeline) {
	th.updatePosition(v)
	if v.Connected {
		th.opening = false
		th.lastTask = v.LastTask
		th.admitted = slices.DeleteFunc(th.admitted, func(p inbox.Outgoing) bool {
			return slices.ContainsFunc(v.Items, p.Matches)
		})
	}
	th.byTurn = nil
	th.items, th.older, th.loading, th.olderError, th.observer = v.Items, v.Older, v.Loading, v.Failed, v.Observer
	th.thinkingTurn = v.ThinkingTurn
	th.agents = v.Agents
	th.started, th.question, th.ready = v.Started, v.Question, v.Connected
}

// A revoked chat must no longer accept offline messages. An independent
// project editor over the chat can keep its edits and return to the list.
func (a *app) expireThread(th *thread) {
	if th == nil || th != a.thread {
		return
	}
	id := th.chat.ID
	a.overview.Chats = slices.DeleteFunc(slices.Clone(a.overview.Chats), func(ch inbox.Chat) bool { return ch.ID == id })
	th.items, th.started = nil, nil
	a.closeThread()
	delete(a.drafts, draftKey(th.chat))
	switch a.page {
	case chat:
		a.page = th.from
	case details:
		for owner := a.panel; owner != nil; owner = owner.parent {
			if owner.from == chat {
				owner.from, owner.reader = home, nil
			}
		}
	case terminal:
		if p := a.overview.Project(th.chat.ProjectID); p != nil {
			a.project, a.parent = p, home
		} else {
			a.terminal.Close()
			a.terminal, a.page = nil, home
		}
	}
	a.notice = i18n.T("chat_unavailable")
}

func (a *app) applyOverview(v inbox.Overview) {
	wasLive := a.overview.Connected
	a.overview = v
	if th := a.thread; th != nil && !th.chat.ReadOnly && th.chat.ID != "" {
		for _, old := range v.Archived {
			if old.ReadOnly && old.ID == th.chat.ID {
				th.chat, th.menu, th.messageText = old, "", nil
				break
			}
		}
	}
	if v.Connected {
		a.retryUntil = time.Time{}
	} else if wasLive {
		a.beginRecovery()
	}
	// Invalidate the picker only when a new host snapshot arrives.
	if th := a.thread; th != nil && th.cfg != nil {
		th.cfg.models, th.cfg.host = nil, nil
	}
	a.onNotices(v)
}

func (a *app) transcriptVisible() bool {
	return a.page == chat && a.thread != nil && a.thread.menu == "" && a.thread.statusPanel == "" && a.reader == nil && a.deviceSheet == ""
}

func (a *app) acknowledgeRead() {
	th := a.thread
	if a.inactive || !a.overview.Connected || !a.transcriptVisible() || !th.ready || th.reading || a.client == nil {
		return
	}
	current := a.currentChat()
	if current.ReadOnly || !current.Unread || current.ReadRevision() <= th.read || current.ReadRevision() != th.position.seen || !th.scroll.AtEnd() || !th.position.reply.Matches(current) {
		return
	}
	th.reading = true
	client := a.client
	go func() {
		err := inbox.MarkRead(th.ctx, client, current)
		a.post(th.ctx, func() {
			th.reading = false
			if err == nil {
				th.read = current.ReadRevision()
			} else {
				th.position.retryAfter = time.Now().Add(3 * time.Second)
			}
		})
	}()
}

func (a *app) currentChat() inbox.Chat {
	if a.thread.chat.ReadOnly {
		return a.thread.chat
	}
	for _, v := range a.overview.Chats {
		if v.ID == a.thread.chat.ID {
			return v
		}
	}
	return a.thread.chat
}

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

func (a *app) loadHistory() {
	th := a.thread
	if th == nil || !th.older || th.observer == nil || th.loading {
		return
	}
	th.loading, th.olderError = true, false
	obs := th.observer
	go func() {
		ctx, cancel := context.WithTimeout(th.ctx, 10*time.Second)
		defer cancel()
		if err := obs.LoadOlder(ctx); err != nil {
			a.post(th.ctx, func() {
				if th.observer == obs && th.loading {
					th.loading, th.olderError = false, true
					a.alerts.toast = i18n.T("chat_history_failed")
				}
			})
		}
	}()
}

func (th *thread) active() string {
	for i := len(th.items) - 1; i >= 0; i-- {
		if m := th.items[i]; m.Running && m.Turn != "" {
			return m.Turn
		}
	}
	return ""
}

func (th *thread) leaveMenu() bool {
	if th.menu == "" {
		return false
	}
	if th.menu == "config" && th.cfg != nil && th.cfg.back() {
		return true
	}
	if th.artifacts != nil {
		th.artifacts.cancel()
		th.artifacts = nil
	}
	if th.menu == "artifacts" || th.menu == "rename" || th.menu == "archive" {
		th.menu, th.edit = "options", ""
		if th.pending == nil {
			th.issue = ""
		}
		return true
	}
	if th.menu == "queue" {
		if th.confirmSend {
			th.confirmSend = false
			return true
		}
		th.queueTurn, th.queueRevision, th.queueActive = "", "", ""
	}
	tray := th.menu == "quick" && th.cfg != nil && th.cfg.tray && th.pending == nil
	th.menu, th.edit, th.query, th.messageText = "", "", "", nil
	if tray {
		th.menu = "attach"
	}
	if th.stopConfig != nil {
		th.stopConfig()
		th.stopConfig = nil
	}
	th.cfg = nil
	return true
}

func (a *app) chatBot(ch inbox.Chat) inbox.Bot {
	if ch.BotID != "" {
		for _, b := range a.overview.Bots {
			if b.ID == ch.BotID {
				return b
			}
		}
	}
	return inbox.Bot{}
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

// Time breaks belong to actual turns. Never make an older page or an offline
// reply appear to have arrived at the time it was opened.
func (th *thread) timeBreak(i int) string {
	current := th.items[i]
	ms := th.started[current.Turn]
	if ms <= 0 {
		return ""
	}
	at := time.UnixMilli(ms)
	if i > 0 {
		previous := th.items[i-1]
		if previous.Turn == current.Turn {
			return ""
		}
		before := time.UnixMilli(th.started[previous.Turn])
		if before.YearDay() == at.YearDay() && at.Sub(before) < 5*time.Minute {
			return ""
		}
	}
	now := time.Now()
	if now.Year() == at.Year() && now.YearDay() == at.YearDay() {
		return i18n.With("common_today_at", "time", at.Format("15:04"))
	}
	if now.Year() != at.Year() {
		return at.Format("2006-01-02 15:04")
	}
	return at.Format("01-02 15:04")
}

const replyWidthPercent = 87

func (a *app) message(c *ui.Context, ch inbox.Chat, index, count int) {
	th, t := a.thread, c.Theme()
	m := th.items[index]
	// A live plan is available through the capsule. Its reserved timeline
	// position must not create an empty bubble or consume the sender header.
	hidden := -1
	if !m.User && (len(m.Steps) > 0 || index > 0 && len(th.items[index-1].Steps) > 0) {
		if tasks := th.liveTasks(ch, count); tasks != nil && tasks.ID == tasks.Turn+"/tasks" && !tasks.Running {
			if tasks.ID == m.ID {
				return
			}
			if index > 0 && th.items[index-1].ID == tasks.ID {
				hidden = index - 1
			}
		}
	}
	joined := false
	previous := index - 1
	if previous == hidden {
		previous--
	}
	if previous >= 0 && !m.User {
		prev := th.items[previous]
		joined = !prev.User && prev.Author == m.Author && prev.Turn == m.Turn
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
			var pending *inbox.QuestionPreview
			if !ch.ReadOnly && ch.Pending && index == count-1 {
				q := inbox.QuestionPreview{}
				if a.demo != nil {
					q = attention.SampleQuestion(a.sample, ch.ID)
				} else if th.ready && a.overview.Connected {
					q = th.question
				}
				if q.Turn != m.Turn {
					q = inbox.QuestionPreview{}
				}
				// Some providers also include the question verbatim in their reply.
				if q.ID != "" && q.Prompt == m.Text {
					m.Text = ""
				}
				pending = &q
			}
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

func (a *app) authorChat(ch inbox.Chat, author string) inbox.Chat {
	if ch.Group && author != "" {
		for _, member := range a.overview.Members(ch) {
			if member.Name == author {
				ch.BotID, ch.Group = member.ID, false
				break
			}
		}
	}
	return ch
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
			name := strings.TrimSpace(m.Author)
			if name == "" {
				name = strings.TrimSpace(a.chatBot(ch).Name)
				if name == "" && ch.ProjectID == "" && (ch.Group || ch.BotID != "") {
					name = strings.TrimSpace(ch.Title)
				}
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(7).Children(func() {
				a.chatAvatar(c, a.authorChat(ch, m.Author), 26)
				label(c, cmp.Or(name, "Sailry"), 14, t.TextMuted).Shrink(1).Ellipsis("…")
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
