package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderNavigation draws New task above the list, then the board above the
// rule, group chats, teams and roles. Like the conversation sidebar's New
// session button, New task stays put while the list scrolls.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("nav-frame")).Fill().Children(func() {
		ui.Column(c.Key("nav-new")).FillWidth().Shrink(0).Padding(m.inset, m.item, m.tight, m.item).Children(func() {
			navTaskNew(c, s, a)
		})
		ui.Scroll(c.Key("nav")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Padding(m.item).Gap(m.hair).Children(func() {
				board := recipientRow{Key: "board", Name: i18n.T(c, "assistant_board")}
				navRow(c, board, false, s.Board, func() {
					if a.ShowBoard != nil {
						a.ShowBoard()
					}
				})
				ui.Box(c.Key("pin-rule")).FillWidth().Height(1).Margin(m.tight, m.item).Background(p.Separator())
				navGroupChats(c, s, a)
				navGroup(c, s, a, "team", "teams", i18n.T(c, "assistant_teams"))
				navGroup(c, s, a, "role", "roles", i18n.T(c, "assistant_roles"))
			})
		})
	})
}

// navTaskNew is the full-width primary New task button, built like the
// conversation sidebar's New session button: Kit's Primary with a plus and
// a label, sized by the theme's metrics (mark for the icon, title for the
// label). The SDK does not expose the theme's New session fill or ornament
// to modules, so it keeps Kit's primary colors.
//
// The form and the create write belong to the board, which knows the
// filter's project; from a recipient this shows the board and the board opens
// the form there, so the click never lands in the recipient's conversation.
func navTaskNew(c *ui.Context, s screen, a screenActions) {
	state := taskUIOf(c)
	m := metricsOf(c)
	label := i18n.T(c, "assistant_task_new")
	b := kit.Primary(c.Key("task-new"), label, !s.CanWrite || a.CreateTask == nil).FillWidth()
	b.Children(func() {
		ui.Icon(c, icons.Plus).FontSize(m.mark)
		ui.Text(c, label).FontSize(m.title).SingleLine()
	}).OnClick(func() {
		if s.Board {
			state.create.start(s)
			return
		}
		if a.ShowBoard != nil {
			state.create.pending = true
			a.ShowBoard()
		}
	})
	if state.create.refocus {
		// The New task dialog closed; the focus comes back to its opener.
		state.create.refocus = false
		b.Focus()
	}
	kit.Tooltip(c, b, i18n.T(c, "assistant_task_new_hint"))
}

// navSections is which navigation sections are expanded. It lives on the
// window root so a redraw or a remounted navigation column keeps it;
// sections start expanded. Collapsing hides rows only: the selection stays.
type navSections struct{ groups, teams, roles bool }

type navSectionsKey struct{}

func navOpen(c *ui.Context, key string) *bool {
	open := ui.Local(c.Root(), navSectionsKey{}, func() navSections { return navSections{true, true, true} })
	switch key {
	case "teams":
		return &open.teams
	case "roles":
		return &open.roles
	}
	return &open.groups
}

// navGroupChats always shows: Sailry's group chat leads, created group chats
// follow, and the heading's add action opens the inline create form. The form
// sits outside the collapsible rows, so add works on a collapsed section and
// neither control changes the other.
func navGroupChats(c *ui.Context, s screen, a screenActions) {
	var members []recipientRow
	for _, r := range s.Recipients {
		if r.Key == sailry {
			members = append([]recipientRow{r}, members...)
		} else if r.Group == groupRecipientKind {
			members = append(members, r)
		}
	}
	section := ui.Column(c.Key("groups")).FillWidth().Gap(metricsOf(c).hair)
	form := ui.Local(section, "create", func() groupCreateForm { return groupCreateForm{} })
	section.Children(func() {
		navSection(c, "groups", i18n.T(c, "assistant_group_chats"), len(members), func() {
			add := kit.Action(c.Key("add"), icons.Plus, i18n.T(c, "assistant_group_new"), form.open || !s.CanCreateGroup || a.CreateGroup == nil)
			add.OnClick(form.start)
		}, func() {
			if form.open {
				renderGroupCreate(c, form, s, a)
			}
		}, func() {
			navRows(c, s, a, members)
		})
	})
}

func navRecipientRow(c *ui.Context, s screen, a screenActions, row recipientRow) {
	navRow(c, row, true, s.Selected == row.Key && !s.Board, func() { a.Select(row.Key) })
}

