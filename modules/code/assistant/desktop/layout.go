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

// renderBody draws the main content: notices, then either the custom view
// (active Bot/group chat) or the work board.
func renderBody(c *ui.Context, s screen, a screenActions, content func(*ui.Context)) {
	flushTaskToasts(c, taskUIOf(c))
	// Errors stay above the content so the active workspace remains usable.
	if s.Error != "" {
		notice(c, "err", icons.CircleX, s.Error, true)
	}
	if s.ReadOnly {
		notice(c, "ro", nil, i18n.T(c, "assistant_read_only"), false)
	}
	if content != nil {
		content(c)
		return
	}
	renderBoard(c, s, a)
}

// notice is a full-width line above the content; an error carries its icon
// and the danger color.
func notice(c *ui.Context, key string, icon *ui.SVG, text string, danger bool) {
	p, m := theme.Of(c), metricsOf(c)
	ink, tint := p.MutedForeground, p.Muted
	if danger {
		ink, tint = p.Danger, p.Muted
	}
	ui.Row(c.Key(key)).FillWidth().Gap(m.item).Padding(m.item, m.edge).Background(tint).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(m.mark).TextColor(ink).Shrink(0)
		}
		ui.Text(c, text).FontSize(m.title).TextColor(ink).MaxLines(3).Shrink(1).MinWidth(0)
	})
}

func itemNumber(id uint64) string { return fmt.Sprintf("#T-%d", id) }

// itemProjectName labels a card's project from the board's picker options;
// the zero project is "No project".
func itemProjectName(c *ui.Context, s screen, id protocol.ProjectID) string {
	if id != (protocol.ProjectID{}) {
		key := id.String()
		for _, p := range s.Projects {
			if p.Key == key && p.Name != "" {
				return p.Name
			}
		}
	}
	return i18n.T(c, "assistant_no_project")
}

// statusLabel returns a localized short label for a work-item status.
func statusLabel(c *ui.Context, status service.Status) string {
	switch status {
	case service.Todo:
		return i18n.T(c, "assistant_todo")
	case service.InProgress:
		return i18n.T(c, "assistant_in_progress")
	case service.InReview:
		return i18n.T(c, "assistant_in_review")
	case service.Done:
		return i18n.T(c, "assistant_done")
	}
	return string(status)
}

// statusDot marks a status with Kit's status colors: an outline for To do,
// warning for In progress and success for Done.
func statusDot(c *ui.Context, status service.Status) {
	p, m := theme.Of(c), metricsOf(c)
	dot := ui.Box(c.Key("dot")).Size(m.dot, m.dot).Radius(m.dot / 2).Shrink(0)
	switch status {
	case service.InProgress:
		dot.Background(p.Warning)
	case service.InReview:
		dot.Background(p.Info)
	case service.Done:
		dot.Background(p.Success)
	default:
		dot.Border(1, p.MutedForeground)
	}
}

// The board uses a ring, a clock and a checked disc so workflow states are
// distinguishable by shape in both appearances.
func statusMark(c *ui.Context, status service.Status) {
	statusMarkAt(c, status, metricsOf(c).mark)
}

func statusMarkAt(c *ui.Context, status service.Status, size float32) {
	p := theme.Of(c)
	switch status {
	case service.InProgress:
		ui.Icon(c, icons.Clock).FontSize(size).TextColor(p.Warning).Shrink(0)
	case service.InReview:
		ui.Icon(c, icons.Inbox).FontSize(size).TextColor(p.Info).Shrink(0)
	case service.Done:
		ui.Box(c.Key("check")).Size(size, size).Shrink(0).Radius(size / 2).Background(p.Success).Center().Children(func() {
			ui.Icon(c, icons.Check).FontSize(size * 0.78).TextColor(p.Background)
		})
	default:
		ui.Box(c.Key("ring")).Size(size, size).Shrink(0).Radius(size/2).Border(1.5, p.MutedForeground)
	}
}

// The Desktop icon SDK does not expose a group chat glyph. Use two speech
// bubbles for the global room, separate from the historical Bot's face.

// The built-in contact has a dedicated OneWorks red panda.
const defaultBotAvatar = "ow-sailry"

func renderAvatarAt(c *ui.Context, entry recipientRow, size float32) {
	renderAvatarMoving(c, entry, size, kit.BotStill)
}

// renderAvatarMoving is renderAvatarAt with a Bot's avatar in motion, for
// the large ones of a conversation's start and the inspector's summary.
func renderAvatarMoving(c *ui.Context, entry recipientRow, size float32, motion kit.BotMotion) {
	switch entry.Group {
	case "team":
		renderSquadPortrait(c, entry, size, motion)
	case "role":
		icon := entry.Icon
		if icon == "" {
			icon = kit.BotAvatarFor(entry.ID)
		}
		kit.BotAvatarMoving(c, icon, size, motion)
	case groupRecipientKind:
		kit.BauhausAvatar(c, "group:"+entry.ID, size)
	case botRecipientKind:
		kit.BotAvatarMoving(c, botAvatarValue(false, entry.ID, entry.Icon), size, motion)
	default:
		kit.BotAvatarMoving(c, botAvatarValue(true, "", entry.Icon), size, motion)
	}
}

func botAvatarValue(builtin bool, id, avatar string) string {
	if builtin {
		return defaultBotAvatar
	}
	if avatar != "" {
		return avatar
	}
	return kit.BotAvatarFor("bot:" + id)
}

// Members overlap inside the same leading square, each card on its own
// rounded square. Additional members get a
// readable count alongside it even at the sidebar's smallest avatar size.
func renderSquadPortrait(c *ui.Context, entry recipientRow, size float32, motion kit.BotMotion) {
	count := len(entry.MemberAvatars)
	if count == 0 {
		if entry.Icon != "" {
			kit.TeamAvatar(c, entry.ID, entry.Icon, size)
		} else {
			kit.BotAvatar(c, kit.BotAvatarFor(entry.ID), size)
		}
		return
	}
	if count == 1 {
		kit.BotAvatarMoving(c, entry.MemberAvatars[0], size, motion)
		return
	}
	memberSize := size * .66
	offset := size - memberSize
	positions := [3]ui.Point{{X: 0, Y: 0}, {X: offset, Y: offset}}
	if count > 2 {
		positions = [3]ui.Point{{X: offset / 2, Y: 0}, {X: 0, Y: offset}, {X: offset, Y: offset}}
	}
	ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
		ui.Box(c.Key("members")).Size(size, size).Shrink(0).Children(func() {
			for i, id := range entry.MemberAvatars[:min(count, 3)] {
				pos := positions[i]
				ui.Box(c.Key(i)).Absolute().Left(pos.X).Top(pos.Y).Size(memberSize, memberSize).Radius(kit.BotAvatarRadius(memberSize)).Clip().Background(theme.Of(c).Background).Children(func() { kit.BotAvatarMoving(c, id, memberSize, motion) })
			}
		})
		if count > 3 {
			ui.Text(c.Key("extra"), fmt.Sprintf("+%d", count-3)).FontSize(12).SingleLine().TextColor(theme.Of(c).Description())
		}
	})
}

// sailryBotAvatar is the built-in Bot's default picture, for the model as
// an owner where no Bot record is at hand.
func sailryBotAvatar(c *ui.Context, size float32) ui.Element {
	return kit.BotAvatar(c, defaultBotAvatar, size)
}
