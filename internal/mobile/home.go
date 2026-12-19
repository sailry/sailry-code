package mobile

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/term"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func tabs() []string {
	return []string{i18n.T("home_messages"), i18n.T("directory_assistants"), i18n.T("common_projects"), i18n.T("home_me")}
}

func (a *app) pending() bool {
	return slices.ContainsFunc(a.overview.Chats, func(ch inbox.Chat) bool { return ch.Pending })
}

// Let the final row clear the floating navigation when scrolled to the end.
const dockClearance = 96

func (a *app) dock(c *ui.Context) {
	t := c.Theme()
	bg := t.Surface
	if t.Dark {
		bg = t.SurfaceHover
	}
	_, _, bottom, _ := c.SafeArea()
	if a.searching && bottom > 100 {
		return
	}
	ui.Row(c).Absolute().Left(12).Right(12).Bottom(10).Radius(28).Gap(4).Padding(5).Shadow(0, 4, 24, 0, dockShadow).Background(bg).Children(func() {
		for i, name := range tabs() {
			e := button(ui.Column(c.Key(i)).Grow(1).Basis(0).Height(58).Gap(4).Center().Radius(23), name, func() { a.tab = i; a.searching = false; a.alerts.denied = false; a.query = ""; a.notice = "" })
			e.Transition(ui.ElementTransition{Duration: 155 * time.Millisecond, Colors: true})
			fg := t.TextMuted
			if a.tab == i {
				fg = t.Accent
				e.Background(t.Accent.Alpha(.13))
			}
			e.Children(func() {
				icon(c, []*ui.SVG{messages, bots, folder, person}[i], 22, fg)
				label(c, name, 14, fg)
				if i == 0 && a.tab != 0 && a.pending() {
					e.Label(i18n.T("home_messages_pending"))
					ui.Box(c).Absolute().LeftPercent(50).Translate(10, 0).Top(5).Size(7, 7).Radius(4).Background(t.Warning)
				}
			})
		}
	})
}

func (a *app) header(c *ui.Context, title string) {
	a.headerAction(c, title, nil)
}

func (a *app) headerAction(c *ui.Context, title string, action func()) {
	ui.Row(c).Height(56).Shrink(0).AlignItems(ui.Center).PaddingX(12).Gap(10).Children(func() {
		circle(c, i18n.T("common_back"), arrow, a.back)
		viewport.PageTitle(c, title, a.recovering)
		if action != nil {
			action()
		} else {
			ui.Box(c).Width(44)
		}
	})
}

func section(c *ui.Context, title string) { label(c, title, 14, c.Theme().TextMuted).PaddingX(6) }

func card(c *ui.Context, body func()) {
	viewport.Card(c).Children(body)
}

func row(c *ui.Context, title, value string, s *ui.SVG, action func()) ui.Element {
	t := c.Theme()
	return button(ui.Row(c.Key(title)).Height(56).PaddingX(16).Gap(12).AlignItems(ui.Center), title, action).Children(func() {
		if s != nil {
			icon(c, s, 21, t.Text)
		}
		viewport.LabelValue(c, title, value)
		icon(c, arrow, 16, t.TextMuted)
	})
}

// Titles and navigation must never be recycled with the list rows.
func (a *app) pageHeader(c *ui.Context) {
	switch a.page {
	case home:
		ui.Column(c.Key("home-header")).FillWidth().Shrink(0).Padding(8, 16, 8, 16).Gap(10).Children(func() {
			if a.tab == 0 && a.searching {
				a.searchHeader(c)
				return
			}
			a.mainHeader(c)
			if a.tab == 0 && a.showOffline() {
				a.offlineBanner(c)
			}
		})
	case devices:
		title := i18n.T("home_my_devices")
		add := func() {
			if !a.removing {
				circle(c, i18n.T("home_pair_device"), scan, a.showPairing)
			}
		}
		if a.client != nil || a.demo != nil {
			a.headerAction(c, title, add)
		} else {
			ui.Row(c).Height(60).PaddingX(16).AlignItems(ui.Center).Shrink(0).Children(func() {
				label(c, title, 28, c.Theme().Text).Grow(1).Basis(0)
				add()
			})
		}
	case themes:
		a.header(c, i18n.T("home_appearance"))
	case archived:
		a.header(c, i18n.T("home_archived_chats"))
	case composeChat:
		a.header(c, i18n.T("chat_new"))
	case contact:
		b := a.currentBot()
		title, edit := i18n.T("chat_assistant_profile"), i18n.T("contact_edit_assistant")
		if b.Group {
			title, edit = i18n.T("chat_group_profile"), i18n.T("contact_edit_group")
		}
		a.headerAction(c, title, func() { circle(c, edit, compose, func() { a.editContact(b) }) })
	case project:
		a.header(c, wire.String(a.project, "name"))
	}
}

