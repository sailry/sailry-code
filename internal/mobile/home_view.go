package mobile

import (
	"maps"
	"slices"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

var (
	homeCenter = centerContent
	homeFlex   = s.Of(s.MinWidth(0), s.Grow(1), s.Basis(0))
	homeBody   = s.Of(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0))
)

func (a *app) dock(c *ui.Context) {
	t := &s.Palette
	tab := ui.NewMemo(func() int { a.observe(); return a.tab })
	pending := ui.NewMemo(func() bool { a.observe(); return a.tab != 0 && a.pending() })
	ui.Show(func() bool { a.observe(); return !a.searching || c.SafeArea().Get().Bottom <= 100 }, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Left(12), s.Right(12), s.Bottom(10), s.Radius(28), s.Gap(4), s.Padding(5),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 24, Color: dockShadow}), s.Background(t.Surface), s.When(func() bool { return c.Theme().Dark }, s.Background(t.SurfaceHover))).Children(func() {
			for i, name := range tabs() {
				active := func() bool { return tab.Get() == i }
				e := button(ui.Column().Style(homeFlex, s.Height(58), s.Gap(4), homeCenter, s.Radius(23),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 155 * time.Millisecond}, Colors: true}),
					s.When(active, s.Background(t.Accent.Alpha(.13)))), name, a.action(func() { a.selectTab(i) })).AccessSelected(active)
				if i == 0 {
					e.Label(func() string {
						if pending.Get() {
							return i18n.T("home_messages_pending")
						}
						return name
					})
				}
				e.Children(func() {
					selected := s.When(active, s.TextColor(t.Accent))
					icon(c, []*ui.SVG{messages, bots, folder, person}[i], 22, t.TextMuted).Style(selected)
					label(c, name, 14, t.TextMuted).Style(selected)
					if i == 0 {
						ui.Show(pending.Get, func() {
							ui.Box().Style(s.Position(s.Absolute), s.Left(s.Percent(50)), s.Translate(10, 0), s.Top(5), s.Size(7), s.Radius(4), s.Background(t.Warning))
						})
					}
				})
			}
		})
	})
}

func (a *app) header(c *ui.Context, title string) { a.headerAction(c, title, nil) }

func (a *app) headerAction(c *ui.Context, title string, action func()) {
	ui.Row().Style(s.Height(56), s.Shrink(0), s.Align(s.Center), s.PaddingX(12), s.Gap(10)).Children(func() {
		circle(c, i18n.T("common_back"), arrow, a.back)
		viewport.PageTitle(c, title, func() bool { a.observe(); return a.recovering() })
		if action != nil {
			action()
		} else {
			ui.Box().Style(s.Width(44))
		}
	})
}

func section(c *ui.Context, title string) {
	label(c, title, 14, s.Palette.TextMuted).Style(s.PaddingX(6))
}

func card(c *ui.Context, body func()) { viewport.Card(c).Children(body) }

func row(c *ui.Context, title, value string, svg *ui.SVG, action func()) ui.Element {
	t := &s.Palette
	return button(ui.Row().Style(s.Height(56), s.PaddingX(16), s.Gap(12), s.Align(s.Center)), title, action).Children(func() {
		if svg != nil {
			icon(c, svg, 21, t.Text)
		}
		viewport.LabelValue(c, title, value)
		icon(c, arrow, 16, t.TextMuted)
	})
}

// Titles, the search editor and navigation live outside the virtual rows.
func (a *app) pageHeader(c *ui.Context) {
	switch a.page {
	case home:
		ui.Column().Style(s.Width(s.Fill), s.Shrink(0), s.Padding(8, 16), s.Gap(10)).Children(func() {
			ui.Show(func() bool { a.observe(); return a.tab == 0 && a.searching }, func() { a.searchHeader(c) }, func() {
				a.mainHeader(c)
				ui.Show(func() bool { a.observe(); return a.tab == 0 && a.showOffline() }, func() { a.offlineBanner(c) })
			})
		})
	case devices:
		title := i18n.T("home_my_devices")
		add := func() {
			ui.Show(func() bool { a.observe(); return !a.removing }, func() { circle(c, i18n.T("home_pair_device"), scan, a.action(a.showPairing)) })
		}
		ui.Show(func() bool { a.observe(); return a.client != nil || a.demo != nil }, func() { a.headerAction(c, title, add) }, func() {
			ui.Row().Style(s.Height(60), s.PaddingX(16), s.Align(s.Center), s.Shrink(0)).Children(func() {
				label(c, title, 28, s.Palette.Text).Style(homeFlex)
				add()
			})
		})
	case themes:
		a.header(c, i18n.T("home_appearance"))
	case archived:
		a.header(c, i18n.T("home_archived_chats"))
	case composeChat:
		a.header(c, i18n.T("chat_new"))
	case contact:
		ui.DynamicOn(func() bool { a.observe(); return a.currentBot().Group }, func(group bool) {
			title, edit := i18n.T("chat_assistant_profile"), i18n.T("contact_edit_assistant")
			if group {
				title, edit = i18n.T("chat_group_profile"), i18n.T("contact_edit_group")
			}
			a.headerAction(c, title, func() { circle(c, edit, compose, a.action(func() { a.editContact(a.currentBot()) })) })
		})
	case project:
		ui.DynamicOn(func() string { a.observe(); return wire.String(a.project, "name") }, func(name string) { a.header(c, name) })
	}
}

