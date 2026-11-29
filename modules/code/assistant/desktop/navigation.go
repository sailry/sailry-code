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

// The Work navigation keeps Sailry above the board, inbox and connected projects.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	ui.Column(c.Key("nav-frame")).Fill().Children(func() {
		ui.Scroll(c.Key("nav")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(m.item).Gap(m.hair).Children(func() {
				row := sailryRow(s)
				navRow(c, "nav-sailry", row.displayName(c), s.View == viewRecipient, func() {
					navGlyph(c, row, m.cardAvatar)
				}, navTrail{waiting: row.Waiting}, func() {
					if a.Select != nil {
						a.Select(sailry)
					}
				})
				navBoardRow(c, s, a)
				navInboxRow(c, s, a)
				navProjects(c, s, a)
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

// navTrail is a navigation row's trailing facts, in this order.
type navTrail struct {
	waiting bool
	inbox   int
	host    string // the host tag, only with several hosts
}

// navRow is one navigation entry: a 16 DIP leading mark, the title, then
// the trailing facts.
func navRow(c *ui.Context, key, title string, selected bool, leading func(), t navTrail, open func()) {
	p, m := theme.Of(c), metricsOf(c)
	var trailing func()
	if t.waiting || t.inbox > 0 || t.host != "" {
		trailing = func() {
			ui.Row(c.Key("trail")).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
				if t.host != "" {
					kit.Tags(c.Key("host"), t.host).Shrink(0)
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
	mark := func(health service.Health) func() {
		return func() {
			ui.Box(c.Key("health")).Size(6, 6).Radius(3).Background(healthTone(theme.Of(c), health)).Shrink(0)
		}
	}
	ui.Column(c.Key("projects")).FillWidth().Gap(m.hair).Children(func() {
		// The projects are the host's own: each is listed, in the default
		// mode until its lead is set, so there is nothing to add here.
		navSection(c, "projects", i18n.T(c, "assistant_projects"), nil, nil, func() {
			ui.Column(c.Key("project-rows")).FillWidth().Gap(m.hair).Children(func() {
				for _, proj := range s.CharterProjects {
					proj := proj
					selected := s.View == viewProject && s.SelectedProject == proj.ProjectID
					navRow(c, "proj-"+proj.ProjectID.String(), proj.Name, selected, mark(proj.Charter.Health),
						navTrail{inbox: proj.OpenInbox, host: host}, func() {
							if a.OpenProject != nil {
								a.OpenProject(proj.ProjectID)
							}
						})
				}
				for _, proj := range s.RemoteProjects {
					proj := proj
					navRow(c, "proj-"+proj.Node.String()+"-"+proj.ID.String(), proj.Name, false, mark(proj.Charter.Health),
						navTrail{waiting: proj.Waiting, inbox: proj.Inbox, host: proj.Host}, func() {
							if a.OpenProjectOn != nil {
								a.OpenProjectOn(proj.Node, proj.ID)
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
		open := ui.Local(c.Root(), "work-projects-expanded", func() bool { return true })
		parts = ui.CollapsibleBase(c, open)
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