func (a *app) mainHeader(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().PaddingX(4).Height(52).AlignItems(ui.Center).Gap(8).Children(func() {
		label(c, tabs()[a.tab], 28, t.Text).Shrink(1)
		if a.recovering() {
			viewport.HeaderSpinner(c)
		}
		ui.Box(c).Grow(1)
		if a.homePlaceholder() {
			return
		}
		if a.tab != 0 && a.showOffline() {
			label(c, i18n.T("chat_reconnecting"), 14, t.Warning)
		}
		if a.tab == 0 {
			circle(c, i18n.T("common_search"), search, func() { a.searching = true; a.query = "" })
			circle(c, i18n.T("chat_new"), compose, a.newConversation)
		}
		if a.tab == 1 {
			circle(c, i18n.T("task_list"), tasksIcon, func() { a.push("tasks", nil) })
		}
		if a.tab == 2 {
			circle(c, i18n.T("home_devices"), screen, a.showDevices)
		}
	})
}

func (a *app) newConversation() {
	a.recipient, a.page = "", composeChat
}

func (a *app) homePlaceholder() bool {
	if a.tab == 3 {
		return a.alerts.denied
	}
	switch a.tab {
	case 1:
		return len(a.overview.Bots) == 0
	case 2:
		return len(a.overview.Projects) == 0
	}
	return false
}

var bellOff = glyph("<path d='M2 2l20 20M8 5a6 6 0 0 1 10 4v4M6 8v4c0 3-2 4-2 5h13M10 20a2 2 0 0 0 4 0'/>")

func (a *app) emptyHome(c *ui.Context) {
	ui.Column(c).Grow(1).Basis(0).MinHeight(0).PaddingBottom(dockClearance).Children(func() {
		if a.tab != 3 && a.recovering() {
			return
		}
		if a.tab != 3 && a.showOffline() {
			emptyState(c, offlineIcon, i18n.T("home_waiting_for_your_computer"), "", i18n.T("home_my_devices"), a.showDevices)
			return
		}
		switch a.tab {
		case 1:
			emptyState(c, bots, i18n.T("home_no_assistants"), "", i18n.T("contact_new_assistant"), func() { a.push("contacts", wire.Object{"kind": "role"}) })
		case 2:
			emptyState(c, folder, i18n.T("home_no_projects"), i18n.T("home_add_project_hint"), i18n.T("home_my_devices"), a.showDevices)
		case 3:
			emptyState(c, bellOff, i18n.T("home_notifications_are_off"), i18n.T("home_notification_hint"), i18n.T("home_back_to_settings"), a.back)
		}
	})
}

func (a *app) offlineBanner(c *ui.Context) {
	t := c.Theme()
	title := i18n.T("home_saved_offline")
	if len(a.overview.Chats) == 0 {
		title = i18n.T("home_connecting_to_computer")
	}
	ui.Row(c).FillWidth().MinHeight(44).PaddingX(13).Gap(8).Background(t.Warning.Alpha(.11)).Radius(15).AlignItems(ui.Center).Children(func() {
		icon(c, offlineIcon, 17, t.Warning)
		ui.Text(c, title).FontSize(14).TextColor(t.Warning).MinWidth(0).Grow(1).Basis(0).MaxLines(2)
		if a.refreshing {
			ui.Spinner(c).Size(16, 16).TextColor(t.Warning)
		} else {
			retry := i18n.T("home_reconnect")
			button(ui.Box(c).MinWidth(44).Height(44).Center(), retry, func() {
				if wire.LocalOnly(a.address) {
					a.alerts.toast = i18n.T("home_local_only")
				}
				a.beginRecovery()
				a.reconnect()
			}).Children(func() { label(c, retry, 14, t.Warning) })
		}
	})
}