func (a *app) mainHeader(c *ui.Context) {
	t := &s.Palette
	tab := ui.NewMemo(func() int { a.observe(); return a.tab })
	ui.Row().Style(s.Width(s.Fill), s.PaddingX(4), s.Height(52), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(func() string { return tabs()[tab.Get()] }).Style(s.FontSize(28), s.TextColor(t.Text), s.Shrink(1), s.MinWidth(0), s.SingleLine(true))
		ui.Show(func() bool { a.observe(); return a.recovering() }, func() { viewport.HeaderSpinner(c) })
		ui.Box().Style(s.Grow(1))
		ui.Show(func() bool { a.observe(); return !a.homePlaceholder() }, func() {
			ui.Show(func() bool { a.observe(); return a.tab != 0 && a.showOffline() }, func() { label(c, i18n.T("chat_reconnecting"), 14, t.Warning) })
			ui.DynamicOn(tab.Get, func(i int) {
				switch i {
				case 0:
					circle(c, i18n.T("common_search"), search, a.action(func() { a.searching = true; a.query = "" }))
					circle(c, i18n.T("chat_new"), compose, a.action(a.newConversation))
				case 1:
					circle(c, i18n.T("task_list"), tasksIcon, a.action(func() { a.push("tasks", nil) }))
				case 2:
					circle(c, i18n.T("home_devices"), screen, a.action(a.showDevices))
				}
			})
		})
	})
}

func (a *app) emptyHome(c *ui.Context) {
	ui.Column().Style(homeBody, s.PaddingBottom(dockClearance)).Children(func() {
		ui.DynamicOn(func() int {
			a.observe()
			if a.tab != 3 && a.recovering() {
				return -1
			}
			if a.tab != 3 && a.showOffline() {
				return 0
			}
			return a.tab
		}, func(tab int) {
			switch tab {
			case 0:
				emptyState(c, offlineIcon, i18n.T("home_waiting_for_your_computer"), "", i18n.T("home_my_devices"), a.action(a.showDevices))
			case 1:
				emptyState(c, bots, i18n.T("home_no_assistants"), "", i18n.T("contact_new_assistant"), a.action(func() { a.push("contacts", wire.Object{"kind": "role"}) }))
			case 2:
				emptyState(c, folder, i18n.T("home_no_projects"), i18n.T("home_add_project_hint"), i18n.T("home_my_devices"), a.action(a.showDevices))
			case 3:
				emptyState(c, bellOff, i18n.T("home_notifications_are_off"), i18n.T("home_notification_hint"), i18n.T("home_back_to_settings"), a.back)
			}
		})
	})
}

func (a *app) offlineBanner(c *ui.Context) {
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.PaddingX(13), s.Gap(8), s.Background(t.Warning.Alpha(.11)), s.Radius(15), s.Align(s.Center)).Children(func() {
		icon(c, offlineIcon, 17, t.Warning)
		ui.Text(func() string {
			a.observe()
			if len(a.overview.Chats) == 0 {
				return i18n.T("home_connecting_to_computer")
			}
			return i18n.T("home_saved_offline")
		}).Style(s.FontSize(14), s.TextColor(t.Warning), homeFlex, s.MaxLines(2))
		ui.Show(func() bool { a.observe(); return a.refreshing }, func() { ui.Spinner().Style(s.Size(16), s.TextColor(t.Warning)) }, func() {
			retry := i18n.T("home_reconnect")
			button(ui.Box().Style(s.MinWidth(44), s.Height(44), centerContent), retry, a.action(a.retryConnection)).Children(func() { label(c, retry, 14, t.Warning) })
		})
	})
}

