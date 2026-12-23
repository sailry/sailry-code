package mobile

import (
	"cmp"
	"reflect"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) threadAction(th *thread, fn func()) func() {
	run := a.action(fn)
	return func() {
		if a.thread == th && a.page == chat && (th.ctx == nil || th.ctx.Err() == nil) {
			run()
		}
	}
}

func (a *app) chatView(c *ui.Context) {
	th := a.thread
	if th == nil {
		return
	}
	// Navigation owns changes of depth. Inline sheets and the media reader
	// (mounted by documentSheet) leave this conversation in place.
	switch th.menu {
	case "", "attach", "members", "quick", "media", "queue":
	default:
		a.chatMenu(c)
		return
	}
	t := &s.Palette
	type geometry struct {
		header, room            float32
		offline, start, pending bool
	}
	layout := ui.NewMemo(func() geometry {
		a.observe()
		if a.thread != th {
			return geometry{}
		}
		ch := a.currentChat()
		in := c.SafeArea().Get()
		height := c.Size().Get().Height - in.Top - in.Bottom
		g := geometry{header: 56}
		if height < 185 {
			g.header = 44
		}
		g.room = height - g.header
		if a.showOffline() && g.room >= 168 {
			g.offline = true
			g.room -= 72
		}
		if ch.ID == "" && th.submitting == nil && len(th.items) == 0 && height >= 425 {
			g.start = true
			g.room -= 130
		}
		n := th.transcriptCount(ch)
		if !ch.ReadOnly && g.room >= 220 && ch.Pending && (n == 0 || th.items[n-1].User) {
			g.pending = true
			g.room -= 46
		}
		return g
	})
	a.threadHeader(c, func() float32 { return layout.Get().header })
	ui.Show(func() bool { return layout.Get().offline }, func() {
		ui.Row().Style(s.Shrink(0), s.MinHeight(42), s.Margin(6, 15), s.Padding(8, 13), s.Gap(9), s.Background(t.Warning.Alpha(.11)), s.Radius(16), s.Align(s.Center)).Children(func() {
			icon(c, offlineIcon, 17, t.Warning)
			ui.Text(func() string {
				a.observe()
				if a.thread == th && a.canQueueText(a.currentChat(), "") {
					return i18n.T("chat_send_when_online")
				}
				return i18n.T("chat_computer_offline")
			}).Style(s.FontSize(14), s.TextColor(t.Warning), s.Grow(1), s.Basis(0))
			retry := i18n.T("home_reconnect")
			button(ui.Box().Style(s.MinWidth(44), s.Height(44), centerContent, s.Shrink(0)), retry, a.threadAction(th, func() { a.beginRecovery(); a.reconnect() })).Children(func() { label(c, retry, 14, t.Warning) })
		})
	})
	ui.Show(func() bool { return layout.Get().start }, func() {
		ui.Column().Key("start").Style(s.Align(s.Center), s.Gap(10), s.MarginTop(42)).Children(func() {
			squareIcon(c, messages, t.Accent, 54)
			label(c, i18n.T("chat_new"), 17, t.Text)
		})
	})
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0)).Children(func() { a.transcript(c) })
	a.messageSelectionView(c)
	ui.Show(func() bool { a.observe(); return a.thread == th && !a.currentChat().ReadOnly }, func() {
		ui.Show(func() bool { return layout.Get().pending }, func() {
			title := i18n.T("chat_review_pending_requests")
			button(ui.Row().Style(s.Shrink(0), s.Height(46), s.MarginX(12), s.PaddingX(15), s.Gap(10), s.Background(t.Warning.Alpha(.11)), s.Radius(16), s.Align(s.Center)), title, a.threadAction(th, a.tasksForChat)).Children(func() {
				icon(c, tasksIcon, 20, t.Warning)
				label(c, title, 15, t.Text).Style(s.Grow(1))
				icon(c, arrow, 16, t.TextMuted)
			})
		})
		ch := a.currentChat()
		room := func() float32 { return layout.Get().room }
		used := a.statusBar(c, ch, th.transcriptCount(ch), room)
		a.composerView(c, ch, func() float32 { return room() - used() })
		ui.DynamicOn(func() *configuration {
			a.observe()
			if a.thread == th && th.menu == "quick" {
				return th.cfg
			}
			return nil
		}, func(cfg *configuration) {
			if cfg != nil {
				a.valueSheet(c, cfg)
			}
		})
		ui.Show(func() bool { a.observe(); return a.thread == th && th.menu == "queue" }, func() { a.queueSheet(c) })
	})
}