func (a *app) searchHeader(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(46).AlignItems(ui.Center).Gap(9).Children(func() {
		ui.Row(c).Grow(1).Basis(0).MinWidth(0).Height(44).PaddingX(12).Gap(6).Radius(14).Background(t.Surface).AlignItems(ui.Center).Children(func() {
			icon(c, search, 18, t.TextMuted)
			title := i18n.T("home_search_messages")
			form.Input(c.Key("message-search"), &a.query).Grow(1).Basis(0).MinWidth(0).Height(44).Padding(0).Background(ui.Color{}).Border(0, t.Border).FocusRing(false).Placeholder(title).Label(title).AutoFocus()
		})
		if a.recovering() {
			viewport.HeaderSpinner(c)
		}
		inlineAction(c, i18n.T("common_cancel"), nil, a.back)
	})
}

const (
	shortcutHeight = 94
	filterHeight   = 52
	chatRowHeight  = 80
)

func (a *app) shortcuts(c *ui.Context) {
	const visible = 4
	cell := max(1, (viewport.ContentWidth(c)-32)/visible)
	ui.Column(c).FillWidth().Height(shortcutHeight).Shrink(0).Padding(0, 16, 6, 16).Children(func() {
		var strip ui.Element
		shortcuts := a.overview.Bots
		first, end := 0, len(shortcuts)
		if len(shortcuts) > visible {
			strip = ui.ScrollHorizontal(c).Scrollbars(false).Fill()
			offset := ui.Local(strip, "shortcuts", func() ui.ScrollState { return ui.ScrollState{} })
			strip.TrackScroll(offset)
			// Leave a screen on either side for a fling, without building
			// every assistant and group avatar in a large directory.
			start := min(len(shortcuts)-visible, max(0, int(offset.X/cell)))
			first, end = max(0, start-visible), min(len(shortcuts), start+visible*2+1)
		} else {
			strip = ui.Column(c).Fill()
		}
		strip.Children(func() {
			ui.Row(c).Height(88).Width(cell * float32(len(shortcuts))).PaddingLeft(cell * float32(first)).Children(func() {
				for _, b := range shortcuts[first:end] {
					button(ui.Column(c.Key(b.ID)).Width(cell).Shrink(0).Center().Gap(6), b.Name, func() { a.showBot(b) }).Children(func() {
						a.drawAvatar(c, b.ID, b.Group, min(52, cell-8), true)
						label(c, b.Name, 14, c.Theme().Text).MaxWidth(max(1, cell-8)).Ellipsis("…")
					})
				}
			})
		})
	})
}

func (a *app) messageFilters(c *ui.Context, header int, pinned bool) {
	t := c.Theme()
	surface := ui.Column(c).FillWidth().Height(filterHeight)
	surface.Children(func() {
		ui.Column(c).FillWidth().Padding(0, 16, 8, 16).Children(func() {
			bar := ui.Row(c).FillWidth().Height(44)
			active := bar.Animate("filter", float32(a.filter), 165*time.Millisecond)
			bar.Children(func() {
				for i, title := range []string{i18n.T("home_recent"), i18n.T("home_unread"), i18n.T("directory_groups"), i18n.T("chat_pending")} {
					fg := t.TextMuted
					if i == a.filter {
						fg = t.Text
					}
					button(ui.Row(c.Key(i)).Height(44).Grow(1).Basis(0).Center().Gap(5), title, func() {
						a.filter = i
						if pinned {
							a.list.ScrollTo(header, ui.Start)
						}
					}).Children(func() {
						label(c, title, 15, fg)
						if i == 3 && a.pending() {
							ui.Box(c).Size(6, 6).Radius(3).Background(t.Warning)
						}
					})
				}
				ui.Box(c).Absolute().LeftPercent(12.5+25*active).Translate(-11, 0).Bottom(0).Size(22, 3).Radius(2).Background(t.Accent)
			})
		})
	})
}

func (a *app) connectedBadge(c *ui.Context) {
	if a.recovering() {
		return
	}
	t := c.Theme()
	ink, title := t.Success, i18n.T("home_connected")
	if !a.overview.Connected && a.demo == nil {
		ink, title = t.Warning, i18n.T("home_offline")
	}
	ui.Row(c).AlignItems(ui.Center).Gap(5).Padding(5, 9).Background(ink.Alpha(.10)).Radius(11).Children(func() {
		ui.Box(c).Size(7, 7).Radius(4).Background(ink)
		label(c, title, 14, ink)
	})
}

var newAssistant = glyph("<circle cx='9' cy='8' r='4'/><path d='M2 21a7 7 0 0 1 11-6m5-2v8m-4-4h8'/>")
var newTeam = glyph("<circle cx='9' cy='8' r='4'/><path d='M2 21a7 7 0 0 1 14 0m0-17a4 4 0 0 1 0 8m1 2q5 1 5 7'/>")

