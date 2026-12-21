package mobile

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Outgoing drafts belong to the host, not to the currently visible screen.
// Keep the original request until admission is definitive.
type composer struct {
	quote                           *messageQuote
	editing                         uint64 // reserved text outbox slot
	pending                         *pendingAction
	submitting                      *inbox.Draft
	direct                          *directEcho
	draft, issue, request, worktree string
	sending, attaching              bool
	files                           []inbox.Attachment
	config                          wire.Object
	mentions                        []inbox.Bot
}

func (d *composer) empty() bool {
	return d.quote == nil && strings.TrimSpace(d.draft) == "" && len(d.files) == 0
}
func (d *composer) locked() bool { return d.sending || d.request != "" || d.attaching }

func (a *app) submit(turn string) {
	th := a.thread
	d := th.composer
	if d.sending || d.attaching || d.pending != nil || d.request != "" && turn != "" || turn == "" && d.empty() && d.request == "" {
		return
	}
	ch := a.currentChat()
	if ch.ReadOnly {
		return
	}
	if a.canQueueText(ch, turn) || turn == "" && d.editing != 0 {
		text, long := d.messageText(), a.longEnabled(ch) && a.canRunLong(ch)
		var queued bool
		if d.editing != 0 {
			// An edit must never bypass its reserved slot as a direct send.
			queued = a.canQueueText(ch, turn) && a.outbox.Retry(d.editing, ch, text, long)
		} else {
			queued = a.outbox.Enqueue(ch, text, long)
		}
		if !queued {
			d.issue = i18n.T("chat_queue_failed")
			return
		}
		d.editing = 0
		d.draft, d.issue, th.menu, d.mentions, d.quote = "", "", "", nil, nil
		th.inputSeq++
		if th.active() == "" {
			th.scroll.ScrollToEnd()
		}
		return
	}
	if a.demo == nil && !a.overview.Connected {
		return
	}
	// Keep the hit target stable through touch-up, then release the editor's
	// native selection menu with the old field, even if the host replies late.
	th.inputSeq++
	if a.demo != nil {
		a.simulate(ch, d.messageText(), turn)
		return
	}
	draft := inbox.Draft{LongTask: a.longEnabled(ch) && a.canRunLong(ch), Text: d.messageText(), Files: slices.Clone(d.files), Config: d.config, Worktree: d.worktree}
	for _, b := range d.mentions {
		if d.request != "" || turn != "" {
			break
		}
		if b.Mentioned(d.draft) {
			if !slices.ContainsFunc(a.overview.Members(ch), b.SameMember) {
				d.issue = i18n.T("chat_member_changed")
				return
			}
			draft.Mentions = append(draft.Mentions, b)
		}
	}
	if turn == "" {
		// Direct sends (new sessions, attachments and mentions) bypass the
		// text outbox. Move the draft into the same bar until admission.
		if d.request == "" {
			d.direct = &directEcho{}
		}
		if q := d.quote; q != nil && q.image != nil && q.staged == nil {
			live := th.liveAttachment(*q.image)
			q.image = &live
		}
		d.submitting = &inbox.Draft{Text: d.draft, Files: d.files}
		d.draft, d.files = "", nil
	}
	d.sending, d.issue = true, ""
	th.menu = ""
	client, overview, host, request := a.client, a.overview, a.host, d.request
	echo, quote := d.direct, d.quote
	go func() {
		var staged *inbox.Attachment
		if turn == "" && request == "" && quote != nil && quote.image != nil {
			file, err := quote.stage(host, client, ch)
			if err != nil {
				a.post(host, func() {
					d.restoreSubmission()
					d.sending, d.issue = false, i18n.T("attachment_upload_failed")
					a.finishFailure()
				})
				return
			}
			staged = &file
			draft.Files = append(draft.Files, file)
		}
		ctx, cancel := context.WithTimeout(host, 45*time.Second)
		defer cancel()
		var err error
		var admitted inbox.Chat
		switch {
		case request != "":
			// Keep the original image in the local queue preview, but only
			// resolve the retained request. Never stage or submit it again.
			if quote != nil && quote.staged != nil {
				draft.Files = append(draft.Files, *quote.staged)
			}
			admitted, err = inbox.Check(ctx, client, ch, request)
		case turn != "":
			err = inbox.Stop(ctx, client, ch, turn)
		case ch.ID == "":
			admitted, err = inbox.Start(ctx, client, overview, ch, draft)
		default:
			admitted, err = inbox.SubmitTurnWithID(ctx, client, ch, draft, echo.prepared)
		}
		a.post(host, func() {
			defer a.finishFailure()
			d.sending = false
			if err != nil {
				if staged != nil {
					quote.staged = staged
				}
				d.restoreSubmission()
				th.commandFailed(err, turn == "", nil)
				return
			}
			if turn != "" {
				th.stopped = turn
				return
			}
			// A late receipt may follow a revocation and a new draft for this chat.
			if key := draftKey(ch); a.drafts[key] == d {
				delete(a.drafts, key)
			}
			*d = composer{}
			active := a.thread
			if active == nil || active.composer != d {
				return
			}
			if !echo.observed(admitted.ReceiptTurn()) {
				active.rememberSubmission(admitted, draft)
			}
			if active.active() == "" {
				active.scroll.ScrollToEnd()
			}
			if ch.ID == "" && admitted.ID != "" {
				if admitted.Title == "" {
					admitted.Title = ch.Title
				}
				active.chat = admitted
				a.watchThread()
			}
			a.drafts[draftKey(active.chat)] = d
		})
	}()
}

