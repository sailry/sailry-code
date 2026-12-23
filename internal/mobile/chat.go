package mobile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/attention"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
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
	timelineVersion            uint64
	admitted                   []inbox.Outgoing
	byTurn                     map[string][]inbox.Publication
	question                   inbox.QuestionPreview
	started                    map[string]int64
	scroll                     transcriptScroll
	older, loading, olderError bool
	observer                   inbox.HistoryLoader
	read                       int64
	position                   readingPosition
	ready, reading, opening    bool
	menu, edit                 string
	selection                  *messageSelection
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
	if ch.ReadOnly {
		if a.overview.Connected {
			a.retireDraft(key, d)
		}
		d = &composer{}
	} else if d == nil {
		d = &composer{}
		a.drafts[key] = d
	}
	a.thread = &thread{composer: d, from: a.page, chat: ch, ctx: ctx, cancel: cancel}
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
		if key := draftKey(th.chat); a.drafts[key] == th.composer && th.editing == 0 && th.empty() && !th.locked() && th.config == nil && th.pending == nil && th.worktree == "" {
			delete(a.drafts, key)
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
	client, repo, host := a.client, a.repo, a.host
	if repo == nil {
		repo = inbox.NewRepository(nil)
	} else if cached, ok := repo.Recent(ch.ID); ok {
		th.applyTimeline(cached)
	}
	go func() {
		publish := latestTimeline(func(fn func()) { a.post(host, fn) }, func(v inbox.Timeline, skipped []inbox.Message) {
			a.deliverTimeline(th, ch.ID, v, skipped)
		})
		err := repo.Stream(th.ctx, client, ch, publish)
		if errors.Is(err, inbox.ErrAccessEnded) {
			a.post(host, func() {
				if a.thread == th {
					a.expireThread(th)
				} else if a.thread == nil || a.thread.composer != th.composer {
					a.retireDraft(draftKey(ch), th.composer)
				}
			})
		} else if err != nil {
			a.post(th.ctx, func() {
				th.ready, th.opening = false, false
				th.observer, th.older, th.loading = nil, false, false
				th.issue = i18n.T("chat_reopen_unavailable")
			})
		}
	}()
}

func (th *thread) applyTimeline(v inbox.Timeline) {
	th.timelineVersion++
	th.updatePosition(v)
	if v.Connected {
		th.opening = false
		th.lastTask = v.LastTask
		th.observeInputs(v.Items)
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
	a.retireDraft(draftKey(th.chat), th.composer)
	a.closeThread()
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
	if v.Connected {
		a.retireUnavailableDrafts(v)
	}
	a.overview = v
	if th := a.thread; th != nil && !th.chat.ReadOnly && th.chat.ID != "" {
		for _, old := range v.Archived {
			if old.ID != th.chat.ID || !old.ContactHistory() {
				continue
			}
			if old.ReadOnly {
				th.clearMessageSelection()
				th.menu = ""
			} else if th.menu == "archive" {
				th.leaveMenu()
			}
			th.chat = old
			break
		}
	}
	if v.Connected {
		a.retryUntil = time.Time{}
	} else if wasLive {
		a.beginRecovery()
	}
	// Invalidate the picker only when a new host snapshot arrives.
	if th := a.thread; th != nil && th.cfg != nil {
		if th.cfg.field == "model" {
			th.cfg.loadModels(v)
		} else {
			th.cfg.models, th.cfg.host = nil, nil
		}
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

func (th *thread) canLoadHistory() bool {
	return th != nil && th.ready && th.older && th.observer != nil && !th.loading && th.ctx.Err() == nil
}

func (a *app) loadHistory() {
	th := a.thread
	if !th.canLoadHistory() {
		return
	}
	th.loading, th.olderError = true, false
	obs := th.observer
	a.changed()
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
	if th.clearMessageSelection() {
		return true
	}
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
	th.menu, th.edit, th.query = "", "", ""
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

func (a *app) messageGroup(ch inbox.Chat, index, count int) (inbox.Message, bool, bool) {
	th := a.thread
	m := th.items[index]
	// A live plan is available through the capsule. Its reserved timeline
	// position must not create an empty bubble or consume the sender header.
	hidden := -1
	if !m.User && (len(m.Steps) > 0 || index > 0 && len(th.items[index-1].Steps) > 0) {
		if tasks := th.liveTasks(ch, count); tasks != nil && tasks.ID == tasks.Turn+"/tasks" && !tasks.Running {
			if tasks.ID == m.ID {
				return m, false, true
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
	return m, joined, false
}

func (a *app) messagePrompt(ch inbox.Chat, index, count int, m *inbox.Message) *inbox.QuestionPreview {
	th := a.thread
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
	return pending
}

func (a *app) replyName(ch inbox.Chat, m inbox.Message) string {
	name := strings.TrimSpace(m.Author)
	if name == "" {
		name = strings.TrimSpace(a.chatBot(ch).Name)
		if name == "" && ch.ProjectID == "" && (ch.Group || ch.BotID != "") {
			name = strings.TrimSpace(ch.Title)
		}
	}
	if name == "" {
		return "Sailry"
	}
	return name
}
