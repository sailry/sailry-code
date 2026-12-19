//go:build mygo1

package mobile

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type shortcut struct {
	title    string
	icon     *ui.SVG
	ink      s.Color
	tap      func()
	selected bool
}

func shortcuts(c *ui.Context, options ...shortcut) {
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 4), s.Gap(2)).Children(func() {
		for _, opt := range options {
			elem := button(ui.Column().Style(homeFlex, s.Gap(8), s.Padding(6, 0), s.Radius(14), centerContent), opt.title, opt.tap)
			color := t.Text
			if opt.selected {
				elem.Selected(true).Style(s.Background(t.Accent.Alpha(.08)))
				color = t.Accent
			}
			elem.Children(func() {
				squareIcon(c, opt.icon, opt.ink, 46)
				label(c, opt.title, 14, color).Style(s.MaxWidth(s.Fill), s.Ellipsis("…"))
			})
		}
	})
}

func squareIcon(c *ui.Context, svg *ui.SVG, tone s.Color, sz float32) {
	ui.Box().Style(s.Size(sz), s.Shrink(0), s.Radius(sz*.31), centerContent, s.Background(tone.Alpha(.11))).Children(func() { icon(c, svg, sz*.51, tone) })
}

func projectTile(c *ui.Context, i int, size float32) {
	ui.DynamicOn(c.Theme, func(t *ui.Theme) {
		tones := [...]s.Color{t.Accent, t.Accent.Mix(t.Danger, .31), t.Warning, t.Success}
		squareIcon(c, folder, tones[i%len(tones)], size)
	})
}

func directoryAction(c *ui.Context, title string, g *ui.SVG, ink, fill s.Color, tap func()) {
	button(ui.Row().Style(s.Height(48), centerContent, s.Gap(7), homeFlex, s.Radius(16), s.Background(fill)), title, tap).Children(func() {
		if g != nil {
			icon(c, g, 19, ink)
		}
		ui.Text(title).Style(s.FontSize(16), s.TextColor(ink), s.MinWidth(0), s.Shrink(1), s.MaxLines(2), s.TextAlign(s.Center))
	})
}

func inlineAction(c *ui.Context, title string, g *ui.SVG, fn func()) {
	t := &s.Palette
	button(ui.Row().Style(s.Height(44), s.MinWidth(44), centerContent, s.Gap(5)), title, fn).Children(func() {
		if g != nil {
			icon(c, g, 16, t.Accent)
		}
		label(c, title, 14, t.Accent)
	})
}

func (a *app) projectSummary(c *ui.Context) {
	t := &s.Palette
	type location struct{ repo, branch, host string }
	card(c, func() {
		ui.Row().Style(s.Height(78), s.PaddingX(16), s.Gap(11), s.Align(s.Center)).Children(func() {
			projectTile(c, 0, 40)
			ui.DynamicOn(func() location {
				a.observe()
				repo, branch := a.workspace(a.project)
				return location{repo, branch, a.hostLabel()}
			}, func(p location) {
				ui.Column().Style(homeFlex, s.Gap(4)).Children(func() {
					label(c, p.repo, 16, t.Text).Style(s.Ellipsis("…"))
					label(c, p.host, 14, t.TextMuted).Style(s.Ellipsis("…"))
				})
				if p.branch != "" {
					button(ui.Row().Style(s.Height(44), s.MaxWidth(s.Percent(43)), s.Radius(13), s.Background(t.Accent.Alpha(.10)), s.Align(s.Center), s.Gap(6), s.PaddingX(12)), p.branch, a.action(func() { a.push("worktrees", a.project) })).Children(func() {
						icon(c, branchIcon, 16, t.Accent)
						label(c, p.branch, 14, t.Accent).Style(s.Shrink(1), s.Ellipsis("…"))
					})
				}
			})
		})
	})
	id := func() string { return wire.String(a.project, "id") }
	card(c, func() {
		ui.DynamicOn(c.Theme, func(theme *ui.Theme) {
			shortcuts(c,
				shortcut{i18n.T("chat_terminal"), prompt, t.TextMuted, a.action(func() { a.openTerminal(id()) }), false},
				shortcut{i18n.T("common_files"), folder, t.Accent, a.action(func() { a.push("files", a.project) }), false},
				shortcut{"Git", branchIcon, theme.Accent.Mix(theme.Danger, .3), a.action(func() { a.push("git", a.project) }), false},
				shortcut{i18n.T("chat_ports"), portsIcon, t.Success, a.action(func() { a.push("ports", a.project) }), false},
			)
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.DynamicOn(c.Theme, func(theme *ui.Theme) {
			fill, ink := viewport.Primary(theme)
			directoryAction(c, i18n.T("chat_new"), nil, ink, fill, a.action(func() { a.openThread(inbox.Chat{ProjectID: id(), Title: wire.String(a.project, "name")}) }))
		})
		directoryAction(c, i18n.T("directory_view_tasks"), nil, t.Accent, t.Surface, a.action(func() { a.push("tasks", wire.Object{"project": id()}) }))
	})
}

func (a *app) profileSummary(c *ui.Context, b inbox.Bot, latest inbox.Chat) {
	t := &s.Palette
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Box().Style(s.Padding(3), s.Radius(29), s.Background(t.Surface)).Children(func() { a.avatar(c, b.ID, b.Group, 75) })
		label(c, b.Name, 20, t.Text).Style(s.MaxWidth(s.Percent(95)), s.Ellipsis("…"))
		if desc := wire.String(b.Profile, "description"); desc != "" {
			ui.Text(desc).Style(s.TextColor(t.TextMuted), s.TextAlign(s.Center), s.FontSize(14), s.MaxLines(2), s.Ellipsis("…"))
		}
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.DynamicOn(c.Theme, func(theme *ui.Theme) {
			fill, ink := viewport.Primary(theme)
			directoryAction(c, i18n.T("common_message"), messages, ink, fill, a.action(func() {
				if latest.ID != "" {
					a.openThread(a.liveChat(latest))
					return
				}
				a.startChat(b)
			}))
		})
		directoryAction(c, i18n.T("directory_view_tasks"), listIcon, t.Text, t.Surface, a.action(func() { a.push("tasks", wire.Object{"bot": b.ID}) }))
	})
}

