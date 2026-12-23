package mobile

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) chatMenu(c *ui.Context) {
	th := a.thread
	sheet := ui.NewMemo(func() string {
		a.observe()
		if th.menu == "rename" || th.menu == "archive" {
			return th.menu
		}
		return ""
	})
	ui.DynamicOn(func() string { a.observe(); return th.menuTitle() }, func(title string) { a.header(c, title) })
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Margin(8, 16, 12, 16), s.Gap(12)).Children(func() {
		ui.DynamicOn(func() string {
			a.observe()
			if sheet.Get() != "" {
				return ""
			}
			return th.issue
		}, func(issue string) {
			if issue != "" {
				hint(c, issue)
			}
		})
		ui.DynamicOn(func() string {
			a.observe()
			if sheet.Get() != "" {
				return "options"
			}
			if th.pending != nil {
				return "pending"
			}
			return th.menu
		}, func(menu string) {
			switch menu {
			case "pending":
				a.pendingControl(c)
			case "artifacts":
				a.artifactList(c)
			case "config":
				a.configView(c)
			case "find":
				a.findMessages(c)
			case "options":
				// The first send can assign an ID while options stay mounted.
				ui.DynamicOn(func() string { a.observe(); return th.chat.ID }, func(string) {
					if a.thread == th {
						a.chatOptions(c, a.currentChat())
					}
				})
			}
		})
	})
	ui.DynamicOn(sheet.Get, func(kind string) {
		if kind != "" {
			a.sessionSheet(c, a.currentChat())
		}
	})
}

func (a *app) chatOptions(c *ui.Context, ch inbox.Chat) {
	th, t := a.thread, &s.Palette
	type summary struct {
		title, subtitle, model string
		pending                bool
	}
	info := ui.NewMemo(func() summary {
		a.observe()
		if a.thread != th {
			return summary{}
		}
		current := a.currentChat()
		model := wire.String(a.configFor(current), "model")
		name := wire.String(a.overview.Project(current.ProjectID), "name")
		if name == current.Title || name == "" {
			name = model
		}
		return summary{current.Title, name, model, current.Pending}
	})
	ui.Row().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12), s.Align(s.Center), s.Radius(22), s.Background(t.Surface)).Children(func() {
		a.chatAvatar(c, ch, 48)
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(6)).Children(func() {
			ui.Text(func() string {
				if name := info.Get().title; name != "" {
					return name
				}
				return i18n.T("chat_new")
			}).Style(s.SingleLine(true), s.FontSize(17), s.TextColor(t.Text))
			ui.DynamicOn(func() string { return info.Get().subtitle }, func(subtitle string) {
				if subtitle != "" {
					label(c, subtitle, 14, t.TextMuted)
				}
			})
		})
	})
	viewport.Sections(c).Key("options").Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(viewport.CardGap)).Children(func() {
			card(c, func() {
				ui.DynamicOn(func() string { return info.Get().model }, func(value string) {
					row(c, i18n.T("chat_model_and_permissions"), value, modelsIcon, a.action(a.configure))
				})
				line(c, 48)
				a.longRow(c, ch)
			})
			if ch.ID == "" {
				return
			}
			card(c, func() {
				requests := i18n.T("chat_tasks_and_requests")
				button(ui.Row().Key("requests").Style(s.Height(56), s.PaddingX(16), s.Gap(10), s.Align(s.Center)), requests, a.action(func() { th.leaveMenu(); a.tasksForChat() })).Children(func() {
					icon(c, tasksIcon, 21, t.Text)
					viewport.LabelValue(c, requests, "")
					ui.Show(func() bool { return info.Get().pending }, func() {
						label(c, i18n.T("chat_pending"), 14, t.Warning).Style(s.Padding(4, 8), s.Background(t.Warning.Alpha(.13)), s.Radius(10))
					})
					icon(c, arrow, 16, t.TextMuted)
				})
				line(c, 48)
				row(c, i18n.T("chat_artifacts"), "", fileIcon, a.action(a.showArtifacts))
				line(c, 48)
				row(c, i18n.T("chat_search_this_chat"), "", search, a.action(func() { th.menu = "find" }))
				line(c, 48)
				row(c, i18n.T("chat_rename_chat"), "", compose, a.action(func() { th.menu, th.edit = "rename", a.currentChat().Title }))
			})
			ui.Show(func() bool { a.observe(); return a.overview.Project(ch.ProjectID) != nil }, func() {
				card(c, func() {
					ui.Row().Style(s.Width(s.Fill), s.Padding(12, 6)).Children(func() {
						threadShortcut(c, i18n.T("chat_project_files"), folder, t.Accent, a.action(func() { th.leaveMenu(); a.push("files", a.overview.Project(ch.ProjectID)) }))
						ui.DynamicOn(c.Theme, func(p *ui.Theme) {
							threadShortcut(c, "Git", branchIcon, p.Accent.Mix(p.Danger, .32), a.action(func() { th.leaveMenu(); a.push("git", a.overview.Project(ch.ProjectID)) }))
						})
						threadShortcut(c, i18n.T("chat_terminal"), prompt, t.TextMuted, a.action(func() { th.leaveMenu(); a.openTerminal(ch.ProjectID) }))
						threadShortcut(c, i18n.T("chat_ports"), portsIcon, t.Success, a.action(func() { th.leaveMenu(); a.push("ports", a.overview.Project(ch.ProjectID)) }))
					})
				})
			})
			ui.Show(func() bool { a.observe(); return a.thread == th && !a.currentChat().BotHistory }, func() {
				card(c, func() { row(c, i18n.T("chat_archive_chat"), "", archiveIcon, a.action(func() { th.menu = "archive" })) })
			})
		})
	})
}