func (a *app) searchHeader(c *ui.Context) {
	t := &s.Palette
	query := ui.NewSignal(a.query)
	ui.Row().Style(s.Width(s.Fill), s.Height(46), s.Align(s.Center), s.Gap(9)).Children(func() {
		ui.Row().Style(homeFlex, s.Height(44), s.PaddingX(12), s.Gap(6), s.Radius(14), s.Background(t.Surface), s.Align(s.Center)).Children(func() {
			icon(c, search, 18, t.TextMuted)
			title := i18n.T("home_search_messages")
			input := form.Input(query).Placeholder(title).OnChange(a.action(func() { a.query = query.Peek() }))
			input.Key("message-search").Style(homeFlex, s.Height(44), s.Padding(0), s.Background(s.Color{}), s.BorderWidth(0)).FocusRing(false).Label(title).AutoFocus()
		})
		ui.Show(func() bool { a.observe(); return a.recovering() }, func() { viewport.HeaderSpinner(c) })
		inlineAction(c, i18n.T("common_cancel"), nil, a.back)
	})
}

// A profile can include large changing settings. Keep the cells keyed by
// identity and update only the label when the contact is renamed.
func botCells(source func() []inbox.Bot, draw func(id string, group bool, name *ui.Memo[string])) {
	type identity struct {
		id    string
		group bool
	}
	type cell struct {
		identity
		name string
	}
	items := ui.NewMemoFunc(func() []cell {
		bots := source()
		cells := make([]cell, len(bots))
		for i, b := range bots {
			cells[i] = cell{identity{b.ID, b.Group}, b.Name}
		}
		return cells
	}, slices.Equal[[]cell])
	ui.ForStore(items, func(v cell) identity { return v.identity }, func(b *ui.Store[cell]) {
		v := b.Peek()
		draw(v.id, v.group, b.Select(func(v *cell) string { return v.name }))
	})
}

// Only the visible cells and a screen of overscan need portraits. Retain
// overlapping cells by ID when scrolling the strip by one cell.
func (a *app) shortcuts(c *ui.Context) {
	const visible = 4
	cell := ui.NewMemo(func() float32 { return max(1, (viewport.ContentWidth(c)-32)/visible) })
	offset := ui.NewScrollState()
	first := ui.NewMemo(func() int {
		a.observe()
		start := min(len(a.overview.Bots)-visible, max(0, int(offset.X()/cell.Get())))
		return max(0, start-visible)
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(shortcutHeight), s.Shrink(0), s.Padding(0, 16, 6, 16)).Children(func() {
		ui.Row().Style(s.Size(s.Fill), s.Overflow(s.ScrollX)).TrackScroll(offset).Scrollbars(false).Children(func() {
			ui.Row().Style(s.Height(88), s.Shrink(0), s.Width(func() float32 { a.observe(); return cell.Get() * float32(len(a.overview.Bots)) }), s.PaddingLeft(func() float32 { return cell.Get() * float32(first.Get()) })).Children(func() {
				botCells(func() []inbox.Bot {
					a.observe()
					all := a.overview.Bots
					start := first.Get()
					return all[start:min(len(all), start+visible*3+1)]
				}, func(id string, group bool, name *ui.Memo[string]) {
					button(ui.Column().Style(s.Width(cell.Get), s.Shrink(0), homeCenter, s.Gap(6)), name, a.action(func() { a.showBot(a.directoryBot(id)) })).Children(func() {
						ui.DynamicOn(cell.Get, func(w float32) { a.drawAvatar(c, id, group, max(1, min(52, w-8)), true) })
						label(c, name, 14, s.Palette.Text).Style(s.MaxWidth(func() float32 { return max(1, cell.Get()-8) }), s.Ellipsis("…"))
					})
				})
			})
		})
	})
}

func (a *app) messageFilters(c *ui.Context, header int, pinned bool) {
	t := &s.Palette
	filter := ui.NewMemo(func() int { a.observe(); return a.filter })
	// The native header paints over the scrolling previews. Give it an
	// opaque backing so no row text shows through the controls.
	ui.Column().Style(s.Width(s.Fill), s.Height(filterHeight), s.Padding(0, 16, 8, 16), s.Background(t.Background)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(44)).Children(func() {
			for i, title := range []string{i18n.T("home_recent"), i18n.T("home_unread"), i18n.T("directory_groups"), i18n.T("chat_pending")} {
				active := func() bool { return filter.Get() == i }
				button(ui.Row().Style(s.Height(44), homeFlex, homeCenter, s.Gap(5)), title, a.action(func() {
					a.filter = i
					if pinned && a.scroll[0].Y() >= float32(header*shortcutHeight) && a.inboxList != nil {
						a.inboxList.ScrollTo(header, s.Start)
					}
				})).AccessSelected(active).Children(func() {
					label(c, title, 15, t.TextMuted).Style(s.When(active, s.TextColor(t.Text)))
					if i == 3 {
						ui.Show(func() bool { a.observe(); return a.pending() }, func() { ui.Box().Style(s.Size(6), s.Radius(3), s.Background(t.Warning)) })
					}
				})
			}
			ui.Box().Style(s.Position(s.Absolute), s.Left(func() s.Length { return s.Percent(12.5 + 25*float32(filter.Get())) }), s.Translate(-11, 0), s.Bottom(0), s.Size(22, 3), s.Radius(2), s.Background(t.Accent), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 165 * time.Millisecond}, Position: true}))
		})
	})
}

