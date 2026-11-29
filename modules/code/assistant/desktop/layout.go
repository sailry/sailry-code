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

// defaultBotAvatar is the built-in Bot's avatar until it picks one: the
// blue Droid, closest to the robot it has always shown.
const defaultBotAvatar = "bot-droid-blue"

// renderAvatarAt draws a team or role with Kit's shared avatar for its bare ID
// and saved avatar, as the rest of Desktop shows them; a group chat the
// Bauhaus mark its ID seeds, as the navigation shows it; a Bot its bot
// avatar.
func renderAvatarAt(c *ui.Context, entry recipientRow, size float32) {
	renderAvatarMoving(c, entry, size, kit.BotStill)
}

// renderAvatarMoving is renderAvatarAt with a Bot's avatar in motion, for
// the large ones of a conversation's start and the inspector's summary.
func renderAvatarMoving(c *ui.Context, entry recipientRow, size float32, motion kit.BotMotion) {
	switch entry.Group {
	case "team":
		kit.TeamAvatar(c, entry.ID, entry.Icon, size)
	case "role":
		kit.RoleAvatar(c, entry.ID, entry.Icon, size)
	case groupRecipientKind:
		kit.BauhausAvatar(c, "group:"+entry.ID, size)
	case botRecipientKind:
		kit.BotAvatarMoving(c, botAvatarValue(false, entry.ID, entry.Icon), size, motion)
	default:
		kit.BotAvatarMoving(c, botAvatarValue(true, "", entry.Icon), size, motion)
	}
}

// botAvatarValue is the bot avatar a Bot shows: the one it chose; for an
// avatar saved before bot avatars, the one that avatar seeds; else the
// built-in Bot's Droid or the one an owner Bot's ID seeds.
func botAvatarValue(builtin bool, id, avatar string) string {
	if _, _, ok := kit.ParseBotAvatar(avatar); ok {
		return avatar
	}
	switch {
	case avatar != "":
		return kit.BotAvatarFor(avatar)
	case builtin:
		return defaultBotAvatar
	}
	return kit.BotAvatarFor("bot:" + id)
}

// sailryBotAvatar is the built-in Bot's default picture, for the model as
// an owner where no Bot record is at hand.
func sailryBotAvatar(c *ui.Context, size float32) ui.Element {
	return kit.BotAvatar(c, defaultBotAvatar, size)
}
