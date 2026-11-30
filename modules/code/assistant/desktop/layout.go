package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/product"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type errorToastKey struct{}
type errorToastState struct{ lastSeq uint64 }

// renderBody draws the main content: notices, then either the custom view
// (active Bot/group chat) or the work board.
func renderBody(c *ui.Context, s screen, a screenActions, content func(*ui.Context)) {
	flushTaskToasts(c, taskUIOf(c))
	if s.Error != "" {
		errState := ui.Local(c.Root(), errorToastKey{}, func() errorToastState { return errorToastState{} })
		if s.ErrorSeq == 0 || s.ErrorSeq != errState.lastSeq {
			errState.lastSeq = s.ErrorSeq
			kit.Toast(c, kit.Failed, s.Error)
		}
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

// itemProject looks up a card's project in the selected host's inventory.
func itemProject(c *ui.Context, s screen, id protocol.ProjectID) projectRow {
	if id != (protocol.ProjectID{}) {
		key := id.String()
		for _, p := range s.Projects {
			if p.Key == key && p.Name != "" {
				return p
			}
		}
	}
	return projectRow{Name: i18n.T(c, "assistant_no_project")}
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
	case service.Cancelled:
		return i18n.T(c, "assistant_status_cancelled")
	}
	return string(status)
}

// statusPill is a status's label on the tint of its statusDot color, so
// each workflow state reads apart at a glance.
func statusPill(c *ui.Context, status service.Status) ui.Element {
	p := theme.Of(c)
	var tone ui.Color
	switch status {
	case service.InProgress:
		tone = p.Warning
	case service.InReview:
		tone = p.Info
	case service.Done:
		tone = p.Success
	}
	return inspectorPill(c, "status", statusLabel(c, status), tone)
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
		return product.SailryPortrait
	}
	if avatar != "" {
		return avatar
	}
	return kit.BotAvatarFor("bot:" + id)
}

// renderSquadPortrait is the shared squad avatar (kit.SquadAvatar), with
// a readable count of members past the first three even at the sidebar's
// smallest avatar size.
func renderSquadPortrait(c *ui.Context, entry recipientRow, size float32, _ kit.BotMotion) {
	count := len(entry.MemberAvatars)
	if count <= 3 {
		kit.SquadAvatar(c, entry.ID, entry.MemberAvatars, size)
		return
	}
	ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
		kit.SquadAvatar(c.Key("members"), entry.ID, entry.MemberAvatars, size)
		ui.Text(c.Key("extra"), fmt.Sprintf("+%d", count-3)).FontSize(metricsOf(c).caption).SingleLine().TextColor(theme.Of(c).Description())
	})
}

// sailryBotAvatar is the built-in Bot's default picture, for the model as
// an owner where no Bot record is at hand.
func sailryBotAvatar(c *ui.Context, size float32) ui.Element {
	return kit.BotAvatar(c, product.SailryPortrait, size)
}

// Kit's inset Dialog pads its content 20 DIP inside a 1 DIP edge, and its
// close button is 28 DIP square, 12 from the top and the right. These are
// Kit's DIPs, not multiples of the theme's spacing; the SDK does not export
// Kit's dialog header and footer.
const taskDialogInset, taskDialogClear = 21, 32