func (a *app) connectedBadge(c *ui.Context) {
	t := &s.Palette
	ui.Show(func() bool { a.observe(); return !a.recovering() }, func() {
		ui.DynamicOn(func() bool { a.observe(); return a.overview.Connected || a.demo != nil }, func(connected bool) {
			ink, title := t.Success, i18n.T("home_connected")
			if !connected {
				ink, title = t.Warning, i18n.T("home_offline")
			}
			ui.Row().Style(s.Align(s.Center), s.Gap(5), s.Padding(5, 9), s.Background(ink.Alpha(.10)), s.Radius(11)).Children(func() {
				ui.Box().Style(s.Size(7), s.Radius(4), s.Background(ink))
				label(c, title, 14, ink)
			})
		})
	})
}

func (a *app) homeSummary(c *ui.Context) {
	t := &s.Palette
	switch a.tab {
	case 1:
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Shrink(0)).Children(func() {
			for _, kind := range []string{"role", "team"} {
				title, g := i18n.T("contact_new_assistant"), newAssistant
				if kind == "team" {
					title, g = i18n.T("contact_new_group"), newTeam
				}
				button(ui.Row().Style(homeFlex, s.Height(48), s.Radius(16), homeCenter, s.Gap(7), s.Background(t.Surface)), title, a.action(func() { a.push("contacts", wire.Object{"kind": kind}) })).Children(func() { icon(c, g, 19, t.Text); label(c, title, 15, t.Text) })
			}
		})
	case 3:
		ui.Row().Style(s.Height(60), s.Shrink(0), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Box().Style(s.Size(54), homeCenter, s.Background(t.Surface), s.Radius(18)).Children(func() { ui.Image(mark).Style(s.Size(44)) })
			ui.Column().Style(homeFlex, s.Gap(4)).Children(func() {
				label(c, "Sailry", 19, t.Text)
				ui.DynamicOn(func() string { a.observe(); return a.hostLabel() }, func(name string) { label(c, name, 14, t.TextMuted) })
			})
			a.connectedBadge(c)
		})
	}
}

// Keep row identities independent of changing chat previews and of the
// snapshot's order. Only visible rows subscribe to their display fields.
type inboxItem struct{ slot, id string }

func inboxKey(item inboxItem) inboxItem { return item }

func (a *app) inboxItems(header int, search *viewport.TextSearch) *ui.Memo[[]inboxItem] {
	return ui.NewMemoFunc(func() []inboxItem {
		a.observe()
		filter := a.filter
		if search != nil {
			filter = 0
			viewport.SearchFor(search, a.query, len(a.overview.Chats))
		}
		rows := a.filteredChats(filter, search)
		items := make([]inboxItem, 0, rows.count()+3)
		if search == nil {
			if header != 0 {
				items = append(items, inboxItem{slot: "shortcuts"})
			}
			items = append(items, inboxItem{slot: "filters"})
		}
		for i := 0; i < rows.count(); i++ {
			items = append(items, inboxItem{id: rows.at(i).ID})
		}
		return append(items, inboxItem{slot: "bottom"})
	}, slices.Equal[[]inboxItem])
}