func (a *app) homeSummary(c *ui.Context) {
	t := c.Theme()
	switch a.tab {
	case 1:
		ui.Row(c).FillWidth().Gap(10).Shrink(0).Children(func() {
			for _, kind := range []string{"role", "team"} {
				title, g := i18n.T("contact_new_assistant"), newAssistant
				if kind == "team" {
					title, g = i18n.T("contact_new_group"), newTeam
				}
				button(ui.Row(c.Key(kind)).Grow(1).Basis(0).Height(48).Radius(16).Center().Gap(7).Background(t.Surface), title, func() { a.push("contacts", wire.Object{"kind": kind}) }).Children(func() { icon(c, g, 19, t.Text); label(c, title, 15, t.Text) })
			}
		})
	case 3:
		ui.Row(c).Height(60).Shrink(0).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Box(c).Size(54, 54).Center().Background(t.Surface).Radius(18).Children(func() { ui.Image(c, mark).Size(44, 44) })
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() { label(c, "Sailry", 19, t.Text); label(c, a.hostLabel(), 14, t.TextMuted) })
			a.connectedBadge(c)
		})
	}
}

func age(t time.Time) string {
	return conversationDate(t, time.Now())
}

// Calendar boundaries avoid a 24-hour window spanning two local dates.
func conversationDate(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.In(now.Location())
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch {
	case !local.Before(today) && local.Before(today.AddDate(0, 0, 1)):
		return local.Format("15:04")
	case local.Before(today) && !local.Before(today.AddDate(0, 0, -1)):
		return i18n.T("common_yesterday")
	case local.Before(today) && !local.Before(today.AddDate(0, 0, -6)):
		week := [...]string{i18n.T("home_sun"), i18n.T("home_mon"), i18n.T("home_tue"), i18n.T("home_wed"), i18n.T("home_thu"), i18n.T("home_fri"), i18n.T("home_sat")}
		return week[local.Weekday()]
	default:
		return local.Format("01/02")
	}
}

// Filter indices into the current snapshot. Only visible rows need a chat copy.
type chatRows struct {
	chats []inbox.Chat
	index []int
}

func (rows chatRows) at(i int) inbox.Chat {
	if rows.index != nil {
		i = rows.index[i]
	}
	return rows.chats[i]
}

func (rows chatRows) count() int {
	if rows.index != nil {
		return len(rows.index)
	}
	return len(rows.chats)
}

func (a *app) filteredChats(filter int, search *viewport.TextSearch) chatRows {
	rows := chatRows{chats: a.overview.Chats}
	if filter == 0 && (search == nil || search.Query() == "") {
		return rows
	}
	rows.index = make([]int, 0, len(rows.chats))
	for i, ch := range rows.chats {
		if filter == 1 && !ch.Unread || filter == 2 && !ch.Group || filter == 3 && !ch.Pending {
			continue
		}
		if search.Matches(i, ch.Title, ch.Preview) {
			rows.index = append(rows.index, i)
		}
	}
	return rows
}

// The results own their scroll position. Cancel restores the previous inbox filter and offset.
func (a *app) searchResults(c *ui.Context) {
	panel := ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(0, 10, 2, 10)
	list := a.filteredChats(0, viewport.SearchFor(panel, a.query, len(a.overview.Chats)))
	count := list.count()
	_, _, bottom, _ := c.SafeArea()
	cover := float32(dockClearance)
	if bottom > 100 {
		cover = 0
	}
	panel.Children(func() {
		viewport.Frame(c).Children(func() {
			if count == 0 {
				ui.Column(c).Fill().PaddingBottom(cover).Center().Children(func() { a.emptyContent(c, search, i18n.T("home_no_matches")) })
				return
			}
			view := ui.List(c.Key(a.query), nil, count+1).Fill().MinHeight(0)
			viewport.Surface(c, view, nil, cover).Rows(func(item ui.ListRow) {
				c, i := item.Context, item.Index
				if i == count {
					ui.Box(c).Height(cover + 6)
					return
				}
				if i > 0 {
					line(c, 76)
				}
				a.chatRow(c, list.at(i))
			})
		})
	})
}