func (a *app) roster(c *ui.Context, b inbox.Bot) {
	t := &s.Palette
	ui.Row().Style(s.PaddingX(16), s.Height(46), s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		label(c, i18n.T("contact_members"), 14, t.TextMuted).Style(s.Grow(1))
		inlineAction(c, i18n.T("directory_manage"), nil, a.action(func() { a.editContact(b) }))
	})
	viewport.SurfaceStrip(c).Style(s.Width(s.Fill), s.Height(88)).Children(func() {
		ui.Row().Style(s.PaddingX(10), s.Gap(3)).Children(func() {
			ui.For(func() []inbox.Bot { a.observe(); return a.overview.Members(inbox.Chat{BotID: b.ID, Group: true}) }, func(m inbox.Bot) string { return m.ID }, func(m inbox.Bot) {
				button(ui.Column().Style(s.Width(64), s.Align(s.Center), s.Gap(6)), m.Name, a.action(func() { a.groupParent, a.bot = a.currentBot(), m })).Children(func() {
					a.avatar(c, m.ID, false, 44)
					label(c, m.Name, 14, t.Text).Style(s.MaxWidth(s.Fill), s.Ellipsis("…"))
				})
			})
			title := i18n.T("common_add")
			button(ui.Column().Style(s.Width(64), s.Align(s.Center), s.Gap(6)), title, a.action(func() { a.editContact(b) })).Children(func() {
				ui.Box().Style(s.Size(44), s.Radius(22), s.Background(t.SurfaceHover), centerContent).Children(func() { icon(c, plus, 22, t.Text) })
				label(c, title, 14, t.TextMuted)
			})
		})
	})
}