func (a *app) threadHeader(c *ui.Context, height func() float32) {
	th, t := a.thread, &s.Palette
	ui.Row().Style(s.Height(height), s.Shrink(0), s.Align(s.Center), s.PaddingX(12), s.Gap(10)).Children(func() {
		circle(c, i18n.T("common_back"), arrow, a.back)
		type heading struct {
			name, bot, project, avatar string
			group, botGroup            bool
		}
		ui.DynamicOn(func() heading {
			a.observe()
			if a.thread != th {
				return heading{}
			}
			ch := a.currentChat()
			bot := a.chatBot(ch)
			var project string
			if ch.ProjectID != "" {
				project = wire.String(a.overview.Project(ch.ProjectID), "name")
			}
			name := cmp.Or(strings.TrimSpace(project), strings.TrimSpace(bot.Name), strings.TrimSpace(ch.Title), i18n.T("chat_conversation"))
			return heading{name, bot.ID, ch.ProjectID, ch.BotID, ch.Group, bot.Group}
		}, func(h heading) {
			if a.thread != th {
				return
			}
			title := ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(44), s.Gap(8), centerContent)
			if h.bot != "" {
				open := i18n.T("chat_assistant_profile")
				if h.botGroup {
					open = i18n.T("chat_group_profile")
				}
				button(title, open, a.threadAction(th, func() {
					if bot := a.chatBot(a.currentChat()); bot.ID == h.bot {
						a.openProfile(bot)
					}
				}))
			}
			title.Children(func() {
				a.chatAvatar(c, a.currentChat(), 30)
				label(c, h.name, 17, t.Text).Style(s.Shrink(1), s.Ellipsis("…"))
				ui.Show(func() bool {
					a.observe()
					return a.thread == th && (a.recovering() || a.overview.Connected && (th.opening || th.loading))
				}, func() { viewport.HeaderSpinner(c) })
			})
		})
		ui.Show(func() bool { a.observe(); return a.thread == th && a.currentChat().ReadOnly }, func() {
			label(c, i18n.T("chat_read_only"), 14, t.TextMuted)
		}, func() {
			circle(c, i18n.T("chat_settings"), moreIcon, a.threadAction(th, func() { th.menu = "options" }))
		})
	})
}

func (th *thread) historyPrefix() int {
	if th.older && th.observer != nil {
		return 1
	}
	return 0
}

// The history action has its own key space, even for an empty or repeated
// host ID. Never use an index as the identity of a message.
type transcriptKey struct {
	id         string
	occurrence int
}

func (th *thread) transcriptKeys(previous []transcriptKey, count int) []transcriptKey {
	prefix := th.historyPrefix()
	if len(previous) == count+prefix && (len(previous) == 0 || (previous[0].occurrence < 0) == (prefix != 0)) {
		same := true
		for i := range count {
			if previous[i+prefix].id != th.items[i].ID {
				same = false
				break
			}
		}
		if same {
			return previous
		}
	}
	keys := make([]transcriptKey, prefix+count)
	if prefix > 0 {
		keys[0].occurrence = -1
	}
	seen := make(map[string]int, count)
	for i := range count {
		id := th.items[i].ID
		keys[i+prefix] = transcriptKey{id, seen[id]}
		seen[id]++
	}
	return keys
}

