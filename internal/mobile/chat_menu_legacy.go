//go:build !mygo1

package mobile

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (a *app) chatMenu(c *ui.Context, ch inbox.Chat) {
	th := a.thread
	title := th.menuTitle()
	a.header(c, title)
	sheet := th.menu == "rename" || th.menu == "archive"
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).Margin(8, 16, 12, 16).Gap(12).Children(func() {
		if !sheet && th.issue != "" {
			hint(c, th.issue)
		}
		if !sheet && th.pending != nil {
			a.pendingControl(c)
			return
		}
		switch th.menu {
		case "artifacts":
			a.artifactList(c)
		case "config":
			a.configView(c)
		case "find":
			a.findMessages(c)
		default:
			a.chatOptions(c, ch)
		}
	})
	if sheet {
		a.sessionSheet(c, ch)
	}
}

func (a *app) chatOptions(c *ui.Context, ch inbox.Chat) {
	th, t := a.thread, c.Theme()
	p := a.overview.Project(ch.ProjectID)
	subtitle := wire.String(p, "name")
	if subtitle == ch.Title || subtitle == "" {
		subtitle = wire.String(a.configFor(ch), "model")
	}
	ui.Row(c).FillWidth().Padding(16).Gap(12).AlignItems(ui.Center).Radius(22).Background(t.Surface).Children(func() {
		a.chatAvatar(c, ch, 48)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(6).Children(func() {
			name := ch.Title
			if name == "" {
				name = i18n.T("chat_new")
			}
			label(c, name, 17, t.Text)
			if subtitle != "" {
				label(c, subtitle, 14, t.TextMuted)
			}
		})
	})
	viewport.Sections(c.Key("options")).Children(func() {
		ui.Column(c).FillWidth().Gap(viewport.CardGap).Children(func() {
			viewport.Card(c).Children(func() {
				row(c, i18n.T("chat_model_and_permissions"), wire.String(a.configFor(ch), "model"), modelsIcon, a.configure)
				line(c, 48)
				a.longRow(c, ch)
			})
			if ch.ID == "" {
				return
			}
			viewport.Card(c).Children(func() {
				requests := i18n.T("chat_tasks_and_requests")
				button(ui.Row(c.Key("requests")).Height(56).PaddingX(16).Gap(10).AlignItems(ui.Center), requests, func() { th.leaveMenu(); a.tasksForChat() }).Children(func() {
					icon(c, tasksIcon, 21, t.Text)
					viewport.LabelValue(c, requests, "")
					if ch.Pending {
						label(c, i18n.T("chat_pending"), 14, t.Warning).Padding(4, 8).Background(t.Warning.Alpha(.13)).Radius(10)
					}
					icon(c, arrow, 16, t.TextMuted)
				})
				line(c, 48)
				row(c, i18n.T("chat_artifacts"), "", fileIcon, a.showArtifacts)
				line(c, 48)
				row(c, i18n.T("chat_search_this_chat"), "", search, func() { th.menu = "find" })
				line(c, 48)
				row(c, i18n.T("chat_rename_chat"), "", compose, func() { th.menu = "rename"; th.edit = ch.Title })
			})
			if p != nil {
				viewport.Card(c).Children(func() {
					ui.Row(c).FillWidth().Padding(12, 6).Children(func() {
						threadShortcut(c, i18n.T("chat_project_files"), folder, t.Accent, func() { th.leaveMenu(); a.push("files", p) })
						threadShortcut(c, "Git", branchIcon, t.Accent.Mix(t.Danger, .32), func() { th.leaveMenu(); a.push("git", p) })
						threadShortcut(c, i18n.T("chat_terminal"), prompt, t.TextMuted, func() { th.leaveMenu(); a.openTerminal(ch.ProjectID) })
						threadShortcut(c, i18n.T("chat_ports"), portsIcon, t.Success, func() { th.leaveMenu(); a.push("ports", p) })
					})
				})
			}
			viewport.Card(c).Children(func() {
				row(c, i18n.T("chat_archive_chat"), "", archiveIcon, func() { th.menu = "archive" })
			})
		})
	})
}