// Closing search restores the independent inbox offset. The editor is not
// owned by the results and survives IME, keyboard and snapshot updates.
func (a *app) searchResults(c *ui.Context) {
	items := a.inboxItems(0, &viewport.TextSearch{})
	offset := ui.NewScrollState()
	ui.Watch(func() string { a.observe(); return a.query }, func(string, string) { offset.ScrollTo(0, 0) })
	ui.Column().Style(homeBody, s.Padding(0, 10, 2, 10)).Children(func() {
		viewport.Frame(c).Children(func() {
			cover := ui.NewMemo(func() float32 {
				if c.SafeArea().Get().Bottom > 100 {
					return 0
				}
				return dockClearance
			})
			ui.Show(func() bool { return len(items.Get()) == 1 }, func() {
				ui.Column().Style(s.Size(s.Fill), s.Padding(func() s.Edges { return s.Pad(0, 0, cover.Get(), 0) }), centerContent).Children(func() { a.emptyContent(c, search, i18n.T("home_no_matches")) })
			}, func() {
				list := ui.List(items, inboxKey, func(item inboxItem, r ui.ListRow) {
					if item.slot == "bottom" {
						ui.Box().Style(s.Height(func() float32 { return cover.Get() + 6 }))
						return
					}
					ui.Show(func() bool { return r.Index() > 0 }, func() { line(c, 76) })
					a.chatRow(c, inbox.Chat{ID: item.id})
				}).KeepOffset(true).Style(homeBody)
				viewport.LiveSurface(c, list.Element, offset, cover.Peek)
			})
		})
	})
}

type inboxPosition struct {
	*ui.ListElement[inboxItem, inboxItem]
}

func (p inboxPosition) ScrollTo(i int, alignment s.Alignment) { p.ListElement.ScrollTo(i, alignment) }

func (a *app) inboxVisible() (int, int) {
	if a.inboxList == nil {
		return 0, 0
	}
	return a.inboxList.Visible()
}

func (a *app) messagesView(c *ui.Context) {
	ui.Column().Style(homeBody, s.MarginBottom(2)).Children(func() {
		ui.DynamicOn(func() int {
			a.observe()
			if len(a.overview.Bots) > 0 {
				return 1
			}
			return 0
		}, func(header int) {
			// Keep the same header mounted as the shortcuts collapse. Native
			// pinning moves it with the scroll event, before offsets publish.
			state := a.scroll[0]
			height := float32(header * shortcutHeight)
			items := a.inboxItems(header, nil)
			count := ui.NewMemo(func() int { return len(items.Get()) - header - 2 })
			var list *ui.ListElement[inboxItem, inboxItem]
			list = ui.List(items, inboxKey, func(item inboxItem, r ui.ListRow) {
				switch item.slot {
				case "shortcuts":
					a.shortcuts(c)
				case "filters":
					a.messageFilters(c, header, true)
				case "bottom":
					size := list.Size()
					ui.Box().Style(s.Height(func() float32 {
						n := count.Get()
						content := filterHeight + n*(chatRowHeight+1) - min(1, n)
						h := size.Get().Height
						if h <= 0 {
							h = c.Size().Get().Height
						}
						return max(float32(dockClearance), h-float32(content))
					}))
				default:
					ui.Column().Style(s.MarginX(10)).Children(func() {
						ui.Show(func() bool { return r.Index() > header+1 }, func() { line(c, 76) })
						a.chatRowWithPreview(c, inbox.Chat{ID: item.id}, 12, s.Palette.TextMuted.Alpha(.88))
					})
				}
			}).Header(func(item inboxItem) bool { return item.slot == "filters" }).KeepOffset(true).EstimatedRowHeight(chatRowHeight + 1).Style(homeBody)
			pos := inboxPosition{list}
			a.inboxList = pos
			ui.OnCleanup(func() {
				if a.inboxList == pos {
					a.inboxList = nil
				}
			})
			viewport.Inbox(c, list.Element, state, dockClearance, filterHeight, height, false)
			ui.Show(func() bool { return count.Get() == 0 }, func() {
				ui.Column().Style(s.Position(s.Absolute), s.Top(func() float32 { return filterHeight + max(0, height-state.Y()) }), s.Bottom(dockClearance), s.Left(16), s.Right(16), centerContent).PassThrough(true).Children(func() {
					ui.DynamicOn(func() int {
						a.observe()
						if a.showOffline() && len(a.overview.Chats) == 0 {
							return -1
						}
						return a.filter
					}, func(filter int) {
						title, symbol := i18n.T("directory_no_conversations"), messages
						switch filter {
						case -1:
							title, symbol = i18n.T("home_waiting_for_your_computer"), offlineIcon
						case 1:
							title = i18n.T("home_no_unread")
						case 2:
							title, symbol = i18n.T("home_no_group_chats"), bots
						case 3:
							title, symbol = i18n.T("home_no_pending"), tasksIcon
						}
						a.emptyContent(c, symbol, title)
					})
				})
			})
		})
	})
}

