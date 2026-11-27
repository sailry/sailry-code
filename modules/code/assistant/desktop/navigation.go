package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderNavigation draws the left sidebar: the board pinned above a rule,
// Sailry, then the Teams and Roles sections. A section without members is
// left out instead of showing an empty heading.
func renderNavigation(c *ui.Context, s screen, a screenActions) {
	p := theme.Of(c)
	ui.Scroll(c.Key("nav")).Fill().Children(func() {
		ui.Column(c).FillWidth().Padding(8).Gap(gapRow).Children(func() {
			board := recipientRow{Key: "board", Name: i18n.T(c, "assistant_board")}
			navRow(c, board, false, s.Board, func() {
				if a.ShowBoard != nil {
					a.ShowBoard()
				}
			})
			ui.Box(c.Key("pin-rule")).FillWidth().Height(1).Margin(6, 4, 6, 4).Background(p.Separator())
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

// navGroup draws a section heading with its member count, then its rows.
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
	p := theme.Of(c)
	ui.Box(c.Key(key + "-gap")).FillWidth().Height(12)
	ui.Row(c.Key(key + "-lbl")).FillWidth().Gap(6).PaddingX(8).MinHeight(24).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(p.MutedForeground).SingleLine().Grow(1).Shrink(1).MinWidth(0)
		ui.Text(c, fmt.Sprint(len(members))).FontSize(11).TextColor(p.Description()).SingleLine().Shrink(0)
	})
	for _, r := range members {
		navRecipientRow(c, s, a, r)
	}
}

// navRow renders one focusable sidebar button named by its label. Object rows
// show avatar, name and latest message, and a warning dot while the
// conversation waits for you; the board row is one line. Selection uses the
// sidebar accent fill, not font weight.
func navRow(c *ui.Context, entry recipientRow, twoLine, selected bool, onClick func()) {
	p := theme.Of(c)
	row := ui.ButtonBase(c.Key(entry.Key)).Label(entry.Name).FillWidth().Padding(6, 8).Radius(p.Radius).Cursor(ui.CursorPointer).OnClick(onClick)
	if twoLine {
		row.MinHeight(rowHeight)
	} else {
		row.MinHeight(34)
	}
	accent := p.SidebarAccent
	if accent.A == 0 {
		accent = p.Active
	}
	switch {
	case selected:
		row.Background(accent).AccessSelected(true)
	case row.Pressed():
		row.Background(p.Active)
	case row.Hovered():
		row.Background(p.Hover)
	}
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			if !twoLine {
				ui.Box(c.Key("lead")).Size(avatarSize, 20).Shrink(0).Center().Children(func() {
					ui.Icon(c, boardIcon).FontSize(16).TextColor(p.Foreground)
				})
				ui.Text(c, entry.Name).FontSize(13).TextColor(p.Foreground).SingleLine().Shrink(1)
				return
			}
			renderAvatarAt(c, entry, avatarSize)
			preview, ink := entry.Preview, p.MutedForeground
			if preview == "" {
				preview, ink = i18n.T(c, "assistant_no_messages"), p.Description()
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, entry.Name).FontSize(13).TextColor(p.Foreground).SingleLine().Ellipsis("…")
				ui.Text(c, preview).FontSize(12).TextColor(ink).SingleLine().Ellipsis("…")
			})
			if entry.Waiting {
				ui.Box(c.Key("wait")).Size(dotSize, dotSize).Radius(dotSize / 2).Background(p.Warning).Shrink(0)
			}
		})
	})
}