func (a *app) longRow(c *ui.Context, ch inbox.Chat) {
	t := &s.Palette
	th := a.thread
	on := ui.NewSignal(a.longEnabled(ch))
	ui.Watch(func() bool { a.observe(); return a.thread == th && a.longEnabled(a.currentChat()) }, func(value, _ bool) { on.Set(value) })
	canRun := ui.NewMemo(func() bool { a.observe(); return a.thread == th && a.canRunLong(a.currentChat()) })
	title := i18n.T("common_long_task")
	ui.SwitchBase(on).Key(title).Style(s.Height(56), s.Gap(12), s.Align(s.Center), s.PaddingX(16)).Label(title).Disabled(func() bool { return !canRun.Get() && !on.Get() }).OnChange(a.action(func() {
		a.toggleLong()
		// A failed preferences write leaves the persisted selection in effect.
		on.Set(a.longEnabled(a.currentChat()))
	})).Children(func() {
		icon(c, clockIcon, 21, t.Text)
		label(c, title, 16, t.Text).Style(s.Grow(1), s.Basis(0))
		ui.Show(func() bool { return !canRun.Get() }, func() { label(c, i18n.T("chat_feature_unavailable"), 14, t.TextMuted) })
		ui.Switch(on, "").Style(s.Size(44, 26), s.Radius(13)).IgnoreInput(true).AccessHidden(true)
	})
}

func (a *app) chatDrawerLayout(c *ui.Context, title string, height float32, inlineClose bool, content func()) {
	th := a.thread
	close := func() {
		if a.thread == th && !th.sending {
			a.back()
		}
	}
	h, bottom := c.Size().Peek().Height, c.SafeArea().Peek().Bottom
	fraction := min(float32(.82), (height+bottom+98)/max(h, 1))
	draw := viewport.Drawer
	action := th.menu == "queue"
	if action {
		fraction = (bottom + min(.9*(h-bottom), height+80)) / max(h, 1)
		draw = viewport.ActionSheet
	}
	draw(c, title, fraction, close, func() {
		// Let the keyboard move the close button, not the mounted editor.
		split := ui.NewMemo(func() bool { return inlineClose && form.SplitModelSearch(c) })
		if !action {
			ui.Show(func() bool { a.observe(); return th.sending || th.pending != nil || !split.Get() }, func() { viewport.DrawerHeader(c, title, "", close) })
		}
		ui.Show(func() bool { a.observe(); return th.sending }, func() { hint(c, i18n.T("common_saving")) }, func() {
			ui.DynamicOn(func() string { a.observe(); return th.issue }, func(issue string) {
				if issue != "" {
					hint(c, issue)
				}
			})
			ui.Show(func() bool { a.observe(); return th.pending != nil }, func() { a.pendingControl(c) }, func() {
				ui.Column().Key("choices").Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Gap(10), s.When(split.Get, s.Direction(s.Horizontal), s.Align(s.Start))).Children(func() {
					content()
					ui.Show(split.Get, func() { viewport.DrawerClose(c, i18n.T("common_close"), false, close) })
				})
			})
		})
	})
}