func navRows(c *ui.Context, s screen, a screenActions, members []recipientRow) {
	ui.Column(c.Key("rows")).FillWidth().Gap(metricsOf(c).hair).Children(func() {
		for _, r := range members {
			navRecipientRow(c, s, a, r)
		}
	})
}

// navGroup leaves out a section without members.
func navGroup(c *ui.Context, s screen, a screenActions, group, key, label string) {
	var members []recipientRow
	for _, r := range s.Recipients {
		if r.Group == group {
			members = append(members, r)
		}
	}
	if len(members) == 0 {
		return
	}
	ui.Column(c.Key(key)).FillWidth().Children(func() {
		navSection(c, key, label, len(members), nil, nil, func() { navRows(c, s, a, members) })
	})
}

// navSection follows the conversation sidebar's section (Hosts, Chats,
// Projects): a 32 heading whose title is the disclosure trigger, in the
// muted ink at 70%, with a chevron that turns with the panel and shows on
// hover or keyboard focus. The member count follows the title. action sits
// beside the trigger, so it never toggles the section; lead renders between
// the heading and the collapsible rows and stays visible when collapsed.
func navSection(c *ui.Context, key, label string, count int, action, lead, rows func()) {
	p, m := theme.Of(c), metricsOf(c)
	muted := p.MutedForeground.Alpha(0.7)
	height := m.control + m.item
	var parts ui.CollapsibleParts
	ui.Row(c.Key(key+"-head")).FillWidth().Margin(m.tight, 0, 0, 0).Height(height).AlignItems(ui.Center).Children(func() {
		parts = ui.CollapsibleBase(c, navOpen(c, key))
		t := parts.Trigger
		t.Label(label).Grow(1).Shrink(1).MinWidth(0).Height(height).PaddingX(m.item).Gap(m.tight).Radius(p.Radius).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).TextColor(muted).Children(func() {
			ui.Text(c, label).FontSize(m.title).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Text(c, fmt.Sprint(count)).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
			chevron := ui.Icon(c, icons.ChevronDown).FontSize(m.caption).Shrink(0).Rotate(-90 * (1 - parts.Progress()))
			if !t.Hovered() && !t.FocusVisible() {
				chevron.Opacity(0)
			}
		})
		if action != nil {
			ui.Row(c.Key("action")).PaddingEnd(m.item).Shrink(0).AlignItems(ui.Center).Children(action)
		}
	})
	if lead != nil {
		lead()
	}
	parts.Panel(rows)
}

// navRow follows the Harness conversation sidebar row: the same minimum row
// height (28), horizontal padding and gap, radius, Palette.SidebarItem fill
// and sidebar text tokens, and the default focus ring. A recipient without a
// real latest message is a single line; only a real preview adds a second
// line and grows the row. Selection changes colors only.
func navRow(c *ui.Context, entry recipientRow, recipient, selected bool, onClick func()) {
	p, m := theme.Of(c), metricsOf(c)
	preview := recipient && entry.Preview != ""
	name := entry.displayName(c)
	row := ui.ButtonBase(c.Key(entry.Key)).Label(name).AccessSelected(selected).
		FillWidth().MinWidth(0).MinHeight(m.avatar).PaddingX(m.item).Gap(m.item).Radius(p.Radius).
		Cursor(ui.CursorPointer).OnClick(onClick)
	if preview {
		row.Description(entry.Preview).PaddingY(m.tight).AlignItems(ui.Start)
	} else {
		row.AlignItems(ui.Center)
	}
	hovered := row.Hovered()
	row.Background(p.SidebarItem(selected, hovered))
	ink, secondary := p.MutedForeground, p.MutedForeground
	switch {
	case selected:
		ink = p.SidebarAccentForeground
		if p.SidebarAccent.A > 0 {
			secondary = ink
		}
	case hovered:
		ink = p.SidebarForeground
	}
	row.TextColor(ink).Children(func() {
		// The lead slot is about one 14 line high, so in a row that grows for
		// its preview it stays beside the name.
		lead := ui.Box(c.Key("lead")).Size(m.cardAvatar, m.cardAvatar).Shrink(0).Center()
		if !recipient {
			lead.Children(func() { ui.Icon(c, boardIcon).FontSize(m.mark).TextColor(ink) })
		} else {
			lead.Children(func() { navGlyph(c, entry, m.cardAvatar) })
		}
		ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
			ui.Row(c.Key("name")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
				ui.Text(c, name).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				if entry.Waiting {
					ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
				}
			})
			if preview {
				ui.Text(c.Key("preview"), entry.Preview).FontSize(m.caption).TextColor(secondary).FillWidth().MaxLines(2).Ellipsis("…")
			}
		})
	})
}
