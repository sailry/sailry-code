package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderNavigation draws the board above the rule, then group chats, teams and roles.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Scroll(c.Key("nav")).Fill().Children(func() {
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
}

// navGroupChats always shows: Sailry's group chat leads, created group chats
// follow, and the heading's add action opens the inline create form.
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
		label := i18n.T(c, "assistant_group_chats")
		navLabel(c, "groups-lbl", label, len(members), func() {
			add := kit.Action(c.Key("add"), icons.Plus, i18n.T(c, "assistant_group_new"), form.open || !s.CanCreateGroup || a.CreateGroup == nil)
			add.OnClick(form.start)
		})
		if form.open {
			renderGroupCreate(c, form, s, a)
		}
		for _, r := range members {
			navRecipientRow(c, s, a, r)
		}
	})
}

func navRecipientRow(c *ui.Context, s screen, a screenActions, row recipientRow) {
	navRow(c, row, true, s.Selected == row.Key && !s.Board, func() { a.Select(row.Key) })
}

// navGroup leaves out a section without members. Its label row has the
// native sidebar's section height.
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
	navLabel(c, key+"-lbl", label, len(members), nil)
	for _, r := range members {
		navRecipientRow(c, s, a, r)
	}
}

// navLabel is a section heading: its label and member count, then an
// optional trailing action at the end of the row.
func navLabel(c *ui.Context, key, label string, count int, action func()) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key)).FillWidth().Margin(m.tight, 0, 0, 0).MinHeight(m.control + m.item).Gap(m.tight).PaddingX(m.item).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
		ui.Text(c, fmt.Sprint(count)).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
		if action != nil {
			ui.Row(c.Key("action")).Margin(0, 0, 0, ui.Auto).Shrink(0).Children(action)
		}
	})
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
			lead.Children(func() { renderAvatarAt(c, entry, m.cardAvatar) })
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