func (a *app) longRow(c *ui.Context, ch inbox.Chat) {
	t := c.Theme()
	on := a.longEnabled(ch)
	canRun := a.canRunLong(ch)
	title := i18n.T("common_long_task")
	ui.SwitchBase(c.Key(title), &on).Height(56).Gap(12).AlignItems(ui.Center).PaddingX(16).Label(title).Disabled(!canRun && !on).OnChange(a.toggleLong).Children(func() {
		icon(c, clockIcon, 21, t.Text)
		label(c, title, 16, t.Text).Grow(1).Basis(0)
		if !canRun {
			label(c, i18n.T("chat_feature_unavailable"), 14, t.TextMuted)
		}
		ui.Switch(c, &on).Size(44, 26).Radius(13).IgnoreInput(true).AccessHidden(true)
	})
}

func (a *app) chatDrawerLayout(c *ui.Context, title string, height float32, inlineClose bool, content func()) {
	th := a.thread
	close := func() {
		if a.thread == th && !th.sending {
			a.back()
		}
	}
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	fraction := min(float32(.82), (height+bottom+98)/max(h, 1))
	draw := viewport.Drawer
	action := th.menu == "queue"
	if action {
		fraction = (bottom + min(.9*(h-bottom), height+80)) / max(h, 1)
		draw = viewport.ActionSheet
	}
	draw(c, title, fraction, close, func() {
		inlineClose = inlineClose && !th.sending && th.pending == nil
		if !inlineClose && !action {
			viewport.DrawerHeader(c, title, "", close)
		}
		if th.sending {
			hint(c, i18n.T("common_saving"))
			return
		}
		if th.issue != "" {
			hint(c, th.issue)
		}
		if th.pending != nil {
			a.pendingControl(c)
			return
		}
		// Keep the search field mounted when the keyboard changes the layout.
		body := ui.Column(c.Key("choices")).FillWidth().Grow(1).Basis(0).MinHeight(0).Gap(10)
		if inlineClose {
			body.Row().AlignItems(ui.Start)
		}
		body.Children(func() {
			content()
			if inlineClose {
				viewport.DrawerClose(c, i18n.T("common_close"), false, close)
			}
		})
	})
}

func drawerActions(c *ui.Context, confirm string, warn bool, cancel, apply func()) {
	t := c.Theme()
	ui.Row(c).Height(50).FillWidth().Gap(10).Shrink(0).Children(func() {
		action := func(title string, fg, bg ui.Color, fn func()) {
			button(ui.Box(c.Key(title)).Grow(1).Basis(0).Height(50).Radius(16).Center().Background(bg), title, fn).Children(func() { label(c, title, 16, fg).MaxWidthPercent(98) })
		}
		action(i18n.T("common_cancel"), t.Text, t.Surface, cancel)
		if warn {
			action(confirm, t.Danger, t.Danger.Alpha(.1), apply)
		} else {
			action(confirm, outgoingText, accentFill(t), apply)
		}
	})
}

func (a *app) sessionSheet(c *ui.Context, ch inbox.Chat) {
	th, t := a.thread, c.Theme()
	if th.menu == "rename" {
		a.chatDrawer(c.Key("rename"), i18n.T("chat_rename_chat"), 174, func() {
			var inputs form.Fields
			title := i18n.T("chat_name")
			ui.Column(c).FillWidth().Padding(16).Radius(20).Gap(8).Background(t.Surface).Children(func() {
				label(c, title, 14, t.TextMuted)
				inputs.Editor(c, &th.edit, false).Label(title).Placeholder(title).Height(46).Background(t.SurfaceHover).FontSize(16).PaddingX(14).Radius(14).Border(0, t.Border)
			})
			primary(c, i18n.T("common_save"), inputs.Guard(c, func() {
				a.renameChat(ch)
			}))
		})
		return
	}
	a.chatDrawer(c.Key("archive"), i18n.T("chat_archive_chat"), 136, func() {
		hint := i18n.T("chat_restore_hint")
		if ch.PermissionScope == inbox.PermissionDirectory || a.demo != nil && ch.BotID != "" && ch.ProjectID == "" {
			hint = i18n.T("chat_archive_read_only")
		}
		ui.Text(c, hint).FontSize(15).TextColor(t.TextMuted).FillWidth().Padding(17).Background(t.Surface).Radius(18)
		drawerActions(c, i18n.T("chat_archive"), false, a.back, func() {
			a.archiveChat(ch)
		})
	})
}

