package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderNavigation draws the board above the rule, then Sailry, teams and roles.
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
			if len(s.Recipients) != 0 {
				navRecipientRow(c, s, a, s.Recipients[0])
			}
			navGroup(c, s, a, "team", "teams", i18n.T(c, "assistant_teams"))
			navGroup(c, s, a, "role", "roles", i18n.T(c, "assistant_roles"))
		})
	})
}

func navRecipientRow(c *ui.Context, s screen, a screenActions, row recipientRow) {
	navRow(c, row, true, s.Selected == row.Key && !s.Board, func() { a.Select(row.Key) })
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
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key(key+"-lbl")).FillWidth().Margin(m.section, 0, 0, 0).Gap(m.tight).PaddingX(m.item).MinHeight(m.control).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(1).MinWidth(0)
		ui.Text(c, fmt.Sprint(len(members))).FontSize(m.caption).TextColor(p.Description()).SingleLine().Shrink(0)
	})
	for _, r := range members {
		navRecipientRow(c, s, a, r)
	}
}

// navRow keeps the name and waiting indicator together so a long preview
// gets the full text column. Selection only changes the row's colors.
func navRow(c *ui.Context, entry recipientRow, recipient, selected bool, onClick func()) {
	p, m := theme.Of(c), metricsOf(c)
	row := ui.ButtonBase(c.Key(entry.Key)).Label(entry.Name).FillWidth().Padding(m.item).Radius(p.Radius).FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(onClick)
	if recipient {
		row.MinHeight(m.rowHeight)
	} else {
		row.MinHeight(m.control + m.item*2)
	}
	ink := p.SidebarForeground
	switch {
	case selected:
		row.Background(p.Selected()).AccessSelected(true)
		if p.SidebarAccent.A > 0 {
			row.Background(p.SidebarAccent)
			ink = p.SidebarAccentForeground
		}
	case row.Pressed():
		row.Background(p.Active)
	case row.Hovered():
		row.Background(p.Hover)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
			if !recipient {
				ui.Box(c.Key("lead")).Width(m.avatar).Shrink(0).Center().Children(func() {
					ui.Icon(c, boardIcon).FontSize(m.inset).TextColor(ink)
				})
				ui.Text(c, entry.Name).FontSize(m.title).FontWeight(500).TextColor(ink).SingleLine().Shrink(1).MinWidth(0)
				return
			}
			renderAvatarAt(c, entry, m.avatar)
			preview, secondary := entry.Preview, p.MutedForeground
			if preview == "" {
				preview, secondary = i18n.T(c, "assistant_no_messages"), p.Description()
			}
			if selected && p.SidebarAccent.A > 0 {
				secondary = ink
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(m.hair).Children(func() {
				ui.Row(c.Key("name")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
					ui.Text(c, entry.Name).FontSize(m.title).FontWeight(500).TextColor(ink).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
					if entry.Waiting {
						ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
					}
				})
				ui.Text(c, preview).FontSize(m.caption).TextColor(secondary).FillWidth().MaxLines(2).Ellipsis("…")
			})
		})
	})
}
