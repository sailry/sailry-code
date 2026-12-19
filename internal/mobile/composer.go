package mobile

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

// Outgoing drafts belong to the host, not to the currently visible screen.
// Keep the original request until admission is definitive.
type composer struct {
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

func (d *composer) empty() bool  { return strings.TrimSpace(d.draft) == "" && len(d.files) == 0 }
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
		text, long := strings.TrimSpace(d.draft), a.longEnabled(ch) && a.canRunLong(ch)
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
		d.draft, d.issue, th.menu, d.mentions = "", "", "", nil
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
		a.simulate(ch, strings.TrimSpace(d.draft), turn)
		return
	}
	draft := inbox.Draft{LongTask: a.longEnabled(ch) && a.canRunLong(ch), Text: strings.TrimSpace(d.draft), Files: slices.Clone(d.files), Config: d.config, Worktree: d.worktree}
	for _, b := range d.mentions {
		if d.request != "" || turn != "" {
			break
		}
		if b.Mentioned(draft.Text) {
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
		d.submitting = &inbox.Draft{Text: d.draft, Files: d.files}
		d.draft, d.files = "", nil
	}
	d.sending, d.issue = true, ""
	th.menu = ""
	client, overview, host, request := a.client, a.overview, a.host, d.request
	echo := d.direct
	go func() {
		ctx, cancel := context.WithTimeout(host, 45*time.Second)
		defer cancel()
		var err error
		var admitted inbox.Chat
		switch {
		case request != "":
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
				if d.submitting != nil {
					d.draft, d.files = d.submitting.Text, d.submitting.Files
					d.submitting = nil
				}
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
			active.rememberSubmission(admitted, draft)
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

func (a *app) composerView(c *ui.Context, ch inbox.Chat, room float32) {
	th, t := a.thread, c.Theme()
	issue := th.issue
	if th.menu == "quick" || th.menu == "queue" {
		issue = ""
	}
	if issue != "" && (th.pending != nil || th.request != "") {
		hint(c, issue)
	}
	offline := a.demo == nil && !a.overview.Connected
	if th.pending != nil {
		a.pendingControl(c)
		return
	}
	if th.request != "" {
		if !offline {
			primary(c, i18n.T("composer_check_send_status"), func() { a.submit("") })
		}
		return
	}
	active := th.active()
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
	if th.attaching {
		room -= 48
	}
	compact := room < 66
	if compact {
		height := min(62, max(0, available-54))
		if height > 0 {
			a.compactDraft(c, ch, height, issue, tray, mentions)
		}
		room = available - height
	} else if issue != "" {
		hint(c, issue)
	}
	if !compact {
		if th.attaching {
			hint(c, i18n.T("composer_preparing_attachment"))
		}
		if len(th.files) > 0 {
			a.filesBar(c)
		}
		if mentions {
			a.mentionBar(c, ch)
		}
	}
	placeholder := i18n.T("common_message")
	if active != "" {
		placeholder = i18n.T("composer_queue_a_message")
	}
	panel := ui.Column(c.Key("composer")).Shrink(0).Margin(5, 13, 6, 13).Padding(4, 6).Background(t.Surface)
	if room < 66 {
		panel.Margin(2, 13).Padding(2, 6)
	}
	shadow := composerShadow
	if t.Dark {
		shadow = dockShadow
	}
	panel.Shadow(0, 5, 22, 0, shadow).Children(func() {
		// A single editor keeps its native selection, undo history and marked
		// text while the buttons move into the second row.
		var inputs form.Fields
		const lineHeight = 24
		lines := min(5, max(1, 1+int((room-118)/lineHeight)))
		input := inputs.Editor(c.Key(th.inputSeq), &th.draft, true).Placeholder(placeholder).Label(placeholder).
			MinHeight(44).Lines(1, lines).Background(ui.Transparent).Border(0, t.Border).
			FontSize(16).FixedLineHeight(lineHeight).FocusRing(false).Disabled(th.sending)
		focused := input.Focused()
		if focused && th.menu == "attach" {
			th.menu = ""
		}
		var target float32
		expand := room >= 110 && available >= 155
		if expand && (focused || th.draft != "" || inputs.Composing || tray || th.menu == "members" || th.menu == "quick") {
			target = 1
		}
		amount := panel.Animate("editor", target, 160*time.Millisecond)
		if !expand {
			amount = 0
		}
		border := t.Border
		if focused {
			border = t.Accent.Alpha(.33)
		}
		panel.Border(1, border).Radius(27 - 4*amount)
		input.ZIndex(1).MarginLeft(48*(1-amount)).MarginRight(48*(1-amount)).Padding((44-lineHeight)/2, 11*amount)
		ui.Row(c.Key("controls")).FillWidth().Height(44).MarginTop(-44 * (1 - amount)).AlignItems(ui.Center).Gap(4).Children(func() {
			button(ui.Box(c).Size(44, 44).Shrink(0).Radius(22).Center().Disabled(th.editing != 0 || th.locked() || inputs.Composing), i18n.T("common_more_actions"), func() {
				th.inputSeq++
				th.issue = ""
				if th.menu == "" {
					th.menu = "attach"
				} else {
					th.menu = ""
				}
			}).Children(func() {
				var angle float32
				if tray || th.menu == "members" {
					angle = 45
				}
				i := icon(c, plus, 22, t.Text)
				i.Rotate(i.Animate("open", angle, 165*time.Millisecond))
			})
			if target > 0 && amount > .5 {
				ui.Row(c.Key("options")).Grow(1).Basis(0).MinWidth(0).AlignItems(ui.Center).Opacity(amount).Children(func() {
					a.longTaskButton(c, ch, th.locked() || inputs.Composing)
					a.composerOptions(c, ch, th.locked() || inputs.Composing)
				})
			} else {
				ui.Box(c).Grow(1).IgnoreInput(true)
			}
			title, glyph, bg, fg := i18n.T("composer_send"), send, accentFill(t), outgoingText
			// A marked word is a pending send, never a request to stop the running turn.
			if active != "" && th.empty() && !inputs.Composing {
				title, glyph, bg, fg = i18n.T("composer_stop"), stop, t.Accent.Alpha(.14), t.Accent
			} else {
				active = ""
			}
			disabled := offline && !a.canQueueText(ch, active) || th.locked() || inputs.Composing || active == "" && th.empty()
			if disabled && active == "" && th.empty() {
				bg, fg = t.SurfaceHover, t.TextMuted
			}
			button(ui.Box(c.Key("action")).Size(44, 44).Shrink(0).Radius(22).Center().Disabled(disabled), title, func() { a.submit(active) }).Children(func() {
				ui.Box(c).Size(39, 39).Radius(20).Center().Background(bg).Children(func() { icon(c, glyph, 22, fg) })
			})
		})
	})
	if tray && !compact {
		a.attachMenu(c, ch)
	}
}

func (a *app) longTaskButton(c *ui.Context, ch inbox.Chat, disabled bool) {
	t := c.Theme()
	ink, title := t.TextMuted, i18n.T("common_enable_long_tasks")
	if a.longEnabled(ch) {
		ink, title = t.Accent, i18n.T("common_disable_long_tasks")
	}
	button(ui.Box(c.Key("long")).Size(44, 44).Shrink(0).Center().AccessSelected(a.longEnabled(ch)).Disabled(disabled), title, func() {
		if a.canRunLong(ch) || a.longEnabled(ch) {
			a.toggleLong()
		} else {
			a.thread.issue = i18n.T("config_long_task_requirement")
		}
	}).Children(func() { icon(c, clockIcon, 22, ink) })
}

// Show model and permission controls only when the input is expanded.
func (a *app) composerOptions(c *ui.Context, ch inbox.Chat, disabled bool) {
	t, config := c.Theme(), a.configFor(ch)
	if scope := a.permissionScope(ch); scope != inbox.PermissionAskOnly {
		value := a.permissionFor(ch, scope)
		symbol, color := permissionIcon(t, value)
		button(ui.Box(c).Size(44, 44).Center().Disabled(disabled), i18n.T("common_permissions")+i18n.T("common_clause_separator")+permissionName(value), func() {
			a.openConfiguration("permission")
		}).Children(func() {
			if value == "full" {
				ui.Box(c).Size(38, 38).Radius(19).Background(t.Warning.Alpha(.12)).Center().Children(func() { icon(c, symbol, 22, color) })
			} else {
				icon(c, symbol, 22, color)
			}
		})
	}
	ui.Box(c).Grow(1)
	name := wire.String(config, "model")
	if name == "" {
		name = i18n.T("config_host_default")
	}
	button(ui.Box(c.Key("model")).Size(44, 44).Center().Disabled(disabled), i18n.T("common_model")+i18n.T("common_clause_separator")+name, func() {
		a.openConfiguration("model")
	}).Children(func() { icon(c, modelsIcon, 22, t.TextMuted) })

}

func (th *thread) mentionTrigger() string {
	if i := strings.LastIndex(th.draft, "@"); i >= 0 && (i == 0 || strings.ContainsAny(th.draft[i-1:i], " \n\t")) && !strings.ContainsAny(th.draft[i:], " \n\t") {
		return th.draft[i:]
	}
	return ""
}

// When the keyboard leaves too little height to stack draft controls,
// share one horizontal strip. Keep the editor mounted below the strip.
func (a *app) compactDraft(c *ui.Context, ch inbox.Chat, h float32, issue string, tray, mentions bool) {
	th := a.thread
	width := max(1, viewport.ContentWidth(c)-26)
	viewport.Strip(c.Key("draft-strip")).Height(h).Shrink(0).Children(func() {
		ui.Row(c).Height(h).AlignItems(ui.Center).PaddingX(13).Gap(8).Children(func() {
			if issue != "" || th.attaching {
				if issue == "" {
					issue = i18n.T("composer_preparing_attachment")
				}
				viewport.Scroll(c).Width(min(width, 340)).MaxHeight(h).Children(func() {
					ui.Text(c, issue).FontSize(14).TextColor(c.Theme().TextMuted).PaddingX(6)
				})
			}
			if tray {
				ui.Row(c).Width(min(width, 360)).Height(h).Radius(18).Background(c.Theme().Surface).AlignItems(ui.Center).Children(func() {
					a.attachmentActions(c, ch, func(c *ui.Context, title string, s *ui.SVG, ink ui.Color, fn func()) {
						button(ui.Box(c.Key(title)).Height(44).Grow(1).Basis(0).Center(), title, fn).Children(func() { icon(c, s, 22, ink) })
					})
				})
			} else if mentions {
				a.mentionButtons(c, a.matchingMembers(ch), 94, min(54, h))
			}
			for i, f := range th.files {
				ui.Column(c.Key(i)).Width(min(276, width)).Children(func() { a.draftFileCard(c, f, i, h) })
			}
		})
	})
}

func (a *app) matchingMembers(ch inbox.Chat) []inbox.Bot {
	th := a.thread
	filter := strings.ToLower(strings.TrimPrefix(th.mentionTrigger(), "@"))
	members := a.overview.Members(ch)
	members = slices.DeleteFunc(members, func(b inbox.Bot) bool { return !strings.Contains(strings.ToLower(b.Name), filter) })
	return members
}

func (a *app) mentionBar(c *ui.Context, ch inbox.Chat) {
	t, members := c.Theme(), a.matchingMembers(ch)
	if len(members) == 0 {
		return
	}
	available := max(0, viewport.ContentWidth(c)-26)
	width := max(float32(94), available/float32(len(members)))
	ui.Box(c.Key("mentions")).Height(54).MarginX(13).Radius(19).ClipInset(0, 0, 0, 0, 19).Background(t.Surface).Transition(reveal).Shrink(0).Children(func() {
		ui.ScrollHorizontal(c).Fill().Scrollbars(false).Children(func() {
			ui.Row(c).Height(54).Children(func() {
				a.mentionButtons(c, members, width, 54)
			})
		})
	})
}

func (a *app) mentionButtons(c *ui.Context, members []inbox.Bot, width, height float32) {
	th, t := a.thread, c.Theme()
	for _, b := range members {
		button(ui.Row(c.Key(b.ID)).Width(width).Height(height).Center().Gap(7).PaddingX(8).Disabled(th.locked() || th.pending != nil), b.Name, func() {
			th.draft = strings.TrimSuffix(th.draft, th.mentionTrigger())
			if th.draft != "" && !strings.HasSuffix(th.draft, " ") {
				th.draft += " "
			}
			th.draft += "@" + b.Name + " "
			th.mentions = slices.DeleteFunc(th.mentions, func(m inbox.Bot) bool { return m.ID == b.ID || m.Name == b.Name })
			th.mentions = append(th.mentions, b)
			th.menu = ""
		}).Children(func() {
			a.avatar(c, b.ID, false, 30)
			label(c, b.Name, 15, t.Text).Shrink(1)
		})
	}
}
