package mobile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (th *thread) menuTitle() string {
	title := i18n.T("chat_settings")
	switch th.menu {
	case "artifacts":
		title = i18n.T("chat_artifacts")
	case "config":
		title = i18n.T("chat_model_and_permissions")
	case "find":
		title = i18n.T("chat_search_this_chat")
	}
	return title
}

func (a *app) chatDrawer(c *ui.Context, title string, height float32, content func()) {
	a.chatDrawerLayout(c, title, height, false, content)
}

func (a *app) renameChat(ch inbox.Chat) {
	th := a.thread
	name := strings.TrimSpace(th.edit)
	if name == "" {
		th.issue = i18n.T("chat_enter_a_title")
		return
	}
	a.chatAction("rename_session", wire.Object{"session": ch.ID, "expected_revision": ch.Revision(), "title": name}, func(wire.Object) {
		if a.demo != nil {
			for i, v := range a.overview.Chats {
				if v.ID == ch.ID {
					a.overview.Chats[i].Title = name
				}
			}
		}
		if th.menu == "rename" {
			th.leaveMenu()
		}
	})
}

func (a *app) archiveChat(ch inbox.Chat) {
	th := a.thread
	a.chatAction("set_session_archived", wire.Object{"session": ch.ID, "expected_revision": ch.Revision(), "archived": true}, func(wire.Object) {
		if a.demo != nil {
			if ch.BotID != "" && ch.ProjectID == "" {
				ch.ReadOnly, ch.BotHistory = ch.Group, !ch.Group
			}
			a.overview.Archived = append(a.overview.Archived, ch)
			a.overview.Chats = slices.DeleteFunc(a.overview.Chats, func(v inbox.Chat) bool { return v.ID == ch.ID })
		}
		th.menu = ""
		a.back()
	})
}

type pendingAction struct {
	// An empty request requires manual verification and cannot be resolved.
	request string
	done    func(wire.Object)
}

// A released request is no longer queryable. With an unknown outcome the
// operation may already have happened, so require verification before enabling
// another send or mutation. Do not keep the private request or its callback.
func (th *thread) commandFailed(err error, submission bool, done func(wire.Object)) {
	th.issue = i18n.T("chat_check_connection")
	verify := errors.Is(err, inbox.ErrMissingReceipt)
	var fault *wire.CommandError
	if errors.As(err, &fault) {
		if fault.Released {
			th.request, th.pending = "", nil
		}
		switch fault.Fault.Code {
		case "outcome_unknown":
			if fault.Released || fault.Request == "" {
				verify = true
			} else if submission {
				th.request = fault.Request
			} else {
				th.pending = &pendingAction{request: fault.Request, done: done}
			}
		case "conflict", "revision_conflict":
			if th.menu == "queue" && !submission && th.pending == nil {
				// The host can claim the input between opening the drawer and acting.
				th.confirmSend = false
				th.leaveMenu()
				th.issue = i18n.T("chat_queue_changed")
			} else if fault.Fault.Code == "revision_conflict" {
				th.issue = i18n.T("chat_reopen_changed")
			}
		}
	}
	if verify {
		th.request, th.pending = "", &pendingAction{}
		th.issue = i18n.T("chat_unknown_result")
		if th.menu == "quick" {
			th.leaveMenu()
		}
	} else if th.pending != nil || th.request != "" {
		th.issue = i18n.T("chat_result_pending")
	}
}

// Settlement only asks the host about an existing mutation. Never issue
// another mutation to discover whether it was accepted.
func (a *app) chatAction(kind string, data wire.Object, done func(wire.Object)) {
	th := a.thread
	if th.locked() || (kind == "") != (th.pending != nil) || th.pending != nil && th.pending.request == "" {
		return
	}
	if a.demo != nil {
		if done != nil {
			done(nil)
		}
		return
	}
	if !a.overview.Connected {
		th.issue = i18n.T("chat_waiting_for_connection")
		return
	}
	th.sending, th.issue = true, ""
	client, pending, host := a.client, th.pending, a.host
	if pending != nil {
		done = pending.done
	}
	go func() {
		ctx, cancel := context.WithTimeout(host, 35*time.Second)
		defer cancel()
		var reply wire.Object
		var err error
		if pending != nil {
			if resolver, ok := client.(interface {
				Resolve(context.Context, string) (wire.Object, error)
			}); ok {
				reply, err = resolver.Resolve(ctx, pending.request)
			} else {
				err = errors.New("command outcome unavailable")
			}
		} else {
			reply, err = client.Command(ctx, wire.Object{"kind": kind, "data": data})
		}
		a.post(host, func() { a.finishChatAction(th, kind, done, reply, err) })
	}()
}

