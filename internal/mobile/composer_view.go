package mobile

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) composerView(c *ui.Context, ch inbox.Chat, room func() float32) {
	th := a.thread
	current := func() inbox.Chat {
		a.observe()
		if a.thread != th {
			return ch
		}
		return a.currentChat()
	}
	ui.Show(func() bool {
		a.observe()
		return th.pending != nil || th.request != ""
	}, func() {
		type recovery struct {
			issue     string
			pending   *pendingAction
			connected bool
		}
		ui.DynamicOn(func() recovery {
			a.observe()
			return recovery{th.composerIssue(), th.pending, a.demo != nil || a.overview.Connected}
		}, func(r recovery) {
			if r.issue != "" {
				hint(c, r.issue)
			}
			if r.pending != nil {
				a.pendingControl(c)
			} else if r.connected {
				primary(c, i18n.T("composer_check_send_status"), a.action(func() { a.submit("") }))
			}
		})
	}, func() {
		geometry := ui.NewMemo(func() composerGeometry {
			return th.measureComposer(current(), room(), th.composerIssue())
		})
		// Staged content can move into a compact strip without moving the editor.
		ui.Show(func() bool { return geometry.Get().compact }, func() {
			type strip struct {
				issue                              string
				height                             float32
				attaching, tray, mentions, session bool
				quote                              *messageQuote
				count                              int
				ids, revisions                     [inbox.MaxAttachments]string
			}
			ui.DynamicOn(func() strip {
				chat, g := current(), geometry.Get()
				v := strip{issue: th.composerIssue(), height: g.strip, attaching: th.attaching, tray: g.tray, mentions: g.mentions, session: chat.ID != "", count: len(th.files), quote: th.visibleQuote()}
				for i, f := range th.files {
					v.ids[i], v.revisions[i] = wire.String(f.Item, "id"), attachmentRevision(f)
				}
				return v
			}, func(v strip) {
				if a.thread == th && v.height > 0 {
					a.compactDraft(c, a.currentChat(), v.height, v.issue, v.tray, v.mentions)
				}
			})
		}, func() {
			ui.DynamicOn(func() string { a.observe(); return th.composerIssue() }, func(issue string) {
				if issue != "" {
					hint(c, issue)
				}
			})
			ui.Show(func() bool { a.observe(); return th.attaching }, func() { hint(c, i18n.T("composer_preparing_attachment")) })
			a.filesBar(c)
			ui.DynamicOn(func() *messageQuote { a.observe(); return th.visibleQuote() }, func(q *messageQuote) {
				if q != nil && a.thread == th {
					ui.Column().Style(s.MarginX(13), s.Shrink(0)).Children(func() { a.quoteBar(c, q, 48) })
				}
			})
			ui.Show(func() bool { return geometry.Get().mentions }, func() { a.mentionBar(c, a.currentChat()) })
		})
		a.draftEditor(c, current, geometry)
		type trayState struct{ open, session bool }
		ui.DynamicOn(func() trayState {
			g := geometry.Get()
			if !g.tray || g.compact {
				return trayState{}
			}
			chat := current()
			return trayState{true, chat.ID != ""}
		}, func(v trayState) {
			if v.open && a.thread == th {
				a.attachMenu(c, a.currentChat())
			}
		})
	})
}

func (a *app) longTaskButton(c *ui.Context, ch inbox.Chat, disabled bool) {
	t := &s.Palette
	enabled := a.longEnabled(ch)
	ink, title := t.TextMuted, i18n.T("common_enable_long_tasks")
	if enabled {
		ink, title = t.Accent, i18n.T("common_disable_long_tasks")
	}
	button(ui.Box().Key("long").Style(s.Size(44), s.Shrink(0), centerContent).AccessSelected(enabled).Disabled(disabled), title, a.action(func() {
		a.chooseLongTask(a.currentChat())
	})).Children(func() { icon(c, clockIcon, 22, ink) })
}

func (a *app) composerOptions(c *ui.Context, ch inbox.Chat, disabled bool) {
	t := &s.Palette
	if scope := a.permissionScope(ch); scope != inbox.PermissionAskOnly {
		value := a.permissionFor(ch, scope)
		symbol, color := permissionIcon(c, value)
		button(ui.Box().Style(s.Size(44), centerContent).Disabled(disabled), i18n.T("common_permissions")+i18n.T("common_clause_separator")+permissionName(value), a.action(func() {
			a.openConfiguration("permission")
		})).Children(func() {
			if value == "full" {
				ui.Box().Style(s.Size(38), s.Radius(19), s.Background(t.Warning.Alpha(.12)), centerContent).Children(func() { icon(c, symbol, 22, color) })
			} else {
				icon(c, symbol, 22, color)
			}
		})
	}
	ui.Box().Style(s.Grow(1))
	name := wire.String(a.configFor(ch), "model")
	if name == "" {
		name = i18n.T("config_host_default")
	}
	button(ui.Box().Key("model").Style(s.Size(44), centerContent).Disabled(disabled), i18n.T("common_model")+i18n.T("common_clause_separator")+name, a.action(func() { a.openConfiguration("model") })).Children(func() { icon(c, modelsIcon, 22, t.TextMuted) })
}