func (th *thread) mentionTrigger() string {
	if i := strings.LastIndex(th.draft, "@"); i >= 0 && (i == 0 || strings.ContainsAny(th.draft[i-1:i], " \n\t")) && !strings.ContainsAny(th.draft[i:], " \n\t") {
		return th.draft[i:]
	}
	return ""
}

func (a *app) matchingMembers(ch inbox.Chat) []inbox.Bot {
	th := a.thread
	filter := strings.ToLower(strings.TrimPrefix(th.mentionTrigger(), "@"))
	members := a.overview.Members(ch)
	members = slices.DeleteFunc(members, func(b inbox.Bot) bool { return !strings.Contains(strings.ToLower(b.Name), filter) })
	return members
}

func (th *thread) composerIssue() string {
	issue := th.issue
	if th.menu == "quick" || th.menu == "queue" {
		issue = ""
	}
	return issue
}

type composerGeometry struct {
	room, strip                     float32
	tray, mentions, compact, expand bool
}

func (th *thread) measureComposer(ch inbox.Chat, room float32, issue string) composerGeometry {
	var height float32
	// A tall IME can leave less than 250 DIP for the entire conversation.
	// Reserve the send action and staged files first.
	tray := th.menu == "attach" || th.menu == "quick" && th.cfg != nil && th.cfg.tray
	mentions := th.editing == 0 && !tray && (th.menu == "members" || ch.Group && th.mentionTrigger() != "")
	available := room
	if issue != "" {
		room -= 84
	}
	if tray {
		room -= 106
	}
	if mentions {
		room -= 54
	}
	if len(th.files) > 0 {
		room -= 62
	}
	if th.quote != nil && th.submitting == nil {
		room -= 48
	}
	if th.attaching {
		room -= 48
	}
	compact := room < 66
	if compact {
		height = min(62, max(0, available-54))
		room = available - height
	}
	return composerGeometry{room: room, strip: height, tray: tray, mentions: mentions, compact: compact, expand: room >= 110 && available >= 155}
}

func (th *thread) toggleAttachments() {
	th.inputSeq++
	th.issue = ""
	if th.menu == "" {
		th.menu = "attach"
	} else {
		th.menu = ""
	}
}

func (a *app) chooseLongTask(ch inbox.Chat) {
	if a.canRunLong(ch) || a.longEnabled(ch) {
		a.toggleLong()
	} else {
		a.thread.issue = i18n.T("config_long_task_requirement")
	}
}

type composerAction struct {
	turn            string
	empty, disabled bool
}

func (a *app) composerAction(ch inbox.Chat, active string, composing bool) composerAction {
	empty := a.thread.empty()
	// A marked word is a pending send, never a request to stop the running turn.
	if !empty || composing {
		active = ""
	}
	offline := a.demo == nil && !a.overview.Connected
	disabled := offline && !a.canQueueText(ch, active) || a.thread.locked() || composing || active == "" && empty
	return composerAction{turn: active, empty: empty, disabled: disabled}
}

func (th *thread) insertMention(b inbox.Bot) {
	th.draft = strings.TrimSuffix(th.draft, th.mentionTrigger())
	if th.draft != "" && !strings.HasSuffix(th.draft, " ") {
		th.draft += " "
	}
	th.draft += "@" + b.Name + " "
	th.mentions = slices.DeleteFunc(th.mentions, func(m inbox.Bot) bool { return m.ID == b.ID || m.Name == b.Name })
	th.mentions = append(th.mentions, b)
	th.menu = ""
}