func (a *app) finishChatAction(th *thread, kind string, done func(wire.Object), reply wire.Object, err error) {
	defer a.finishFailure()
	th.sending = false
	if th.retired {
		return
	}
	if a.thread != th || a.page != chat {
		done = nil
	}
	if err != nil {
		th.commandFailed(err, false, done)
		// Guidance has already left the queue, so the menu cannot identify a stale item.
		var fault *wire.CommandError
		if kind == "guide_queued_turn" && th.pending == nil && errors.As(err, &fault) &&
			(fault.Fault.Code == "conflict" || fault.Fault.Code == "revision_conflict") {
			th.issue = i18n.T("chat_queue_changed")
		}
		return
	}
	th.pending = nil
	if done != nil {
		done(reply)
	}
}

var (
	guideIcon    = glyph("<path d='m14 4 7 7-7 7v-4H9q-4 0-6 5Q3 8 11 8h3Z'/>")
	withdrawIcon = glyph("<path d='M8 5 3 10l5 5M3 10h11a5 5 0 1 1 0 10h-3'/>")
)

func (th *thread) manageQueue(turn string) {
	th.inputSeq++
	th.statusPanel = ""
	th.menu, th.queueTurn, th.confirmSend = "queue", turn, false
}

type queueSelection struct {
	index                           int
	turn, revision, active, preview string
	guidance, confirm               bool
}

func (th *thread) queueSelection() queueSelection {
	i := slices.IndexFunc(th.items, func(m inbox.Message) bool { return m.Queued && m.Turn == th.queueTurn && m.QueueItem != nil })
	q := queueSelection{index: i, turn: th.queueTurn}
	if i >= 0 {
		m := th.items[i]
		q.revision = wire.Encode(m.QueueItem["revision"])
		q.active = th.active()
		q.preview = queuePreview(m)
		q.guidance = m.QueueItem["guidance"] != nil
		// A different message or recipient requires a new decision.
		q.confirm = th.confirmSend && th.queueRevision == q.revision && th.queueActive == q.active
	}
	return q
}

func (a *app) queueDrawer(c *ui.Context, q queueSelection) {
	th, i := a.thread, q.index
	if i < 0 {
		a.chatDrawer(c, i18n.T("chat_queued_message"), 80, func() { hint(c, i18n.T("chat_no_longer_queued")) })
		return
	}
	m := th.items[i]
	revision := q.revision
	perform := func(kind, recipient string) {
		// The timeline may have advanced since this button was laid out.
		if a.thread != th || th.menu != "queue" || th.queueTurn != m.Turn || i >= len(th.items) || th.locked() || th.pending != nil {
			return
		}
		current := th.items[i]
		if !current.Queued || current.Turn != m.Turn || current.QueueItem == nil || wire.Encode(current.QueueItem["revision"]) != revision ||
			kind == "send_queued_turn" && (!th.confirmSend || th.queueActive != th.active() || th.queueRevision != revision) ||
			kind == "guide_queued_turn" && (recipient != th.active() || current.QueueItem["guidance"] != nil) {
			th.confirmSend = false
			return
		}
		if a.demo != nil {
			a.sampleQueue(kind, i)
			th.confirmSend = false
			th.leaveMenu()
			return
		}
		data := wire.Object{"turn": m.Turn, "expected_revision": m.QueueItem["revision"]}
		if kind == "guide_queued_turn" {
			data["recipient"] = recipient
			// Keep the mutation lock and recovery controls in the chat, not the drawer.
			th.confirmSend = false
			th.leaveMenu()
			a.chatAction(kind, data, nil)
			return
		}
		a.chatAction(kind, data, func(wire.Object) {
			if th.menu == "queue" && th.queueTurn == m.Turn {
				th.confirmSend = false
				th.leaveMenu()
			}
		})
	}
	if q.confirm {
		a.chatDrawer(c, i18n.T("chat_send_now"), 140, func() {
			if th.queueActive == "" {
				hint(c, i18n.T("chat_send_now_prompt"))
			} else {
				queueWarning(c)
			}
			drawerActions(c, i18n.T("chat_send_now"), true, a.back, a.action(func() { perform("send_queued_turn", "") }))
		})
		return
	}
	active := q.active
	guide := active != "" && !q.guidance
	height := float32(206)
	if guide {
		height += 56
	}
	a.chatDrawer(c, i18n.T("chat_queued_message"), height, func() {
		queueText(c, q.preview)
		card(c, func() {
			if guide {
				row(c, i18n.T("chat_guide_current_task"), "", guideIcon, a.action(func() { perform("guide_queued_turn", active) }))
				line(c, 48)
			}
			row(c, i18n.T("chat_send_now"), "", send, a.action(func() {
				th.queueRevision, th.queueActive = revision, active
				th.confirmSend = true
			}))
			line(c, 48)
			row(c, i18n.T("chat_withdraw"), "", withdrawIcon, a.action(func() {
				if m.QueueItem["guidance"] != nil {
					perform("withdraw_guidance", "")
				} else {
					perform("remove_queued_turn", "")
				}
			}))
		})
	})
}
