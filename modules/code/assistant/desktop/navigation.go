package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// renderNavigation draws Board, Inbox, Overview, Issues and Reports, then
// the Bots, chartered Projects and Group chats.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	ui.Column(c.Key("nav-frame")).Fill().Children(func() {
		ui.Scroll(c.Key("nav")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(m.item).Gap(m.hair).Children(func() {
				navBoardRow(c, s, a)
				navInboxRow(c, s, a)
				navOverviewRow(c, s, a)
				navGlobalRow(c, "nav-issues", i18n.T(c, "assistant_issues"), iconIssue, s.View == viewIssues, s.OpenIssueCount, a.ShowIssues)
				navGlobalRow(c, "nav-reports", i18n.T(c, "assistant_reports"), iconReports, s.View == viewReports, 0, a.ShowReports)
				navBots(c, s, a)
				navProjects(c, s, a)
				navGroupChats(c, s, a)
			})
		})
	})
}

var boardNavIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16M15 4v16"/></svg>`))

func hasUncharteredProject(s screen) bool {
	if len(s.AvailableProjects) == 0 {
		return false
	}
	chartered := make(map[string]bool, len(s.Charters))
	for _, ch := range s.Charters {
		chartered[ch.Project.String()] = true
	}
	for _, proj := range s.AvailableProjects {
		if !chartered[proj.Key] {
			return true
		}
	}
	return false
}

func navInboxRow(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	label := i18n.T(c, "assistant_inbox")
	var trailing func()
	if s.OpenInboxCount > 0 {
		trailing = func() {
			kit.Badge(c.Key("count"), fmt.Sprint(s.OpenInboxCount), kit.Info).Shrink(0)
		}
	}
	kit.SidebarIconEntryTrailing(c, "nav-inbox", label, s.View == viewInbox, false, func() {
		ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.Inbox).FontSize(m.mark)
		})
	}, trailing, func() {
		if a.ShowInbox != nil {
			a.ShowInbox()
		}
	})
}

func navOverviewRow(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	label := i18n.T(c, "assistant_overview")
	kit.SidebarIconEntryTrailing(c, "nav-overview", label, s.View == viewOverview, false, func() {
		ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.Grid2).FontSize(m.mark)
		})
	}, nil, func() {
		if a.ShowOverview != nil {
			a.ShowOverview()
		}
	})
}

// navBots is the Bots section: the built-in Assistant first, then the
// owner's Bots, then other hosts' Bots with their host tag. A row opens the
// Bot's chat. The heading's
// "+" opens the Bot editor.
func navBots(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	rows := botRows(c, s)
	host := s.hostTag(s.Host)
	navSection(c, "bots", i18n.T(c, "assistant_bots"), func(muted ui.Color) {
		if a.OpenBotDialog == nil {
			return
		}
		kit.IconButton(c.Key("add-bot"), icons.Plus, i18n.T(c, "assistant_bot_new"), 20, false).
			Disabled(!s.CanWrite).TextColor(muted).OnClick(func() { a.OpenBotDialog("") })
	}, nil, func() {
		ui.Column(c.Key("bot-rows")).FillWidth().Gap(m.hair).Children(func() {
			for _, r := range rows {
				r := r
				entry := "nav-bot"
				if r.Key != sailry {
					entry = "nav-" + r.Key
				}
				navRow(c, entry, r.displayName(c), !s.Board && s.View == viewRecipient && s.Selected == r.Key,
					func() { navGlyph(c, r, m.cardAvatar) },
					navTrail{waiting: r.Waiting, host: host}, func() {
						if a.Select != nil {
							a.Select(r.Key)
						}
					})
			}
			for _, r := range s.RemoteBots {
				r := r
				row := botRecipientRow(r.Bot)
				navRow(c, "nav-"+r.Node.String()+"-"+row.Key, botDisplayName(c, r.Bot), false,
					func() { navGlyph(c, row, m.cardAvatar) },
					navTrail{host: r.Host}, func() {
						if a.SelectOn != nil {
							a.SelectOn(r.Node, row.Key)
						}
					})
			}
		})
	})
}

// navTrail is a navigation row's trailing facts, in this order.
type navTrail struct {
	health  service.Health // shown once reported
	waiting bool
	inbox   int
	host    string // the host tag, only with several hosts
}