func (a *app) directoryView(c *ui.Context) {
	ui.Column().Style(homeBody, s.Padding(6, 16, 10, 16), s.Gap(viewport.CardGap)).Children(func() {
		if a.page == composeChat {
			a.recipientBar(c)
			a.recipients(c)
			return
		}
		type target struct {
			id    string
			group bool
		}
		projectPage := a.page == project
		ui.DynamicOn(func() target {
			a.observe()
			if projectPage {
				return target{id: wire.String(a.project, "id")}
			}
			b := a.currentBot()
			return target{b.ID, b.Group}
		}, func(selected target) {
			state := ui.NewScrollState()
			// The summary stays fixed in portrait. Only crossing a layout threshold
			// changes its parent; live conversations and roster edits keep their keys.
			height := func() float32 { in := c.SafeArea().Get(); return c.Size().Get().Height - in.Top - in.Bottom }
			recent := ui.NewMemoFunc(func() []string {
				a.observe()
				chats := a.directoryChats(a.currentBot())
				ids := make([]string, 0, len(chats)+1)
				ids = append(ids, "")
				for _, ch := range chats {
					ids = append(ids, ch.ID)
				}
				return ids
			}, slices.Equal[[]string])
			header := func() {
				if projectPage {
					a.projectSummary(c)
					return
				}
				type profile struct{ name, desc, latest string }
				ui.DynamicOn(func() profile {
					a.observe()
					b := a.currentBot()
					p := profile{name: b.Name, desc: wire.String(b.Profile, "description")}
					if ids := recent.Get(); len(ids) > 1 {
						latest := a.liveChat(inbox.Chat{ID: ids[1]})
						if !latest.ReadOnly && latest.BotID != "" {
							p.latest = latest.ID
						}
					}
					return p
				}, func(p profile) { a.profileSummary(c, a.currentBot(), inbox.Chat{ID: p.latest}) })
			}
			roster := func() {
				if selected.group {
					card(c, func() { a.roster(c, a.currentBot()) })
				}
			}
			heading := func() {
				t := &s.Palette
				ui.Row().Style(s.Width(s.Fill), s.Height(46), s.PaddingX(16), s.Align(s.Center)).Children(func() {
					if projectPage {
						label(c, i18n.T("directory_project_chats"), 14, t.TextMuted)
						return
					}
					label(c, i18n.T("directory_recent_chats"), 14, t.TextMuted).Style(s.Grow(1))
					inlineAction(c, i18n.T("chat_new"), compose, a.action(func() { a.startChat(a.currentBot()) }))
				})
				ui.Show(func() bool { return len(recent.Get()) == 1 }, func() {
					ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(132), centerContent, s.PaddingBottom(16)).Children(func() { a.emptyContent(c, messages, i18n.T("directory_no_conversations")) })
				})
			}
			ui.DynamicOn(func() bool { return height() < 560 }, func(compact bool) {
				if !compact {
					header()
				}
				ui.Show(func() bool { return !compact && len(recent.Get()) == 1 && (!selected.group || height() >= 640) }, func() {
					roster()
					viewport.Frame(c).Children(heading)
				}, func() {
					list := ui.List(recent, func(id string) string { return id }, func(id string, r ui.ListRow) {
						if id == "" {
							ui.Column().Style(s.Width(s.Fill), s.Gap(viewport.CardGap)).Children(func() {
								if compact {
									header()
								}
								roster()
								viewport.CardRow(c, true, false).Style(s.When(func() bool { return len(recent.Get()) == 1 }, s.Radius(22))).Children(heading)
							})
							return
						}
						viewport.CardRow(c, false, false).Style(s.When(func() bool { return r.Index() == len(recent.Get())-1 }, s.Radius(0, 0, 22, 22))).Children(func() {
							ui.Show(func() bool { return r.Index() > 1 }, func() { line(c, 16) })
							if projectPage {
								a.chatRow(c, inbox.Chat{ID: id})
								return
							}
							a.contactConversation(c, id)
						})
					})
					viewport.Fade(c, list.Element, state, 0).Style(homeBody, s.ClipInset(s.Inset{Radius: 22}))
				})
			})
		})
	})
}

func (a *app) contactConversation(c *ui.Context, id string) {
	t := &s.Palette
	current := func() inbox.Chat {
		ch := a.liveChat(inbox.Chat{ID: id})
		if ch.BotID == "" {
			for _, old := range a.overview.Archived {
				if old.ID == id {
					ch = old
					break
				}
			}
		}
		return a.directoryChat(ch, a.currentBot())
	}
	type history struct {
		title, when string
		readOnly    bool
	}
	ui.DynamicOn(func() history { a.observe(); ch := current(); return history{ch.Title, age(ch.Updated), ch.ReadOnly} }, func(p history) {
		button(ui.Row().Style(s.Width(s.Fill), s.Height(58), s.Gap(12), s.PaddingX(16), s.Align(s.Center)), p.title, a.action(func() { a.openThread(current()) })).Children(func() {
			icon(c, messages, 20, t.Text)
			label(c, p.title, 16, t.Text).Style(homeFlex, s.Ellipsis("…"))
			if p.readOnly {
				label(c, i18n.T("chat_read_only"), 14, t.TextMuted)
			}
			label(c, p.when, 14, t.TextMuted)
			icon(c, arrow, 15, t.TextMuted)
		})
	})
}

