package mobile

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type shortcut struct {
	title    string
	icon     *ui.SVG
	ink      ui.Color
	tap      func()
	selected bool
}

func shortcuts(c *ui.Context, options ...shortcut) {
	t := c.Theme()
	ui.Row(c).FillWidth().Padding(10, 4).Gap(2).Children(func() {
		for _, opt := range options {
			elem := button(ui.Column(c.Key(opt.title)).Grow(1).Basis(0).Gap(8).Padding(6, 0).Radius(14).Center(), opt.title, opt.tap)
			color := t.Text
			if opt.selected {
				elem.Selected(true).Background(t.Accent.Alpha(.08))
				color = t.Accent
			}
			elem.Children(func() {
				squareIcon(c, opt.icon, opt.ink, 46)
				label(c, opt.title, 14, color).MaxWidthPercent(100).Ellipsis("…")
			})
		}
	})
}

func squareIcon(c *ui.Context, svg *ui.SVG, tone ui.Color, sz float32) {
	ui.Box(c).Size(sz, sz).Shrink(0).Radius(sz * .31).Center().Background(tone.Alpha(.11)).Children(func() { icon(c, svg, sz*.51, tone) })
}

func projectTile(c *ui.Context, i int, size float32) {
	t := c.Theme()
	tones := [...]ui.Color{t.Accent, t.Accent.Mix(t.Danger, .31), t.Warning, t.Success}
	squareIcon(c, folder, tones[i%len(tones)], size)
}

func (a *app) workspace(p wire.Object) (string, string) {
	id, tree := wire.String(p, "id"), wire.String(p, "worktree")
	for _, item := range a.overview.Worktrees {
		if item["id"] != tree || item["project"] != id {
			continue
		}
		name := path.Base(strings.ReplaceAll(wire.String(item, "path"), "\\", "/"))
		if name == "." || name == "/" {
			name = wire.String(p, "name")
		}
		return name, wire.String(item, "branch")
	}
	if a.demo != nil {
		switch id {
		case "atlas":
			return "harbor-api", "main"
		case "lumen":
			return "lumen-web", "fix/login"
		case "mobile":
			return "mobile-ui", "main"
		}
		return wire.String(p, "name"), "main"
	}
	return wire.String(p, "name"), ""
}

func directoryAction(c *ui.Context, title string, g *ui.SVG, ink, fill ui.Color, tap func()) {
	button(ui.Row(c.Key(title)).Height(48).Center().Gap(7).Grow(1).Basis(0).Radius(16).Background(fill), title, tap).Children(func() {
		if g != nil {
			icon(c, g, 19, ink)
		}
		ui.Text(c, title).FontSize(16).TextColor(ink).MinWidth(0).Shrink(1).MaxLines(2).TextAlign(ui.Center)
	})
}

func (a *app) projectSummary(c *ui.Context) {
	p := a.project
	id, name := wire.String(p, "id"), wire.String(p, "name")
	repo, branch := a.workspace(p)
	t := c.Theme()
	card(c, func() {
		ui.Row(c).Height(78).PaddingX(16).Gap(11).AlignItems(ui.Center).Children(func() {
			projectTile(c, 0, 40)
			ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
				label(c, repo, 16, t.Text).Ellipsis("…")
				label(c, a.hostLabel(), 14, t.TextMuted).Ellipsis("…")
			})
			if branch != "" {
				button(ui.Row(c).Height(44).MaxWidthPercent(43).Radius(13).Background(t.Accent.Alpha(.10)).AlignItems(ui.Center).Gap(6).PaddingX(12), branch, func() { a.push("worktrees", p) }).Children(func() {
					icon(c, branchIcon, 16, t.Accent)
					label(c, branch, 14, t.Accent).Shrink(1).Ellipsis("…")
				})
			}
		})
	})
	card(c, func() {
		shortcuts(c,
			shortcut{i18n.T("chat_terminal"), prompt, t.TextMuted, func() { a.openTerminal(id) }, false},
			shortcut{i18n.T("common_files"), folder, t.Accent, func() { a.push("files", p) }, false},
			shortcut{"Git", branchIcon, t.Accent.Mix(t.Danger, .3), func() { a.push("git", p) }, false},
			shortcut{i18n.T("chat_ports"), portsIcon, t.Success, func() { a.push("ports", p) }, false},
		)
	})
	ui.Row(c).FillWidth().Gap(10).Children(func() {
		fill, ink := viewport.Primary(t)
		directoryAction(c, i18n.T("chat_new"), nil, ink, fill, func() { a.openThread(inbox.Chat{ProjectID: id, Title: name}) })
		directoryAction(c, i18n.T("directory_view_tasks"), nil, t.Accent, t.Surface, func() { a.push("tasks", wire.Object{"project": id}) })
	})
}