func (a *app) liveChat(fallback inbox.Chat) inbox.Chat {
	for i := range a.overview.Chats {
		if a.overview.Chats[i].ID == fallback.ID {
			return a.overview.Chats[i]
		}
	}
	return fallback
}

func (a *app) chatRow(c *ui.Context, ch inbox.Chat) {
	a.chatRowWithPreview(c, ch, 14, s.Palette.TextMuted)
}

func (a *app) chatRowWithPreview(c *ui.Context, ch inbox.Chat, previewSize float32, previewColor s.Color) {
	t := &s.Palette
	type indicator uint8
	const (
		none indicator = iota
		pending
		running
		unread
	)
	type portrait struct {
		bot, project string
		group        bool
	}
	type preview struct {
		title, detail, delivery, when string
		portrait                      portrait
		status                        indicator
	}
	current := func() (inbox.Chat, string) {
		live := a.liveChat(ch)
		if a.page == project {
			live = a.directoryChat(live, a.currentBot())
		}
		return a.chatPreview(live)
	}
	// Hold the hit target, avatar and spinner through preview deltas. A tap
	// resolves the current chat even if the title changed during the press.
	p := ui.NewMemo(func() preview {
		a.observe()
		live, delivery := current()
		status := none
		switch {
		case live.Pending:
			status = pending
		case live.Running:
			status = running
		case live.Unread:
			status = unread
		}
		return preview{live.Title, previewLine(live.Preview), delivery, age(live.Updated), portrait{live.BotID, live.ProjectID, live.Group}, status}
	})
	title := func() string { return p.Get().title }
	button(ui.Row().Style(s.Width(s.Fill), s.Height(chatRowHeight), s.PaddingX(14), s.Gap(12), s.Align(s.Center)), title, a.action(func() { live, _ := current(); a.openThread(live) })).Children(func() {
		ui.DynamicOn(func() portrait { return p.Get().portrait }, func(v portrait) { a.chatAvatar(c, inbox.Chat{BotID: v.bot, ProjectID: v.project, Group: v.group}, 48) })
		ui.Column().Style(homeFlex, s.Gap(7)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(8)).Children(func() {
				label(c, title, 17, t.Text).Style(homeFlex)
				label(c, func() string { return p.Get().when }, 14, t.TextMuted).Style(s.Shrink(0))
			})
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
				prefix := ui.NewMemo(func() string {
					v := p.Get()
					switch {
					case v.delivery != "":
						return v.delivery
					case v.status == pending:
						return i18n.T("home_pending")
					case v.status == running:
						return i18n.T("home_running")
					}
					return ""
				})
				ui.Show(func() bool { return prefix.Get() != "" }, func() {
					label(c, prefix, 14, t.Accent).Style(s.Shrink(0), s.When(func() bool { v := p.Get(); return v.status == pending && v.delivery == "" }, s.TextColor(t.Warning)))
				})
				label(c, func() string { return p.Get().detail }, previewSize, previewColor).Style(homeFlex)
				ui.DynamicOn(func() indicator { return p.Get().status }, func(status indicator) {
					switch status {
					case pending:
						ui.Box().Style(s.Size(8), s.Shrink(0), s.Radius(4), s.Background(t.Warning))
					case running:
						ui.Spinner().Style(s.Size(14), s.TextColor(t.Accent)).Label(i18n.T("home_running"))
					case unread:
						ui.Box().Style(s.Size(8), s.Shrink(0), s.Radius(4), s.Background(t.Accent)).Label(i18n.T("home_unread_message"))
					}
				})
			})
		})
	})
}

// A directory has one keyed scroll track and a sticky header per section.
type directorySection struct {
	ids    func() []string
	header func(*ui.Context)
	row    func(*ui.Context, string, ui.ListRow)
}

type directoryKey struct {
	section int
	id      string
	header  bool
}
type directoryItem struct {
	directoryKey
	first, last, final bool
}