func (a *app) recipientBar(c *ui.Context) {
	pick := func(id string) func() { return a.action(func() { a.pickRecipient(id) }) }
	card(c, func() {
		type choice struct {
			kind  string
			theme *ui.Theme
		}
		ui.DynamicOn(func() choice { a.observe(); return choice{a.recipient, c.Theme()} }, func(sel choice) {
			t := &s.Palette
			shortcuts(c,
				shortcut{i18n.T("directory_general_chat"), messages, t.Accent, a.action(func() { a.openThread(inbox.Chat{Title: i18n.T("chat_new")}) }), false},
				shortcut{i18n.T("directory_assistants"), bots, t.Success, pick("role"), sel.kind == "role"},
				shortcut{i18n.T("directory_groups"), newTeam, sel.theme.Accent.Mix(sel.theme.Danger, .3), pick("team"), sel.kind == "team"},
				shortcut{i18n.T("common_projects"), folder, t.Warning, pick("project"), sel.kind == "project"},
			)
		})
	})
}

func (a *app) recipients(c *ui.Context) {
	t := &s.Palette
	type key struct {
		id      string
		project bool
	}
	type entry struct {
		key
		name, heading    string
		last, gap, group bool
	}
	items := ui.NewMemoFunc(func() []entry {
		a.observe()
		bots, projects := a.recipientOptions()
		rows := make([]entry, 0, len(bots)+len(projects))
		for i, index := range bots {
			b := a.overview.Bots[index]
			row := entry{key: key{b.ID, false}, name: b.Name, last: i+1 == len(bots), group: b.Group}
			if i == 0 {
				row.heading = a.recipientHeading(false)
			}
			rows = append(rows, row)
		}
		for i, p := range projects {
			name, id := wire.String(p, "name"), wire.String(p, "id")
			row := entry{key: key{id, true}, name: name, last: i+1 == len(projects)}
			if i == 0 {
				row.heading = a.recipientHeading(true)
				row.gap = len(bots) > 0
			}
			rows = append(rows, row)
		}
		return rows
	}, slices.Equal[[]entry])
	state := ui.NewScrollState()
	ui.Watch(func() string { a.observe(); return a.recipient }, func(string, string) { state.ScrollTo(0, 0) })
	ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
		viewport.Frame(c).Style(centerContent).Children(func() {
			ui.DynamicOn(func() bool { a.observe(); return a.recipient == "project" }, func(project bool) {
				symbol := person
				if project {
					symbol = folder
				}
				a.emptyContent(c, symbol, i18n.T("directory_no_contacts"))
			})
		})
	}, func() {
		list := ui.List(items, func(item entry) key { return item.key }, func(item entry, _ ui.ListRow) {
			row := viewport.CardRow(c, item.heading != "", item.last)
			if item.gap {
				row.Style(s.MarginTop(viewport.CardGap))
			}
			row.Children(func() {
				if item.heading != "" {
					label(c, item.heading, 14, t.TextMuted).Style(s.Padding(14, 16, 4, 16))
				} else {
					line(c, 16)
				}
				if !item.project {
					button(ui.Row().Style(s.Width(s.Fill), s.Height(64), s.PaddingX(16), s.Align(s.Center), s.Gap(12)), item.name, a.action(func() { a.startChat(a.directoryBot(item.id)) })).Children(func() {
						a.avatar(c, item.id, item.group, 39)
						label(c, item.name, 16, t.Text).Style(homeFlex, s.Ellipsis("…"))
						icon(c, arrow, 15, t.TextMuted)
					})
					return
				}
				button(ui.Row().Style(s.Width(s.Fill), s.Height(54), s.PaddingX(16), s.Align(s.Center), s.Gap(10)), item.name, a.action(func() { a.openThread(inbox.Chat{Title: item.name, ProjectID: item.id}) })).Children(func() {
					icon(c, folder, 20, t.Text)
					label(c, item.name, 16, t.Text).Style(homeFlex, s.Ellipsis("…"))
					ui.DynamicOn(func() string {
						a.observe()
						repo, _ := a.workspace(a.overview.Project(item.id))
						return repo
					}, func(repo string) {
						if repo != item.name {
							label(c, repo, 14, t.TextMuted).Style(s.MaxWidth(s.Percent(42)), s.Ellipsis("…"))
						}
					})
					icon(c, arrow, 15, t.TextMuted)
				})
			})
		})
		viewport.Fade(c, list.Element, state, 0).Style(homeBody, s.ClipInset(s.Inset{Radius: 22}))
	})
}