func (a *app) compactDraft(c *ui.Context, ch inbox.Chat, h float32, issue string, tray, mentions bool) {
	th := a.thread
	width := func() float32 { return max(1, viewport.ContentWidth(c)-26) }
	viewport.Strip(c).Key("draft-strip").Style(s.Height(h), s.Shrink(0)).Children(func() {
		ui.Row().Style(s.Height(h), s.Align(s.Center), s.PaddingX(13), s.Gap(8)).Children(func() {
			if issue != "" || th.attaching {
				if issue == "" {
					issue = i18n.T("composer_preparing_attachment")
				}
				viewport.Scroll(c).Style(s.Width(func() float32 { return min(width(), 340) }), s.MaxHeight(h)).Children(func() {
					ui.Text(issue).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.PaddingX(6))
				})
			}
			if tray {
				ui.Row().Style(s.Width(func() float32 { return min(width(), 360) }), s.Height(h), s.Radius(18), s.Background(s.Palette.Surface), s.Align(s.Center)).Children(func() {
					a.attachmentActions(c, ch, func(c *ui.Context, title string, glyph *ui.SVG, ink s.Color, fn func()) {
						button(ui.Box().Key(title).Style(s.Height(44), s.Grow(1), s.Basis(0), centerContent), title, fn).Children(func() { icon(c, glyph, 22, ink) })
					})
				})
			} else if mentions {
				a.memberChoices(func(members []inbox.Bot) { a.mentionButtons(c, members, 94, min(54, h)) })
			}
			if q := th.visibleQuote(); q != nil {
				ui.Column().Style(s.Width(func() float32 { return min(276, width()) })).Children(func() { a.quoteBar(c, q, min(h, 48)) })
			}
			for i, f := range th.files {
				ui.Column().Key(i).Style(s.Width(func() float32 { return min(276, width()) })).Children(func() { a.draftFileCard(c, f, i, h) })
			}
		})
	})
}

func (a *app) mentionBar(c *ui.Context, ch inbox.Chat) {
	a.memberChoices(func(members []inbox.Bot) {
		if len(members) == 0 {
			return
		}
		available := max(0, viewport.ContentWidth(c)-26)
		width := max(float32(94), available/float32(len(members)))
		ui.Box().Key("mentions").Style(s.Height(54), s.MarginX(13), s.Radius(19), s.ClipInset(s.Inset{Radius: 19}), s.Background(s.Palette.Surface), reveal, s.Shrink(0)).Children(func() {
			ui.Row().Style(s.Overflow(s.ScrollX), s.Size(s.Fill)).Scrollbars(false).Children(func() {
				ui.Row().Style(s.Height(54)).Children(func() { a.mentionButtons(c, members, width, 54) })
			})
		})
	})
}

func (a *app) memberChoices(show func([]inbox.Bot)) {
	th := a.thread
	members := ui.NewMemoFunc(func() []inbox.Bot {
		a.observe()
		if a.thread != th {
			return nil
		}
		return a.matchingMembers(a.currentChat())
	}, func(x, y []inbox.Bot) bool { return slices.EqualFunc(x, y, inbox.Bot.SameMember) })
	ui.Dynamic(func() { show(members.Get()) })
}

func (a *app) mentionButtons(c *ui.Context, members []inbox.Bot, width, height float32) {
	th, t := a.thread, &s.Palette
	for _, b := range members {
		button(ui.Row().Key(b.ID).Style(s.Width(width), s.Height(height), centerContent, s.Gap(7), s.PaddingX(8)).Disabled(func() bool { a.observe(); return th.locked() || th.pending != nil }), b.Name, a.action(func() { th.insertMention(b) })).Children(func() {
			a.avatar(c, b.ID, false, 30)
			label(c, b.Name, 15, t.Text).Style(s.Shrink(1))
		})
	}
}