// Keep the active thread and its scroll position while viewing a profile.
type profileOrigin struct {
	bot, group inbox.Bot
}

func (a *app) openProfile(b inbox.Bot) {
	th := a.thread
	th.leaveMenu()
	th.profile = &profileOrigin{a.bot, a.groupParent}
	a.bot, a.groupParent, a.page = b, inbox.Bot{}, contact
	if th.from != contact {
		a.parent = th.from
	}
}

func (a *app) returnToChat() {
	th := a.thread
	a.bot, a.groupParent, a.page = th.profile.bot, th.profile.group, chat
	th.profile = nil
	a.acknowledgeRead()
}

func (a *app) editContact(b inbox.Bot) { a.push("contacts", wire.Object{"bot": b.ID}) }
func (a *app) startChat(b inbox.Bot) {
	a.openThread(inbox.Chat{BotID: b.ID, Title: b.Name, Group: b.Group})
}

func (a *app) profileSummary(c *ui.Context, b inbox.Bot, latest inbox.Chat) {
	t := c.Theme()
	ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Box(c).Padding(3).Radius(29).Background(t.Surface).Children(func() { a.avatar(c, b.ID, b.Group, 75) })
		label(c, b.Name, 20, t.Text).MaxWidthPercent(95).Ellipsis("…")
		if desc := wire.String(b.Profile, "description"); desc != "" {
			ui.Text(c, desc).TextColor(t.TextMuted).TextAlign(ui.Center).FontSize(14).MaxLines(2).Ellipsis("…")
		}
	})
	ui.Row(c).FillWidth().Gap(10).Children(func() {
		fill, ink := viewport.Primary(t)
		directoryAction(c, i18n.T("common_message"), messages, ink, fill, func() {
			if latest.ID != "" {
				a.openThread(latest)
				return
			}
			a.startChat(b)
		})
		directoryAction(c, i18n.T("directory_view_tasks"), listIcon, t.Text, t.Surface, func() { a.push("tasks", wire.Object{"bot": b.ID}) })
	})
}

func inlineAction(c *ui.Context, title string, g *ui.SVG, fn func()) {
	t := c.Theme()
	button(ui.Row(c.Key(title)).Height(44).MinWidth(44).Center().Gap(5), title, fn).Children(func() {
		if g != nil {
			icon(c, g, 16, t.Accent)
		}
		label(c, title, 14, t.Accent)
	})
}

func (a *app) roster(c *ui.Context, b inbox.Bot) {
	t := c.Theme()
	ui.Row(c).PaddingX(16).Height(46).FillWidth().AlignItems(ui.Center).Children(func() {
		label(c, i18n.T("contact_members"), 14, t.TextMuted).Grow(1)
		inlineAction(c, i18n.T("directory_manage"), nil, func() { a.editContact(b) })
	})
	viewport.SurfaceStrip(c).FillWidth().Height(88).Children(func() {
		ui.Row(c).PaddingX(10).Gap(3).Children(func() {
			for _, m := range a.overview.Members(inbox.Chat{BotID: b.ID, Group: true}) {
				button(ui.Column(c.Key(m.ID)).Width(64).AlignItems(ui.Center).Gap(6), m.Name, func() { a.groupParent, a.bot = b, m }).Children(func() {
					a.avatar(c, m.ID, false, 44)
					label(c, m.Name, 14, t.Text).MaxWidthPercent(100).Ellipsis("…")
				})
			}
			title := i18n.T("common_add")
			button(ui.Column(c).Width(64).AlignItems(ui.Center).Gap(6), title, func() { a.editContact(b) }).Children(func() {
				ui.Box(c).Size(44, 44).Radius(22).Background(t.SurfaceHover).Center().Children(func() { icon(c, plus, 22, t.Text) })
				label(c, title, 14, t.TextMuted)
			})
		})
	})
}