// navRow is one navigation entry: a 16 DIP leading mark, the title, then
// the trailing facts.
func navRow(c *ui.Context, key, title string, selected bool, leading func(), t navTrail, open func()) {
	p, m := theme.Of(c), metricsOf(c)
	var trailing func()
	if t.health != service.HealthUnknown || t.waiting || t.inbox > 0 || t.host != "" {
		trailing = func() {
			ui.Row(c.Key("trail")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
				if t.host != "" {
					kit.Tags(c.Key("host"), t.host).Shrink(0)
				}
				if t.health != service.HealthUnknown {
					ui.Box(c.Key("health")).Size(6, 6).Radius(3).Background(healthTone(p, t.health)).Shrink(0)
				}
				if t.waiting {
					ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
				}
				if t.inbox > 0 {
					kit.Badge(c.Key("inbox"), fmt.Sprint(t.inbox), kit.Info).Shrink(0)
				}
			})
		}
	}
	kit.SidebarIconEntryTrailing(c, key, title, selected, false, func() {
		ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(leading)
	}, trailing, open)
}

// hostTag is node's tag on navigation rows: empty with a single host.
func (s screen) hostTag(node protocol.NodeID) string {
	if !s.multiHost() {
		return ""
	}
	for _, h := range s.Hosts {
		if h.Node == node {
			return h.Label
		}
	}
	return ""
}

func navBoardRow(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	label := i18n.T(c, "assistant_board")
	var trailing func()
	if s.BoardActiveCount > 0 {
		trailing = func() {
			kit.Badge(c.Key("count"), fmt.Sprint(s.BoardActiveCount), kit.Neutral).Shrink(0)
		}
	}
	kit.SidebarIconEntryTrailing(c, "nav-board", label, s.Board, false, func() {
		ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(func() {
			ui.Icon(c, boardNavIcon).FontSize(m.mark)
		})
	}, trailing, func() {
		if a.ShowBoard != nil {
			a.ShowBoard()
		}
	})
}

func navProjects(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	host := s.hostTag(s.Host)
	// A project's mark is its lead Bot's avatar; its health shows after
	// the name, in the conversation sidebar's 6 DIP dot, once the lead
	// has reported one.
	lead := func(row recipientRow) func() {
		return func() { renderAvatarAt(c, row, m.cardAvatar) }
	}
	ui.Column(c.Key("projects")).FillWidth().Gap(m.hair).Children(func() {
		// The projects are the host's own: each is listed, in the default
		// mode until its lead is set, so there is nothing to add here.
		navSection(c, "projects", i18n.T(c, "assistant_projects"), nil, nil, func() {
			ui.Column(c.Key("project-rows")).FillWidth().Gap(m.hair).Children(func() {
				for _, proj := range s.CharterProjects {
					proj := proj
					selected := s.View == viewProject && s.SelectedProject == proj.ProjectID
					navRow(c, "proj-"+proj.ProjectID.String(), proj.Name, selected, lead(proj.LeadRow),
						navTrail{health: proj.Charter.Health, inbox: proj.OpenInbox, host: host}, func() {
							if a.OpenProject != nil {
								a.OpenProject(proj.ProjectID)
							}
						})
				}
				for _, proj := range s.RemoteProjects {
					proj := proj
					navRow(c, "proj-"+proj.Node.String()+"-"+proj.ID.String(), proj.Name, false, lead(proj.LeadRow),
						navTrail{health: proj.Charter.Health, waiting: proj.Waiting, inbox: proj.Inbox, host: proj.Host}, func() {
							if a.OpenProjectOn != nil {
								a.OpenProjectOn(proj.Node, proj.ID)
							}
						})
				}
			})
		})
	})
}

// navSections is which navigation sections are expanded. It lives on the
// window root so a redraw or a remounted navigation column keeps it;
// sections start expanded. Collapsing hides rows only: the selection stays.
type navSections struct{ bots, projects, groups bool }

type navSectionsKey struct{}

func navOpen(c *ui.Context, key string) *bool {
	open := ui.Local(c.Root(), navSectionsKey{}, func() navSections { return navSections{true, true, true} })
	switch key {
	case "bots":
		return &open.bots
	case "projects":
		return &open.projects
	}
	return &open.groups
}