func drawerActions(c *ui.Context, confirm string, warn bool, cancel, apply func()) {
	t := &s.Palette
	ui.Row().Style(s.Height(50), s.Width(s.Fill), s.Gap(10), s.Shrink(0)).Children(func() {
		action := func(title string, fg s.Color, bg s.Attr, fn func()) {
			button(ui.Box().Key(title).Style(s.Grow(1), s.Basis(0), s.Height(50), s.Radius(16), s.Align(s.Center), s.Justify(s.Center), bg), title, fn).Children(func() { label(c, title, 16, fg).Style(s.MaxWidth(s.Percent(98))) })
		}
		action(i18n.T("common_cancel"), t.Text, s.Background(t.Surface), cancel)
		if warn {
			action(confirm, t.Danger, s.Background(t.Danger.Alpha(.1)), apply)
		} else {
			action(confirm, outgoingText, s.Background(func() s.Color { return accentFill(c.Theme()) }), apply)
		}
	})
}

func (a *app) sessionSheet(c *ui.Context, ch inbox.Chat) {
	th, t := a.thread, &s.Palette
	if th.menu == "rename" {
		a.chatDrawer(c, i18n.T("chat_rename_chat"), 174, func() {
			var inputs form.Fields
			title := i18n.T("chat_name")
			edit := ui.NewSignal(th.edit)
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Radius(20), s.Gap(8), s.Background(t.Surface)).Children(func() {
				label(c, title, 14, t.TextMuted)
				inputs.Input(edit).Placeholder(title).OnChange(a.action(func() { th.edit = edit.Peek() })).Label(title).Style(s.Height(46), s.Background(t.SurfaceHover), s.FontSize(16), s.PaddingX(14), s.Radius(14), s.BorderWidth(0))
			})
			primary(c, i18n.T("common_save"), inputs.Guard(c, a.action(func() { a.renameChat(ch) })))
		})
		return
	}
	a.chatDrawer(c, i18n.T("chat_archive_chat"), 136, func() {
		msg := i18n.T("chat_restore_hint")
		if ch.PermissionScope == inbox.PermissionDirectory || a.demo != nil && ch.BotID != "" && ch.ProjectID == "" {
			msg = i18n.T("chat_archive_bot")
			if ch.Group {
				msg = i18n.T("chat_archive_read_only")
			}
		}
		ui.Text(msg).Style(s.FontSize(15), s.TextColor(t.TextMuted), s.Width(s.Fill), s.Padding(17), s.Background(t.Surface), s.Radius(18))
		drawerActions(c, i18n.T("chat_archive"), false, a.back, a.action(func() { a.archiveChat(ch) }))
	})
}