func (a *app) messagesView(c *ui.Context) {
	const previewFontSize = 12
	list := a.filteredChats(a.filter, nil)
	count := list.count()
	// One list owns the scroll gesture. The shortcuts scroll away before
	// the filter sticks. Its card is a separate layer, so its bottom corners
	// stay in place even when the last row is offscreen.
	header := 0
	if len(a.overview.Bots) > 0 {
		header = 1
	}
	firstChat := header + 1
	a.list.KeepOffset = true
	ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).MarginBottom(2).Children(func() {
		state := &a.scroll[0]
		height := float32(header * shortcutHeight)
		view := ui.List(c, &a.list, firstChat+count+1).Fill().MinHeight(0)
		first, _ := a.list.Visible()
		pinned := first >= header
		viewport.Inbox(c, view, state, dockClearance, filterHeight, height, pinned)
		if pinned {
			// Keep the filters out of Android's elastic scroll transform.
			ui.Column(c.Key("pinned-filters")).Absolute().Left(0).Right(0).Top(0).Children(func() {
				a.messageFilters(c, header, true)
			})
		}
		if count == 0 {
			// Center in the visible card, excluding the dock and any shortcuts
			// still on screen. Leave gestures with the list underneath.
			top := filterHeight + max(0, height-state.Y)
			ui.Column(c.Key("empty-messages")).Absolute().Top(top).Bottom(dockClearance).Left(16).Right(16).Center().PassThrough().Children(func() {
				title, symbol := i18n.T("directory_no_conversations"), messages
				switch a.filter {
				case 1:
					title = i18n.T("home_no_unread")
				case 2:
					title, symbol = i18n.T("home_no_group_chats"), bots
				case 3:
					title, symbol = i18n.T("home_no_pending"), tasksIcon
				}
				if a.showOffline() && len(a.overview.Chats) == 0 {
					title, symbol = i18n.T("home_waiting_for_your_computer"), offlineIcon
				}
				a.emptyContent(c, symbol, title)
			})
		}
		// Keep a collapsed strip collapsed when filtering to a short list.
		content := filterHeight + count*(chatRowHeight+1) - min(1, count)
		h := view.LayoutBounds().H
		if h <= 0 {
			_, h = c.Size()
		}
		tail := max(float32(dockClearance), h-float32(content))
		view.ItemKey(func(i int) any {
			switch {
			case i < header:
				return "shortcuts"
			case i == header:
				return "filters"
			case i == firstChat+count:
				return "bottom"
			default:
				return "thread:" + list.at(i-firstChat).ID
			}
		}).Rows(func(item ui.ListRow) {
			c, i := item.Context, item.Index
			switch {
			case i < header:
				a.shortcuts(c)
				return
			case i == header:
				if pinned {
					ui.Box(c).Height(filterHeight)
				} else {
					a.messageFilters(c, header, false)
				}
				return
			}
			i -= firstChat
			if i == count {
				ui.Box(c).Height(tail)
				return
			}
			ui.Column(c).MarginX(10).Children(func() {
				if i > 0 {
					line(c, 76)
				}
				a.chatRowWithPreview(c, list.at(i), previewFontSize, c.Theme().TextMuted.Alpha(.88))
			})
		})
	})
}