// navGroupChats lists named group chats as single-line rows with no message
// preview; the heading's add action opens the inline create form outside the
// collapsible rows so add works on a collapsed section.
func navGroupChats(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	var members []recipientRow
	for _, r := range s.Recipients {
		if r.Group == groupRecipientKind {
			members = append(members, r)
		}
	}
	section := ui.Column(c.Key("groups")).FillWidth().Gap(m.hair)
	form := ui.Local(section, "create", func() groupCreateForm { return groupCreateForm{} })
	section.Children(func() {
		navSection(c, "groups", i18n.T(c, "assistant_group_chats"), func(muted ui.Color) {
			// The conversation sidebar's section "+": a 20 DIP icon button
			// in the heading's muted ink.
			disabled := form.open || !s.CanCreateGroup || a.CreateGroup == nil
			kit.IconButton(c.Key("add"), icons.Plus, i18n.T(c, "assistant_group_new"), 20, false).
				Disabled(disabled).TextColor(muted).OnClick(form.start)
		}, func() {
			if form.open {
				renderGroupCreate(c, form, s, a)
			}
		}, func() {
			ui.Column(c.Key("rows")).FillWidth().Gap(m.hair).Children(func() {
				for _, r := range members {
					r := r
					selected := !s.Board && s.View == viewRecipient && s.Selected == r.Key
					var trailing func()
					if r.Waiting {
						trailing = func() {
							ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
						}
					}
					kit.SidebarIconEntryTrailing(c, r.Key, r.displayName(c), selected, false, func() {
						ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(func() {
							navGlyph(c, r, m.cardAvatar)
						})
					}, trailing, func() {
						if a.Select != nil {
							a.Select(r.Key)
						}
					})
				}
			})
		})
	})
}

// navSection follows the conversation sidebar's section (Hosts, Chats,
// Projects): a 32 heading whose title is the disclosure trigger, in the
// muted ink at 70%, with a chevron that turns with the panel and shows on
// hover or keyboard focus. action sits
// beside the trigger, so it never toggles the section; lead renders between
// the heading and the collapsible rows and stays visible when collapsed.
func navSection(c *ui.Context, key, label string, action func(muted ui.Color), lead, rows func()) {
	p, m := theme.Of(c), metricsOf(c)
	muted := p.Description()
	height := m.control + m.item
	var parts ui.CollapsibleParts
	ui.Row(c.Key(key+"-head")).FillWidth().Margin(m.tight, 0, 0, 0).Height(height).AlignItems(ui.Center).Children(func() {
		parts = ui.CollapsibleBase(c, navOpen(c, key))
		t := parts.Trigger
		t.Label(label).Grow(1).Shrink(1).MinWidth(0).Height(height).PaddingX(m.item).Gap(m.tight).Radius(p.Radius).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).TextColor(muted).Children(func() {
			ui.Text(c, label).FontSize(m.title).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			chevron := ui.Icon(c, icons.ChevronDown).FontSize(m.caption).Shrink(0).Rotate(-90 * (1 - parts.Progress()))
			if !t.Hovered() && !t.FocusVisible() {
				chevron.Opacity(0)
			}
		})
		if action != nil {
			ui.Row(c.Key("action")).PaddingEnd(m.item).Shrink(0).AlignItems(ui.Center).Children(func() { action(muted) })
		}
	})
	if lead != nil {
		lead()
	}
	parts.Panel(rows)
}

// navGlobalRow is a top-level view row: Issues or Reports.
func navGlobalRow(c *ui.Context, key, label string, icon *ui.SVG, selected bool, count int, open func()) {
	m := metricsOf(c)
	var trailing func()
	if count > 0 {
		trailing = func() { kit.Badge(c.Key("count"), fmt.Sprint(count), kit.Neutral).Shrink(0) }
	}
	kit.SidebarIconEntryTrailing(c, key, label, selected, false, func() {
		ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center().Children(func() {
			ui.Icon(c, icon).FontSize(m.mark)
		})
	}, trailing, func() {
		if open != nil {
			open()
		}
	})
}