func (a *app) findMessages(c *ui.Context) {
	th, t := a.thread, &s.Palette
	title := i18n.T("chat_find_messages")
	query := ui.NewSignal(th.query)
	scroll := ui.NewScrollState()
	ui.Row().Style(s.Height(46), s.Gap(8), s.PaddingX(14), s.Align(s.Center), s.Radius(14), s.Background(t.Surface)).Children(func() {
		icon(c, search, 18, t.TextMuted)
		form.Input(query).Placeholder(title).OnChange(a.action(func() { th.query = query.Peek(); scroll.ScrollTo(0, 0) })).Label(title).FocusRing(false).AutoFocus().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(44), s.PaddingX(0), s.BorderWidth(0), s.Background(t.Surface))
	})
	type hit struct {
		key          transcriptKey
		author, text string
		user         bool
		started      int64
	}
	var cache viewport.TextSearch
	var keys []transcriptKey
	hits := ui.NewMemoFunc(func() []hit {
		a.observe()
		if a.thread != th {
			return nil
		}
		count := th.transcriptCount(a.currentChat())
		index := viewport.SearchFor(&cache, query.Get(), count)
		var found []hit
		if index.Query() != "" {
			keys = th.transcriptKeys(keys, count)
			prefix := th.historyPrefix()
			for i := count - 1; i >= 0; i-- {
				m := th.items[i]
				if index.Matches(i, "", m.Text) {
					found = append(found, hit{keys[i+prefix], m.Author, m.Text, m.User, th.started[m.Turn]})
				}
			}
		}
		return found
	}, slices.Equal[[]hit])
	ui.Show(func() bool { return strings.TrimSpace(query.Get()) != "" }, func() {
		ui.Show(func() bool { return len(hits.Get()) == 0 }, func() { hint(c, i18n.T("chat_no_loaded_matches")) })
		ui.Show(func() bool { a.observe(); return len(hits.Get()) > 0 || th.older }, func() {
			viewport.Frame(c).Children(func() {
				list := ui.List(hits, func(h hit) transcriptKey { return h.key }, func(h hit, r ui.ListRow) {
					ch := a.currentChat()
					name := h.author
					if h.user {
						name = i18n.T("common_self")
					} else if name == "" {
						name = ch.Title
					}
					ui.Show(func() bool { return r.Index() > 0 }, func() { line(c, 62) })
					button(ui.Row().Style(s.Height(74), s.PaddingX(16), s.Gap(11), s.Align(s.Center)), h.text, a.action(func() {
						// History prepends change the scroll target, not the visible hit.
						// Resolve its current position including the history action.
						if a.thread != th || th.menu != "find" {
							return
						}
						target := slices.Index(keys, h.key)
						i := target - th.historyPrefix()
						if i < 0 || i >= len(th.items) || th.items[i].ID != h.key.id {
							return
						}
						th.leaveMenu()
						th.scroll.ScrollTo(target, s.Center)
					})).Children(func() {
						if h.user {
							ui.Box().Style(s.Size(36), s.Align(s.Center), s.Justify(s.Center)).Children(func() { icon(c, person, 21, t.Text) })
						} else {
							a.chatAvatar(c, a.authorChat(ch, h.author), 36)
						}
						ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(5)).Children(func() {
							label(c, name, 16, t.Text)
							label(c, previewLine(h.text), 14, t.TextMuted)
						})
						if h.started > 0 {
							label(c, time.UnixMilli(h.started).Format("15:04"), 14, t.TextMuted)
						}
						icon(c, arrow, 16, t.TextMuted)
					})
				})
				viewport.Surface(c, list.Element, scroll, 0).Style(s.Size(s.Fill)).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3))
				// The transcript's pull handler only accepts a visible transcript.
				refreshing := ui.NewSignal(false)
				list.PullToRefresh(refreshing, func() {
					refreshing.Set(false)
					if a.thread == th && th.menu == "find" && list.Valid() && th.historyPrefix() != 0 && !th.loading {
						a.loadHistory()
						a.changed()
					}
				})
			})
		})
	})
}

func (a *app) pendingControl(c *ui.Context) {
	th := a.thread
	ui.DynamicOn(func() *pendingAction { a.observe(); return th.pending }, func(pending *pendingAction) {
		if pending == nil {
			return
		}
		if pending.request == "" {
			primary(c, i18n.T("chat_checked"), a.action(func() {
				if th.pending == pending {
					th.pending, th.issue = nil, ""
				}
			}))
		} else {
			ui.Show(func() bool { a.observe(); return a.overview.Connected }, func() {
				primary(c, i18n.T("chat_check_status"), a.action(func() { a.chatAction("", nil, nil) }))
			})
		}
	})
}

func (a *app) queueAction(c *ui.Context, m inbox.Message) {
	if m.QueueItem == nil || m.Turn == "" {
		return
	}
	th := a.thread
	target := ui.Box().Style(s.Size(44), s.Shrink(0), centerContent).Disabled(func() bool { a.observe(); return th.locked() || th.pending != nil })
	button(target, i18n.T("chat_manage_queued_message"), a.action(func() {
		th.manageQueue(m.Turn)
	})).Children(func() { icon(c, arrow, 15, s.Palette.TextMuted) })
}

func (a *app) queueSheet(c *ui.Context) {
	th := a.thread
	selection := ui.NewMemo(func() queueSelection { a.observe(); return th.queueSelection() })
	ui.Watch(func() bool { a.observe(); return th.confirmSend && !selection.Get().confirm }, func(stale, _ bool) {
		if stale {
			th.confirmSend = false
			a.changed()
		}
	})
	ui.DynamicOn(selection.Get, func(q queueSelection) {
		if a.thread == th && th.menu == "queue" {
			a.queueDrawer(c, q)
		}
	})
}

func queueWarning(_ *ui.Context) {
	ui.Text(i18n.T("chat_send_now_warning")).Style(s.Width(s.Fill), s.FontSize(15), s.Padding(16), s.Background(s.Palette.Warning.Alpha(.1)), s.TextColor(s.Palette.Warning), s.Radius(16))
}

func queueText(_ *ui.Context, preview string) {
	ui.Text(preview).Style(s.Width(s.Fill), s.MaxLines(2), s.FontSize(16), s.Padding(16), s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text), s.Radius(18))
}