func (a *app) directoryView(c *ui.Context) {
	_, h := c.Size()
	top, _, bottom, _ := c.SafeArea()
	t := c.Theme()
	b := a.currentBot()
	pid := wire.String(a.project, "id")
	var recent []*inbox.Chat
	if a.page != composeChat {
		for i := range a.overview.Chats {
			ch := &a.overview.Chats[i]
			if a.page == contact && ch.BotID == b.ID && ch.ProjectID == "" && (ch.PermissionScope == inbox.PermissionDirectory || a.demo != nil) || a.page == project && ch.ProjectID == pid {
				recent = append(recent, ch)
			}
		}
	}
	if a.page == contact {
		for i := range a.overview.Archived {
			old := &a.overview.Archived[i]
			if old.ReadOnly && old.BotID == b.ID {
				recent = append(recent, old)
			}
		}
	}
	header := func(c *ui.Context) {
		switch a.page {
		case contact:
			var latest inbox.Chat
			if len(recent) > 0 && !recent[0].ReadOnly {
				latest = *recent[0]
			}
			a.profileSummary(c, b, latest)
		case project:
			a.projectSummary(c)
		}
	}
	heading := func(c *ui.Context) {
		ui.Row(c).FillWidth().Height(46).PaddingX(16).AlignItems(ui.Center).Children(func() {
			if a.page == contact {
				label(c, i18n.T("directory_recent_chats"), 14, t.TextMuted).Grow(1)
				inlineAction(c, i18n.T("chat_new"), compose, func() { a.startChat(b) })
			} else {
				label(c, i18n.T("directory_project_chats"), 14, t.TextMuted)
			}
		})
		if len(recent) == 0 {
			ui.Column(c).FillWidth().Grow(1).MinHeight(132).Center().PaddingBottom(16).Children(func() {
				a.emptyContent(c, messages, i18n.T("directory_no_conversations"))
			})
		}
	}
	conversation := func(c *ui.Context, j int) {
		ch := *recent[j]
		if j > 0 {
			line(c, 16)
		}
		// The sample inbox leads with the contact name. Inside that
		// contact's history use the opening question to identify the chat.
		if items := a.demo[ch.ID]; len(items) > 0 && items[0].User && items[0].Text != "" &&
			(ch.Title == b.Name || ch.Title == wire.String(a.project, "name")) {
			ch.Title = items[0].Text
		}
		if a.page == project {
			a.chatRow(c, ch)
			return
		}
		button(ui.Row(c.Key(ch.ID)).FillWidth().Height(58).Gap(12).PaddingX(16).AlignItems(ui.Center), ch.Title, func() { a.openThread(ch) }).Children(func() {
			icon(c, messages, 20, t.Text)
			label(c, ch.Title, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
			if ch.ReadOnly {
				label(c, i18n.T("chat_read_only"), 14, t.TextMuted)
			}
			label(c, age(ch.Updated), 14, t.TextMuted)
			icon(c, arrow, 15, t.TextMuted)
		})
	}
	// The summary stays visible in portrait. In short viewports it scrolls
	// with the list so the final conversation remains reachable.
	compact := h-top-bottom < 560
	ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(6, 16, 10, 16).Gap(viewport.CardGap).Children(func() {
		if a.page == composeChat {
			a.recipientBar(c)
			a.recipients(c.Key(a.recipient))
			return
		}
		if !compact {
			header(c)
		}
		if len(recent) == 0 && !compact && (!b.Group || a.page == project || h-top-bottom >= 640) {
			if a.page == contact && b.Group {
				card(c, func() { a.roster(c, b) })
			}
			viewport.Frame(c).Children(func() { heading(c) })
			return
		}
		key := "bot:" + b.ID
		if a.page == project {
			key = "project:" + pid
		}
		viewport.CardList(c.Key(key), nil, 1+len(recent)).ItemKey(func(i int) any {
			if i == 0 {
				return "summary"
			}
			return "chat:" + recent[i-1].ID
		}).Rows(func(item ui.ListRow) {
			c, i := item.Context, item.Index
			if i == 0 {
				ui.Column(c).FillWidth().Gap(viewport.CardGap).Children(func() {
					if compact {
						header(c)
					}
					if a.page == contact && b.Group {
						card(c, func() { a.roster(c, b) })
					}
					viewport.CardRow(c, true, len(recent) == 0).Children(func() { heading(c) })
				})
				return
			}
			viewport.CardRow(c, false, i == len(recent)).Children(func() { conversation(c, i-1) })
		})
	})
}

func (a *app) recipientBar(c *ui.Context) {
	t := c.Theme()
	pick := func(id string) func() {
		return func() {
			if a.recipient == id {
				a.recipient = ""
			} else {
				a.recipient = id
			}
		}
	}
	card(c, func() {
		shortcuts(c,
			shortcut{i18n.T("directory_general_chat"), messages, t.Accent, func() { a.openThread(inbox.Chat{Title: i18n.T("chat_new")}) }, false},
			shortcut{i18n.T("directory_assistants"), bots, t.Success, pick("role"), a.recipient == "role"},
			shortcut{i18n.T("directory_groups"), newTeam, t.Accent.Mix(t.Danger, .3), pick("team"), a.recipient == "team"},
			shortcut{i18n.T("common_projects"), folder, t.Warning, pick("project"), a.recipient == "project"},
		)
	})
}

func (a *app) recipients(c *ui.Context) {
	t := c.Theme()
	var bots []int
	if a.recipient != "project" {
		for i, b := range a.overview.Bots {
			if a.recipient == "role" && b.Group || a.recipient == "team" && !b.Group {
				continue
			}
			bots = append(bots, i)
			if a.recipient == "" && len(bots) == 4 {
				break
			}
		}
	}
	projects := a.overview.Projects
	if a.recipient != "" && a.recipient != "project" {
		projects = nil
	}
	total := len(bots) + len(projects)
	if total == 0 {
		viewport.Frame(c).Center().Children(func() {
			symbol := person
			if a.recipient == "project" {
				symbol = folder
			}
			a.emptyContent(c, symbol, i18n.T("directory_no_contacts"))
		})
		return
	}
	viewport.CardList(c, nil, total).Rows(func(item ui.ListRow) {
		c, i := item.Context, item.Index
		first := i == 0 || i == len(bots)
		last := i+1 == len(bots) || i+1 == total
		row := viewport.CardRow(c, first, last)
		if first && i > 0 {
			row.MarginTop(viewport.CardGap)
		}
		row.Children(func() {
			if first {
				title := i18n.T("directory_frequent")
				switch {
				case i >= len(bots):
					title = i18n.T("common_projects")
				case a.recipient == "role":
					title = i18n.T("directory_my_assistants")
				case a.recipient == "team":
					title = i18n.T("directory_groups")
				}
				label(c, title, 14, t.TextMuted).Padding(14, 16, 4, 16)
			} else {
				line(c, 16)
			}
			if i < len(bots) {
				b := a.overview.Bots[bots[i]]
				button(ui.Row(c.Key(b.ID)).FillWidth().Height(64).PaddingX(16).AlignItems(ui.Center).Gap(12), b.Name, func() { a.startChat(b) }).Children(func() {
					a.avatar(c, b.ID, b.Group, 39)
					label(c, b.Name, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
					icon(c, arrow, 15, t.TextMuted)
				})
				return
			}
			p := projects[i-len(bots)]
			name, id := wire.String(p, "name"), wire.String(p, "id")
			button(ui.Row(c.Key(id)).FillWidth().Height(54).PaddingX(16).AlignItems(ui.Center).Gap(10), name, func() { a.openThread(inbox.Chat{Title: name, ProjectID: id}) }).Children(func() {
				icon(c, folder, 20, t.Text)
				label(c, name, 16, t.Text).Grow(1).Basis(0).Ellipsis("…")
				if repo, _ := a.workspace(p); repo != name {
					label(c, repo, 14, t.TextMuted).MaxWidthPercent(42).Ellipsis("…")
				}
				icon(c, arrow, 15, t.TextMuted)
			})
		})
	})
}