func (a *app) transcript(c *ui.Context) {
	th := a.thread
	var previous []transcriptKey
	var version uint64
	var previousCount, previousPrefix int
	keys := ui.NewMemoFunc(func() []transcriptKey {
		a.observe()
		if a.thread != th {
			return nil
		}
		// A connected snapshot is immutable until applyTimeline. Composer,
		// menu and notice updates need not compare the entire history. The
		// queue boundary and pagination affordance can change separately.
		count, prefix := th.transcriptCount(a.currentChat()), th.historyPrefix()
		if th.ready && version != 0 && version == th.timelineVersion && previousCount == count && previousPrefix == prefix {
			return previous
		}
		version, previousCount, previousPrefix = th.timelineVersion, count, prefix
		previous = th.transcriptKeys(previous, count)
		return previous
	}, func(x, y []transcriptKey) bool {
		// transcriptKeys already checked every ID. It retains the immutable
		// slice exactly when the ordered keys match, including the prefix.
		return len(x) == len(y) && (len(x) == 0 || &x[0] == &y[0])
	})
	rows := make(map[transcriptKey]ui.Element)
	list := ui.List(keys, func(k transcriptKey) transcriptKey { return k }, func(k transcriptKey, row ui.ListRow) {
		if a.thread != th {
			return
		}
		rows[k] = row.Element()
		ui.OnCleanup(func() { delete(rows, k) })
		if k.occurrence < 0 {
			ui.Row().Style(s.Height(44), centerContent).Children(func() {
				ui.Show(func() bool { a.observe(); return a.thread == th && !th.loading }, func() { inlineAction(c, i18n.T("chat_history_more"), nil, a.threadAction(th, a.loadHistory)) })
			})
			return
		}
		a.transcriptRow(c, th, k, row, keys)
	})
	list.Key("transcript")
	viewport.ChatFade(c, list.Element).Style(s.Grow(1), s.Basis(0), s.MinHeight(0))
	th.scroll.mount(a, list, keys, rows)
	a.pullHistory(list.Element)
	a.readingControls(c, a.currentChat(), list.Element, len(keys.Peek()))
}

func (a *app) pullHistory(list ui.Element) {
	th := a.thread
	refreshing := ui.NewSignal(false)
	list.PullToRefresh(refreshing, func() {
		// The header owns the only busy indicator.
		refreshing.Set(false)
		if a.thread == th && a.transcriptVisible() && list.Valid() && th.historyPrefix() != 0 && !th.loading {
			a.loadHistory()
			a.changed()
		}
	})
}

// Only rows with structured content need a secondary snapshot. Plain text
// and streaming Markdown use a comparable key without allocations per token.
type transcriptDetails struct {
	files                 []inbox.Attachment
	steps                 []inbox.Step
	deliveries, published []inbox.Publication
}

func (d transcriptDetails) retain(previous *transcriptDetails) *transcriptDetails {
	if len(d.files)+len(d.steps)+len(d.deliveries)+len(d.published) == 0 {
		return nil
	}
	if previous != nil && slices.Equal(d.steps, previous.steps) &&
		slices.Equal(d.deliveries, previous.deliveries) && slices.Equal(d.published, previous.published) &&
		reflect.DeepEqual(d.files, previous.files) {
		return previous
	}
	// Snapshot mutable counters separately from the host's immutable descriptors.
	d.steps = slices.Clone(d.steps)
	return new(d)
}