func (a *app) findMessages(c *ui.Context) {
	th, t, ch := a.thread, c.Theme(), a.currentChat()
	title := i18n.T("chat_find_messages")
	bar := ui.Row(c).Height(46).Gap(8).PaddingX(14).AlignItems(ui.Center).Radius(14).Background(t.Surface)
	scroll := ui.Local(bar, "hits", func() ui.ListState { return ui.ListState{} })
	bar.Children(func() {
		icon(c, search, 18, t.TextMuted)
		form.Input(c, &th.query).Grow(1).Basis(0).MinWidth(0).Height(44).PaddingX(0).Placeholder(title).Label(title).Border(0, t.Border).Background(t.Surface).FocusRing(false).AutoFocus().OnChange(func() { scroll.ScrollTo(0, ui.Start) })
	})
	count := th.transcriptCount(ch)
	index := viewport.SearchFor(bar, th.query, count)
	if index.Query() == "" {
		return
	}
	var hits []int
	for i := count - 1; i >= 0; i-- {
		if index.Matches(i, "", th.items[i].Text) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 0 {
		hint(c, i18n.T("chat_no_loaded_matches"))
		if !th.older {
			return
		}
	}
	viewport.Frame(c).Children(func() {
		list := viewport.List(c, scroll, len(hits), func(i int) {
			index := hits[i]
			m := th.items[index]
			name := m.Author
			if m.User {
				name = i18n.T("common_self")
			} else if name == "" {
				name = ch.Title
			}
			if i > 0 {
				line(c, 62)
			}
			button(ui.Row(c.Key(m.ID)).Height(74).PaddingX(16).Gap(11).AlignItems(ui.Center), m.Text, func() {
				th.leaveMenu()
				th.scroll.ScrollTo(index, ui.Center)
			}).Children(func() {
				if m.User {
					ui.Box(c).Size(36, 36).Center().Children(func() { icon(c, person, 21, t.Text) })
				} else {
					a.chatAvatar(c, a.authorChat(ch, m.Author), 36)
				}
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
					label(c, name, 16, t.Text)
					label(c, previewLine(m.Text), 14, t.TextMuted)
				})
				if ms := th.started[m.Turn]; ms > 0 {
					label(c, time.UnixMilli(ms).Format("15:04"), 14, t.TextMuted)
				}
				icon(c, arrow, 16, t.TextMuted)
			})
		}).Fill().Scrollbars(true).ScrollbarInsets(14, 3)
		a.pullHistory(list)
	})
}

func (a *app) pendingControl(c *ui.Context) {
	th := a.thread
	pending := th.pending
	if pending.request == "" {
		primary(c, i18n.T("chat_checked"), func() {
			if th.pending == pending {
				th.pending, th.issue = nil, ""
			}
		})
	} else if a.overview.Connected {
		primary(c, i18n.T("chat_check_status"), func() { a.chatAction("", nil, nil) })
	}
}

func (a *app) queueAction(c *ui.Context, m inbox.Message, compact bool) {
	t, th := c.Theme(), a.thread
	text := i18n.T("task_queued")
	if m.QueueItem == nil || m.Turn == "" {
		label(c, text, 14, t.TextMuted)
		return
	}
	button(ui.Row(c).Gap(4).MinWidth(44).Height(44).Center().Disabled(th.locked() || th.pending != nil), i18n.T("chat_manage_queued_message"), func() {
		th.manageQueue(m.Turn)
	}).Children(func() {
		if compact {
			icon(c, moreIcon, 19, t.TextMuted)
			return
		}
		label(c, text, 14, t.TextMuted)
		icon(c, arrow, 15, t.TextMuted)
	})
}

func (a *app) queueSheet(c *ui.Context) {
	q := a.thread.queueSelection()
	if !q.confirm {
		a.thread.confirmSend = false
	}
	a.queueDrawer(c, q)
}

func menuContext(c *ui.Context, key string) *ui.Context { return c.Key(key) }

func queueWarning(c *ui.Context) {
	t := c.Theme()
	ui.Text(c, i18n.T("chat_send_now_warning")).FillWidth().FontSize(15).Padding(16).Background(t.Warning.Alpha(.1)).TextColor(t.Warning).Radius(16)
}

func queueText(c *ui.Context, preview string) {
	t := c.Theme()
	ui.Text(c, preview).FillWidth().MaxLines(2).FontSize(16).Padding(16).Background(t.Surface).TextColor(t.Text).Radius(18)
}
