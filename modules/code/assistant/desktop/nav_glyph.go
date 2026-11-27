package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// navGlyph is a recipient's mark in the navigation: the same artwork and
// color as renderAvatarAt, without the tinted circle behind it, so the list
// reads like the conversation sidebar's icon column. Avatars elsewhere keep
// their circle.
//
// The SDK exposes team and role avatars only as finished tiles, so the
// tile's fill is cleared on the returned element instead of rebuilding the
// faces from Kit's private artwork.
func navGlyph(c *ui.Context, entry recipientRow, size float32) {
	switch entry.Group {
	case "team":
		kit.TeamAvatar(c, entry.ID, entry.Icon, size).Background(ui.Transparent)
	case "role":
		kit.RoleAvatar(c, entry.ID, entry.Icon, size).Background(ui.Transparent)
	default:
		p := theme.Of(c)
		if entry.nameKey == sailryGroupChatNameKey {
			ui.Icon(c, sailryGroupChatIcon).FontSize(size).TextColor(p.Primary)
			return
		}
		ui.Box(c.Key("bot")).Size(size, size).Shrink(0).Role(ui.RoleImage).Children(func() {
			ui.Icon(c, sailryBotHead).FontSize(size).TextColor(p.Primary)
			ui.Icon(c, sailryBotFace).FontSize(size).TextColor(p.Background).Absolute().Left(0).Top(0)
		})
	}
}