// Limit shaping work to a single line, including when a draft or host
// snapshot contains the full message. Search still sees the original text.
func previewLine(text string) string {
	const limit = 768
	text = strings.TrimSpace(text)
	truncated := len(text) > limit
	if truncated {
		end := limit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	var line strings.Builder
	for word := range strings.FieldsSeq(text) {
		if len(word) == len(text) && !truncated {
			return text
		}
		if line.Len() == 0 {
			line.Grow(len(text) + len("…"))
		} else {
			line.WriteByte(' ')
		}
		line.WriteString(word)
	}
	if truncated {
		line.WriteString("…")
	}
	return line.String()
}

func (a *app) chatRow(c *ui.Context, ch inbox.Chat) {
	a.chatRowWithPreview(c, ch, 14, c.Theme().TextMuted)
}

func (a *app) chatRowWithPreview(c *ui.Context, ch inbox.Chat, previewSize float32, previewColor ui.Color) {
	t := c.Theme()
	var delivery string
	if pending := a.outbox.Messages(ch.ID); len(pending) > 0 {
		for i := len(pending) - 1; i >= 0; i-- {
			if pending[i].State != inbox.Sent {
				delivery = deliveryLabel(pending[i].State)
				ch.Preview = pending[i].Text
				break
			}
		}
	}
	if ch.Title == "" {
		ch.Title = i18n.T("chat_conversation")
	}
	button(ui.Row(c.Key(ch.ID)).FillWidth().Height(chatRowHeight).PaddingX(14).Gap(12).AlignItems(ui.Center), ch.Title, func() { a.openThread(ch) }).Children(func() {
		a.chatAvatar(c, ch, 48)
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(7).Children(func() {
			ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
				label(c, ch.Title, 17, t.Text).Basis(0).Grow(1)
				label(c, age(ch.Updated), 14, t.TextMuted).Shrink(0)
			})
			ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
				if delivery != "" {
					label(c, delivery, 14, t.Accent).Shrink(0)
				} else if ch.Pending {
					label(c, i18n.T("home_pending"), 14, t.Warning).Shrink(0)
				} else if ch.Running {
					label(c, i18n.T("home_running"), 14, t.Accent).Shrink(0)
				}
				label(c, previewLine(ch.Preview), previewSize, previewColor).Basis(0).Grow(1)
				switch {
				case ch.Pending:
					ui.Box(c).Size(8, 8).Shrink(0).Radius(4).Background(t.Warning)
				case ch.Running:
					ui.Spinner(c).Size(14, 14).TextColor(t.Accent).Label(i18n.T("home_running"))
				case ch.Unread:
					ui.Box(c).Size(8, 8).Shrink(0).Radius(4).Background(t.Accent).Label(i18n.T("home_unread_message"))
				}
			})
		})
	})
}
func (a *app) showBot(b inbox.Bot) { a.parent = a.page; a.bot = b; a.page = contact }

type directorySection struct {
	count  int
	header func(*ui.Context)
	row    func(*ui.Context, int)
}

// Keep both cards on one scroll track. MyGo pins each section heading
// and only builds rows near the screen, even for a large host directory.
func (a *app) directoryList(c *ui.Context, first, second directorySection) {
	if first.count == 0 {
		first, second = second, directorySection{}
	}
	split := first.count + 1
	total := split
	if second.count > 0 {
		total += second.count + 1
	}
	state := &a.directories[a.tab-1]
	state.Header = func(i int) bool { return i == 0 || i == split && split < total }
	state.KeepOffset = true
	list := ui.List(c.Key(a.tab), state, total).Fill().MinHeight(0)
	viewport.Fade(c, list, &a.scroll[a.tab], dockClearance).ClipInset(0, 0, 0, 0, 22).Rows(func(item ui.ListRow) {
		c, i, group := item.Context, item.Index, first
		if i >= split {
			i, group = i-split, second
		}
		last := i == group.count
		var pad float32
		if last {
			pad = viewport.CardGap
			if item.Index == total-1 {
				pad = dockClearance - 6
			}
		}
		ui.Column(c).FillWidth().PaddingBottom(pad).Children(func() {
			viewport.CardRow(c, i == 0, last).Children(func() {
				if i == 0 {
					group.header(c)
				} else {
					group.row(c, i-1)
				}
			})
		})
	})
}

func categoryHeader(title string) func(*ui.Context) {
	return func(c *ui.Context) {
		ui.Column(c).FillWidth().Padding(14, 10, 6, 10).Children(func() { section(c, title) })
	}
}

func (a *app) contacts(c *ui.Context) {
	bots := a.overview.Bots
	order := make([]int, 0, len(bots))
	for i := range bots {
		if bots[i].Group {
			order = append(order, i)
		}
	}
	groups := len(order)
	for i := range bots {
		if !bots[i].Group {
			order = append(order, i)
		}
	}
	section := func(title string, indices []int) directorySection {
		return directorySection{len(indices), categoryHeader(title), func(c *ui.Context, i int) {
			if i > 0 {
				line(c, 68)
			}
			b, t := bots[indices[i]], c.Theme()
			button(ui.Row(c.Key(b.ID)).AlignItems(ui.Center).Gap(12).Padding(12, 16), b.Name, func() { a.showBot(b) }).Children(func() {
				a.avatar(c, b.ID, b.Group, 40)
				ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
					label(c, b.Name, 16, t.Text).Ellipsis("…")
					description := wire.String(b.Profile, "description")
					if b.Group {
						members := a.overview.Members(inbox.Chat{BotID: b.ID, Group: true})
						names := make([]string, 0, len(members))
						for _, member := range members {
							names = append(names, member.Name)
						}
						if len(names) > 0 {
							description = strings.Join(names, i18n.T("common_list_separator"))
						}
					}
					if description != "" {
						label(c, description, 14, t.TextMuted).Ellipsis("…")
					}
				})
				icon(c, arrow, 16, t.TextMuted)
			})
		}}
	}
	a.directoryList(c, section(i18n.T("directory_groups"), order[:groups]), section(i18n.T("directory_my_assistants"), order[groups:]))
}