// The native list owns membership and reordering. Only mounted rows observe
// presentation changes, including the neighbors that affect sender grouping.
func (a *app) transcriptRow(c *ui.Context, th *thread, key transcriptKey, row ui.ListRow, keys *ui.Memo[[]transcriptKey]) {
	// The new data can reach a row before the list has moved it. Never
	// transiently replace a surviving row with its previous index's content.
	index := func() int {
		i, items := row.Index(), keys.Get()
		if i < 0 || i >= len(items) || items[i] != key {
			i = slices.Index(items, key)
		}
		return i - th.historyPrefix()
	}
	// Project only what the mounted bubble draws. Transport metadata (tool
	// arguments, queue receipts, etc.) must not replace a selection owner.
	type presentation struct {
		stamp, name, avatar, session, tree, root             string
		turn, author, text                                   string
		user, joined, hidden, stopped                        bool
		hasActivity, tasks, group                            bool
		streaming, hasQuestion, hasRetry, hasResult, running bool
		completed                                            int
		question                                             inbox.QuestionPreview
		result                                               inbox.TurnResult
		retry                                                inbox.Retry
		details                                              *transcriptDetails
		font                                                 string
		radius                                               float32
	}
	var previous *transcriptDetails
	ui.DynamicOn(func() presentation {
		a.observe()
		if a.thread != th {
			return presentation{hidden: true}
		}
		ch := a.currentChat()
		i, n := index(), th.transcriptCount(ch)
		if i < 0 || i >= n || th.items[i].ID != key.id {
			return presentation{hidden: true}
		}
		m, joined, hidden := a.messageGroup(ch, i, n)
		if hidden {
			return presentation{hidden: true}
		}
		v := presentation{
			stamp: th.timeBreak(i), joined: joined,
			user: m.User, turn: m.Turn, tree: m.Worktree,
		}
		details := transcriptDetails{files: m.Files}
		if !m.User {
			v.author, v.running = m.Author, m.Running
			details.deliveries = m.Deliveries
			if q := a.messagePrompt(ch, i, n, &m); q != nil {
				v.question, v.hasQuestion = *q, true
			}
			if m.Result != nil {
				v.result, v.hasResult = *m.Result, true
			}
			if m.Retry != nil {
				v.retry, v.hasRetry = *m.Retry, true
			}
			v.stopped = th.showsStopped(m, i, n)
			v.hasActivity = !m.Running && len(m.Activity) > 0
			if len(m.Steps) > 0 {
				tasks := th.liveTasks(ch, n)
				v.tasks = tasks != nil && tasks.ID == m.ID
				if !v.tasks {
					details.steps, v.completed = m.Steps, m.Completed
				}
			}
			if !joined {
				author := a.authorChat(ch, m.Author)
				v.name, v.avatar, v.group = a.replyName(ch, m), author.BotID, author.Group
			}
			if m.Result == nil && m.Retry == nil && m.Text != "" {
				v.session, v.tree = ch.ID, cmp.Or(m.Worktree, ch.Worktree)
				v.root = a.origin(ch.ID, m.Turn, v.tree, "").Root
				details.published = th.turnPublications(m.Turn)
				theme := c.Theme()
				v.font, v.radius = theme.Font, theme.Radius
				// Stream owns the text signal; appending a token must not tear
				// down its parser, image cache, selection or press target.
				if m.Running {
					v.streaming, m.Text = true, ""
				}
			}
		}
		previous = details.retain(previous)
		v.text, v.details = m.Text, previous
		return v
	}, func(v presentation) {
		if v.hidden || a.thread != th {
			return
		}
		ch := a.currentChat()
		i, n := ui.Untrack(index), th.transcriptCount(ch)
		if i >= 0 && i < n && th.items[i].ID == key.id {
			a.message(c, ch, i, n, index, func() bool {
				items := keys.Get()
				return len(items) > 0 && items[len(items)-1] == key
			})
		}
	})
}

func (th *thread) showsStopped(m inbox.Message, index, count int) bool {
	return m.Result == nil && !m.Running && th.stopped != "" && m.Turn == th.stopped &&
		(index+1 == count || th.items[index+1].Turn != m.Turn)
}

func (a *app) message(c *ui.Context, ch inbox.Chat, index, count int, position func() int, last func() bool) {
	th, t := a.thread, &s.Palette
	m, joined, hidden := a.messageGroup(ch, index, count)
	if hidden {
		return
	}
	gap := float32(15)
	if joined {
		gap = 5
	}
	// A new message moves only the final inset. Keep the old row's
	// selection, images and Markdown parser mounted.
	ui.Column().Style(s.Width(s.Fill), s.Padding(func() s.Edges {
		bottom := float32(0)
		if last() {
			bottom = 16
		}
		return s.Pad(gap, 17, bottom, 17)
	})).Children(func() {
		if stamp := th.timeBreak(index); stamp != "" {
			label(c, stamp, 14, t.TextMuted).Style(s.AlignSelf(s.Center), s.MarginBottom(16))
		}
		if !m.User {
			pending := a.messagePrompt(ch, index, count, &m)
			a.reply(c, ch, m, joined, pending, position)
			if th.showsStopped(m, index, count) {
				label(c, i18n.T("chat_stopped_keep_progress"), 14, t.TextMuted).Style(s.AlignSelf(s.Center), s.MarginTop(16))
			}
			if !m.Running && len(m.Deliveries) > 0 {
				ui.Column().Key("deliveries").Style(s.Width(s.Percent(replyWidthPercent)), s.AlignSelf(s.Start), s.MarginTop(5), s.Gap(5)).Children(func() {
					for _, d := range m.Deliveries {
						a.publicationCard(c, d)
					}
				})
			}
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Align(s.End), s.Gap(6)).Children(func() {
			if m.Text != "" {
				th.outgoingPress(outgoingBubble(c, m.Text), m.Text)
			}
			for _, f := range m.Files {
				a.attachmentView(c, f, &m)
			}
		})
	})
}