func (a *app) directoryList(c *ui.Context, first, second directorySection) {
	sections := [...]directorySection{first, second}
	items := ui.NewMemoFunc(func() []directoryItem {
		a.observe()
		var result []directoryItem
		for section, group := range sections {
			ids := group.ids()
			if len(ids) == 0 {
				continue
			}
			result = append(result, directoryItem{directoryKey: directoryKey{section: section, header: true}})
			for i, id := range ids {
				result = append(result, directoryItem{directoryKey: directoryKey{section: section, id: id}, first: i == 0, last: i == len(ids)-1})
			}
		}
		if len(result) > 0 {
			result[len(result)-1].final = true
		}
		return result
	}, slices.Equal[[]directoryItem])
	list := ui.List(items, func(item directoryItem) directoryKey { return item.directoryKey }, func(item directoryItem, r ui.ListRow) {
		group := sections[item.section]
		var pad float32
		if item.final {
			pad = dockClearance - 6
		} else if item.last {
			pad = viewport.CardGap
		}
		ui.Column().Style(s.Width(s.Fill), s.PaddingBottom(pad)).Children(func() {
			viewport.CardRow(c, item.header, item.last).Children(func() {
				if item.header {
					group.header(c)
					return
				}
				if !item.first {
					if a.tab == 1 {
						line(c, 68)
					} else {
						line(c, 70)
					}
				}
				group.row(c, item.id, r)
			})
		})
	}).Header(func(item directoryItem) bool { return item.header }).KeepOffset(true)
	viewport.Fade(c, list.Element, a.scroll[a.tab], dockClearance).Style(homeBody, s.ClipInset(s.Inset{Radius: 22}))
}

func categoryHeader(title string) func(*ui.Context) {
	return func(c *ui.Context) {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 10, 6, 10)).Children(func() { section(c, title) })
	}
}

func (a *app) directoryBot(id string) inbox.Bot {
	for i := range a.overview.Bots {
		if a.overview.Bots[i].ID == id {
			return a.overview.Bots[i]
		}
	}
	return inbox.Bot{}
}

func (a *app) contacts(c *ui.Context) {
	t := &s.Palette
	section := func(title string, group bool) directorySection {
		return directorySection{func() []string {
			indices := a.contactIndices(group)
			ids := make([]string, len(indices))
			for i, index := range indices {
				ids[i] = a.overview.Bots[index].ID
			}
			return ids
		}, categoryHeader(title), func(c *ui.Context, id string, _ ui.ListRow) {
			type profile struct{ name, description string }
			p := ui.NewMemo(func() profile { a.observe(); b := a.directoryBot(id); return profile{b.Name, a.contactDescription(b)} })
			name := func() string { return p.Get().name }
			button(ui.Row().Style(s.Align(s.Center), s.Gap(12), s.Padding(12, 16)), name, a.action(func() { a.showBot(a.directoryBot(id)) })).Children(func() {
				a.avatar(c, id, group, 40)
				ui.Column().Style(homeFlex, s.Gap(4)).Children(func() {
					label(c, name, 16, t.Text).Style(s.Ellipsis("…"))
					ui.Show(func() bool { return p.Get().description != "" }, func() {
						label(c, func() string { return p.Get().description }, 14, t.TextMuted).Style(s.Ellipsis("…"))
					})
				})
				icon(c, arrow, 16, t.TextMuted)
			})
		}}
	}
	a.directoryList(c, section(i18n.T("directory_groups"), true), section(i18n.T("directory_my_assistants"), false))
}