func (a *app) projects(c *ui.Context) {
	t := c.Theme()
	chats := a.overview.Chats
	latest := make(map[string]int)
	var recent []int
	for i := range chats {
		id := chats[i].ProjectID
		if id == "" {
			continue
		}
		if old, ok := latest[id]; !ok || chats[i].Updated.After(chats[old].Updated) {
			latest[id] = i
		}
		if len(recent) < 5 {
			recent = append(recent, i)
		}
	}
	projects := directorySection{len(a.overview.Projects), func(c *ui.Context) {
		ui.Row(c).Height(44).PaddingX(16).AlignItems(ui.Center).Children(func() {
			label(c, a.hostLabel(), 14, t.TextMuted).Grow(1).Basis(0)
			a.connectedBadge(c)
		})
	}, func(c *ui.Context, i int) {
		p := a.overview.Projects[i]
		if i > 0 {
			line(c, 70)
		}
		id, name := wire.String(p, "id"), wire.String(p, "name")
		var ch inbox.Chat
		if index, ok := latest[id]; ok {
			ch = chats[index]
		}
		summary := ""
		for _, tree := range a.overview.Worktrees {
			if tree["id"] == p["worktree"] && tree["project"] == id {
				summary = wire.String(tree, "branch")
				break
			}
		}
		if a.demo != nil {
			summary = "main"
			if id == "lumen" {
				summary = "fix/login"
			}
		}
		isBranch := summary != ""
		if !isBranch {
			summary = previewLine(ch.Preview)
		}
		button(ui.Row(c.Key(id)).Height(70).PaddingX(14).Gap(12).AlignItems(ui.Center), name, func() {
			a.parent, a.project, a.page = a.page, p, project
		}).Children(func() {
			projectTile(c, i, 44)
			ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
				label(c, name, 17, t.Text)
				if summary != "" {
					ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
						if isBranch {
							icon(c, branchIcon, 14, t.TextMuted)
						}
						label(c, summary, 14, t.TextMuted).Shrink(1)
					})
				}
			})
			if !ch.Updated.IsZero() {
				label(c, age(ch.Updated), 14, t.TextMuted)
			}
			icon(c, arrow, 16, t.TextMuted)
		})
	}}
	a.directoryList(c, projects, directorySection{len(recent), categoryHeader(i18n.T("directory_recent_chats")), func(c *ui.Context, i int) {
		ch := chats[recent[i]]
		if i > 0 {
			line(c, 70)
		}
		a.chatRow(c.Key("recent:"+ch.ID), ch)
	}})
}

func (a *app) currentBot() inbox.Bot {
	for _, current := range a.overview.Bots {
		if current.ID == a.bot.ID {
			return current
		}
	}
	return a.bot
}

func (a *app) openTerminal(id string) {
	p := a.overview.Project(id)
	if p == nil {
		a.notice = i18n.T("home_project_unavailable")
		return
	}
	project := a.projectResources(p)
	project["computer"] = a.hostLabel()
	if a.demo != nil {
		project["sample"] = true
	}
	a.terminal = term.New(a.host, a.client, project, func() {
		if a.win != nil {
			a.win.Invalidate()
		}
	})
	a.page = terminal
}

func deviceName(p wire.Object) string {
	r, _ := p["relationship"].(wire.Object)
	if name := wire.String(r, "name"); name != "" {
		return name
	}
	id := wire.String(p, "id")
	return fmt.Sprintf("%s %s", i18n.T("common_computer"), id[:min(8, len(id))])
}

func (a *app) hostLabel() string {
	if a.demo != nil {
		if name := wire.String(a.sample, "computer"); name != "" {
			return name
		}
		return i18n.T("demo_studio_mac")
	}
	return deviceName(a.address)
}

func themeNames() map[mygo.ThemeSource]string {
	return map[mygo.ThemeSource]string{mygo.ThemeSystem: i18n.T("theme_system"), mygo.ThemeLight: i18n.T("theme_light"), mygo.ThemeDark: i18n.T("theme_dark")}
}