func outgoingBubble(c *ui.Context, text string) ui.Element {
	return ui.Text(text).Style(s.MaxWidth(s.Percent(81)), messageTextStyle(), s.Padding(10, 14), s.Background(func() s.Color { return accentFill(c.Theme()) }), s.TextColor(outgoingText), s.Radius(18, 18, 5, 18)).Selectable()
}

func (a *app) requestCard(c *ui.Context, q inbox.QuestionPreview) {
	th, t := a.thread, &s.Palette
	glyph, heading := tasksIcon, i18n.T("chat_needs_your_input")
	title := i18n.T("chat_review_pending_requests")
	if q.ID != "" {
		glyph, heading = messages, i18n.T("request_reply_title")
		title = i18n.T("chat_view_question")
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(14), s.Radius(17), s.Background(t.Surface)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() { icon(c, glyph, 18, t.TextMuted); label(c, heading, 15, t.TextMuted) })
		if q.Prompt != "" {
			ui.Text(q.Prompt).Style(s.Width(s.Fill), s.FontSize(16), s.MaxLines(2), s.Ellipsis("…"), s.TextColor(t.Text))
		}
		button(ui.Box().Style(s.Width(s.Fill), s.Height(44), centerContent, s.Radius(13), s.Background(t.Accent.Alpha(.11))), title, a.threadAction(th, func() { a.openChatRequests(q.ID) })).Children(func() { label(c, title, 15, t.Accent) })
	})
}

func (a *app) reply(c *ui.Context, ch inbox.Chat, m inbox.Message, joined bool, pending *inbox.QuestionPreview, position func() int) {
	th, t := a.thread, &s.Palette
	current := func() inbox.Message {
		a.observe()
		if a.thread == th {
			if i := position(); i >= 0 && i < len(th.items) && th.items[i].ID == m.ID && th.items[i].Turn == m.Turn {
				return th.items[i]
			}
		}
		return m
	}
	ui.Column().Style(s.Width(s.Percent(replyWidthPercent)), s.AlignSelf(s.Start), s.Gap(5), s.Align(s.Start)).Children(func() {
		if !joined {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(7)).Children(func() {
				a.chatAvatar(c, a.authorChat(ch, m.Author), 26)
				label(c, a.replyName(ch, m), 14, t.TextMuted).Style(s.Shrink(1), s.Ellipsis("…"))
			})
		}
		switch {
		case m.Result != nil:
			a.turnResultView(c, m)
		case m.Retry != nil:
			retryRow(c, m.Retry)
		case m.Text != "":
			corner := float32(6)
			if joined {
				corner = 9
			}
			bubble := ui.Box().Style(s.MaxWidth(s.Fill), s.MinWidth(0), s.Padding(10, 14), s.Background(t.Surface), s.Radius(corner, 17, 17, 17))
			origin := a.origin(ch.ID, m.Turn, cmp.Or(m.Worktree, ch.Worktree), "")
			md := a.links(th.ctx, origin).Markdown(c)
			blocks := messageBlocks(md)
			bubble.Children(func() {
				if m.Running {
					text := ui.NewMemo(func() string { return current().Text })
					th.replyPress(bubble, markdown.Stream(text, false, md).Element, text.Peek, blocks)
				} else {
					th.replyPress(bubble, markdown.View(m.Text, md).Element, func() string { return m.Text }, blocks)
				}
			})
		}
		for _, f := range m.Files {
			a.attachmentView(c, f, &m)
		}
		working := false
		// Tool and thinking indicators may appear or disappear between
		// tokens. Keep the Markdown stream and its selection mounted.
		if m.Running || len(m.Activity) > 0 {
			th.activityRow(c, current)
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
		} else if m.Running && !working && m.Result == nil && m.Retry == nil {
			ui.Show(func() bool {
				msg := current()
				return a.thread == th && msg.Turn != th.stopped && !a.currentChat().Pending &&
					(msg.Turn == th.thinkingTurn || msg.Text == "" && len(msg.Files) == 0 && len(msg.Deliveries) == 0) &&
					!th.activityRunning(msg)
			}, func() {
				ui.Row().Style(s.Height(32), s.Align(s.Center), s.Gap(7)).Children(func() {
					ui.Spinner().Style(s.Size(14), s.TextColor(t.TextMuted))
					label(c, i18n.T("chat_thinking"), 14, t.TextMuted)
				})
			})
		}
	})
}