func (a *app) projects(c *ui.Context) {
	t := &s.Palette
	type summary struct {
		name, detail, when string
		branch             bool
	}
	// Resolve the latest chat once per snapshot, not once per mounted row.
	type projectIndex struct {
		latest map[string]int
		recent []int
	}
	index := ui.NewMemoFunc(func() projectIndex {
		a.observe()
		latest, recent := a.projectChats()
		return projectIndex{latest, recent}
	}, func(a, b projectIndex) bool {
		return slices.Equal(a.recent, b.recent) && maps.Equal(a.latest, b.latest)
	})
	projects := directorySection{func() []string {
		ids := make([]string, len(a.overview.Projects))
		for i, p := range a.overview.Projects {
			ids[i] = wire.String(p, "id")
		}
		return ids
	}, func(c *ui.Context) {
		ui.Row().Style(s.Height(44), s.PaddingX(16), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(func() string { a.observe(); return a.hostLabel() }, func(name string) { label(c, name, 14, t.TextMuted).Style(homeFlex) })
			a.connectedBadge(c)
		})
	}, func(c *ui.Context, id string, r ui.ListRow) {
		p := ui.NewMemo(func() summary {
			a.observe()
			project := a.overview.Project(id)
			ch, detail, branch := a.projectInfo(project, index.Get().latest)
			return summary{wire.String(project, "name"), detail, age(ch.Updated), branch}
		})
		name := func() string { return p.Get().name }
		button(ui.Row().Style(s.Height(70), s.PaddingX(14), s.Gap(12), s.Align(s.Center)), name, a.action(func() { a.parent, a.project, a.page = a.page, a.overview.Project(id), project })).Children(func() {
			ui.DynamicOn(r.Index, func(i int) { projectTile(c, max(0, i-1), 44) })
			ui.Column().Style(homeFlex, s.Gap(4)).Children(func() {
				label(c, name, 17, t.Text)
				ui.Show(func() bool { return p.Get().detail != "" }, func() {
					ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
						ui.Show(func() bool { return p.Get().branch }, func() { icon(c, branchIcon, 14, t.TextMuted) })
						label(c, func() string { return p.Get().detail }, 14, t.TextMuted).Style(s.Shrink(1))
					})
				})
			})
			ui.Show(func() bool { return p.Get().when != "" }, func() {
				label(c, func() string { return p.Get().when }, 14, t.TextMuted)
			})
			icon(c, arrow, 16, t.TextMuted)
		})
	}}
	recent := directorySection{func() []string {
		var ids []string
		for _, i := range index.Get().recent {
			ids = append(ids, a.overview.Chats[i].ID)
		}
		return ids
	}, categoryHeader(i18n.T("directory_recent_chats")), func(c *ui.Context, id string, _ ui.ListRow) { a.chatRow(c, inbox.Chat{ID: id}) }}
	a.directoryList(c, projects, recent)
}

func (a *app) appearanceView(c *ui.Context) {
	t := &s.Palette
	mode := ui.NewMemo(func() mygo.ThemeSource { a.observe(); return a.mode })
	current := ui.NewMemo(func() brandColor { a.observe(); return a.color() })
	card(c, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(16, 12), s.Gap(6)).Children(func() {
			for _, option := range []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark} {
				name := themeNames()[option]
				active := func() bool { return mode.Get() == option }
				button(ui.Column().Selected(active).Style(homeFlex, s.Gap(10), s.Align(s.Center)), name, a.action(func() { a.chooseMode(option) })).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(143), s.BorderWidth(1.5), s.BorderColor(t.Border), s.When(active, s.BorderColor(t.Accent)), s.Radius(17), s.Padding(3)).Children(func() {
						preview := ui.Box().Style(s.Size(s.Fill)).PassThrough(true).Draw(func(pt *ui.Painter, r ui.Rect) { current.Peek().preview(pt, r, option) })
						ui.Effect(func() { current.Get(); preview.Repaint() })
					})
					label(c, name, 14, t.Text).Style(s.When(active, s.TextColor(t.Accent)))
				})
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.PaddingX(6)).Children(func() {
		label(c, i18n.T("theme_brand_color"), 15, t.TextMuted).Style(s.Grow(1))
		ui.DynamicOn(current.Get, func(b brandColor) { label(c, b.name.Text(), 14, t.Accent) })
	})
	card(c, func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(12, 8)).Children(func() {
			for _, b := range brands {
				active := func() bool { return current.Get().key == b.key }
				button(ui.Box().Selected(active).Style(homeFlex, s.Height(46), centerContent), b.name.Text(), a.action(func() { a.chooseBrand(b) })).Children(func() {
					ui.Box().Style(s.Size(40), s.Radius(20), homeCenter, s.When(active, s.BorderWidth(2), s.BorderColor(t.Accent))).Children(func() {
						ui.Box().Style(s.Size(31), s.Radius(16), homeCenter, s.Background(b.day.Accent)).Children(func() {
							ui.Show(active, func() { icon(c, check, 18, outgoingText) })
						})
					})
				})
			}
		})
	})
	section(c, i18n.T("theme_preview"))
	card(c, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Gap(14)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() { outgoingBubble(c, i18n.T("theme_preview_question")) })
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Image(faces[1]).Style(s.Size(31))
				ui.Text(i18n.T("theme_preview_answer")).Style(s.FontSize(16), s.TextColor(t.Text), homeFlex)
			})
		})
	})
}