func (a *app) draftEditor(c *ui.Context, current func() inbox.Chat, geometry *ui.Memo[composerGeometry]) {
	th, t := a.thread, &s.Palette
	draft := ui.NewSignal(th.draft)
	focus := ui.NewSignal(false)
	// Native edits flow through OnChange. Applying host updates only when the
	// committed text changes keeps selection, marked text and undo intact.
	ui.Watch(func() string { a.observe(); return th.draft }, func(text, _ string) { draft.Set(text) })
	ui.Watch(func() int { a.observe(); return th.inputSeq }, func(seq, prev int) {
		if seq != prev {
			focus.Set(false)
		}
	})
	active := ui.NewMemo(func() string { a.observe(); return th.active() })
	placeholder := func() string {
		if active.Get() != "" {
			return i18n.T("composer_queue_a_message")
		}
		return i18n.T("common_message")
	}
	var inputs form.Fields
	target := func() float32 {
		g := geometry.Get()
		a.observe()
		if g.expand && (focus.Get() || draft.Get() != "" || inputs.IsComposing() || g.tray || th.menu == "members" || th.menu == "quick") {
			return 1
		}
		return 0
	}
	animated := ui.AnimateTo(target, ui.Animation{Duration: 160 * time.Millisecond})
	amount := func() float32 {
		if !geometry.Get().expand {
			return 0
		}
		return animated.Get()
	}
	shadow := func() s.BoxShadow {
		color := composerShadow
		if c.Theme().Dark {
			color = dockShadow
		}
		return s.BoxShadow{Y: 5, Blur: 22, Color: color}
	}
	ui.Column().Key("composer").Style(s.Shrink(0), s.Margin(5, 13, 6, 13), s.Padding(4, 6), s.Background(t.Surface),
		s.When(func() bool { return geometry.Get().room < 66 }, s.Margin(2, 13), s.Padding(2, 6)),
		s.Shadow(shadow), s.BorderWidth(1), s.BorderColor(t.Border), s.When(focus, s.BorderColor(t.Accent.Alpha(.33))), s.Radius(func() float32 { return 27 - 4*amount() })).Children(func() {
		const lineHeight = 24
		input := inputs.TextArea(draft).Placeholder(placeholder).OnChange(a.action(func() { th.draft = draft.Peek() }))
		input.FocusBind(focus, true).FocusRing(false).Label(placeholder).Disabled(func() bool { a.observe(); return th.sending }).OnFocus(func(on bool) {
			if on && th.menu == "attach" {
				th.menu = ""
				a.changed()
			}
		}).Style(s.MinHeight(44), s.MinWidth(0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(16), s.FixedLineHeight(lineHeight), s.ZIndex(1),
			s.MarginX(func() float32 { return 48 * (1 - amount()) }), s.PaddingY((44-lineHeight)/2), s.PaddingX(func() float32 { return 11 * amount() }))
		ui.Watch(func() int { return min(5, max(1, 1+int((geometry.Get().room-118)/lineHeight))) }, func(lines, _ int) { input.Lines(1, lines) })
		ui.Row().Key("controls").Style(s.Width(s.Fill), s.Height(44), s.MarginTop(func() float32 { return -44 * (1 - amount()) }), s.Align(s.Center), s.Gap(4)).Children(func() {
			round := s.Of(s.Size(44), s.Shrink(0), s.Radius(22), centerContent)
			button(ui.Box().Style(round).Disabled(func() bool { a.observe(); return th.editing != 0 || th.locked() || inputs.IsComposing() }), i18n.T("common_more_actions"), a.action(th.toggleAttachments)).Children(func() {
				angle := ui.AnimateTo(func() float32 {
					a.observe()
					if geometry.Get().tray || th.menu == "members" {
						return 45
					}
					return 0
				}, ui.Animation{Duration: 165 * time.Millisecond})
				icon(c, plus, 22, t.Text).Style(s.Rotate(angle.Get))
			})
			ui.Show(func() bool { return target() > 0 && amount() > .5 }, func() {
				ui.Row().Key("options").Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Opacity(amount)).Children(func() {
					type options struct {
						disabled, long    bool
						model, permission string
						scope             inbox.PermissionScope
					}
					ui.DynamicOn(func() options {
						chat := current()
						if a.thread != th {
							return options{}
						}
						scope := a.permissionScope(chat)
						return options{th.locked() || inputs.IsComposing(), a.longEnabled(chat), wire.String(a.configFor(chat), "model"), a.permissionFor(chat, scope), scope}
					}, func(o options) {
						if a.thread == th {
							chat := a.currentChat()
							a.longTaskButton(c, chat, o.disabled)
							a.composerOptions(c, chat, o.disabled)
						}
					})
				})
			}, func() { ui.Box().Style(s.Grow(1)).IgnoreInput(true) })
			action := ui.NewMemo(func() composerAction {
				chat := current()
				if a.thread != th {
					return composerAction{disabled: true}
				}
				return a.composerAction(chat, active.Get(), inputs.IsComposing())
			})
			// Keep the touch target mounted while the action or IME state changes.
			ui.Box().Key("action").Style(round).KeepFocus().Role(ui.RoleButton).Disabled(func() bool { return action.Get().disabled }).Label(func() string {
				if action.Get().turn != "" {
					return i18n.T("composer_stop")
				}
				return i18n.T("composer_send")
			}).OnClick(a.action(func() {
				if v := action.Peek(); !v.disabled {
					a.submit(v.turn)
				}
			})).Children(func() {
				ui.DynamicOn(action.Get, func(v composerAction) {
					glyph, fg := send, outgoingText
					bg := s.Background(func() s.Color { return accentFill(c.Theme()) })
					if v.turn != "" {
						glyph, bg, fg = stop, s.Background(t.Accent.Alpha(.14)), t.Accent
					} else if v.empty {
						bg, fg = s.Background(t.SurfaceHover), t.TextMuted
					}
					ui.Box().Style(s.Size(39), s.Radius(20), centerContent, bg).Children(func() { icon(c, glyph, 22, fg) })
				})
			})
		})
	})
}