func (a *app) appearanceView(c *ui.Context) {
	t, current := c.Theme(), a.color()
	card(c, func() {
		ui.Row(c).FillWidth().Padding(16, 12).Gap(6).Children(func() {
			for _, mode := range []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark} {
				name := themeNames()[mode]
				button(ui.Column(c.Key(mode)).AccessSelected(a.mode == mode).Grow(1).Basis(0).Gap(10).AlignItems(ui.Center), name, func() {
					a.mode = mode
					if a.win != nil {
						mygo.Theme.SetSource(mode)
						if preferences.Set("appearance", mode) != nil {
							a.notice = i18n.T("theme_save_failed")
						}
					}
				}).Children(func() {
					ink, edge := t.Text, t.Border
					if a.mode == mode {
						ink = t.Accent
						edge = t.Accent
					}
					ui.Box(c).FillWidth().Height(143).Border(1.5, edge).Radius(17).Padding(3).Children(func() {
						ui.Box(c).Fill().PassThrough().Draw(func(pt *ui.Painter, r ui.Rect) {
							current.preview(pt, r, mode)
						})
					})
					label(c, name, 14, ink)
				})
			}
		})
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingX(6).Children(func() {
		label(c, i18n.T("theme_brand_color"), 15, t.TextMuted).Grow(1)
		label(c, current.name.Text(), 14, t.Accent)
	})
	card(c, func() {
		ui.Row(c).FillWidth().Padding(12, 8).Children(func() {
			for _, b := range brands {
				name := b.name.Text()
				button(ui.Box(c.Key(b.key)).AccessSelected(b.key == current.key).Grow(1).Basis(0).Height(46).Center(), name, func() {
					if a.win != nil && preferences.Set("brandColor", b.key) != nil {
						a.notice = i18n.T("theme_save_failed")
						return
					}
					a.brand = b.key
					a.notice = ""
				}).Children(func() {
					outer := ui.Box(c).Size(40, 40).Radius(20).Center()
					if b.key == current.key {
						outer.Border(2, t.Accent)
					}
					outer.Children(func() {
						ui.Box(c).Size(31, 31).Radius(16).Center().Background(b.day.Accent).Children(func() {
							if b.key == current.key {
								icon(c, check, 18, outgoingText)
							}
						})
					})
				})
			}
		})
	})
	section(c, i18n.T("theme_preview"))
	card(c, func() {
		ui.Column(c).FillWidth().Padding(14, 16).Gap(14).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.End).Children(func() { outgoingBubble(c, i18n.T("theme_preview_question")) })
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Image(c, faces[1]).Size(31, 31)
				ui.Text(c, i18n.T("theme_preview_answer")).FontSize(16).TextColor(t.Text).Grow(1).Basis(0)
			})
		})
	})
}

// Each preview paints its own colors, independent of the active mode. The
// system sample splits the same scene so the messages cross the seam.
func (b brandColor) preview(pt *ui.Painter, r ui.Rect, mode mygo.ThemeSource) {
	pt.Clip(r, 14, func() {
		paint := func(t *ui.Theme) {
			fill, _ := viewport.Primary(t)
			card := t.Surface
			if t.Dark {
				card = t.SurfaceHover
				pt.Fill(r, t.Background, 0)
			} else {
				pt.FillGradient(r, ui.LinearGradient{Angle: 145, From: sky.Mix(b.day.Accent, .045), To: t.Background}, 0)
			}
			pt.Fill(ui.Rect{X: r.X + .34*r.W, Y: r.Y + 8, W: .32 * r.W, H: 6}, b.night.SurfaceHover, 3)
			pt.Fill(ui.Rect{X: r.X + .30*r.W, Y: r.Y + 21, W: .62 * r.W, H: 18}, fill, 8)
			for i, h := range []float32{26, 16} {
				pt.Fill(ui.Rect{X: r.X + .08*r.W, Y: r.Y + 47 + float32(i)*34, W: .72 * r.W, H: h}, card, 7)
			}
			pt.Fill(ui.Rect{X: r.X + .08*r.W, Y: r.Y + r.H - 26, W: .84 * r.W, H: 18}, card, 9)
		}
		switch mode {
		case mygo.ThemeDark:
			paint(b.night)
		case mygo.ThemeLight:
			paint(b.day)
		default:
			paint(b.day)
			right := r
			right.W *= .5
			right.X += right.W
			pt.Clip(right, 0, func() { paint(b.night) })
		}
	})
}
