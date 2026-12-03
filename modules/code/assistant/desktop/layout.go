package desktop

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/product"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

type errorToastKey struct{}
type errorToastState struct{ lastSeq uint64 }

// renderBody delivers pending toasts and draws the selected view.
func renderBody(c *ui.Context, s screen, content func(*ui.Context)) {
	flushTaskToasts(c, taskUIOf(c))
	if s.Error != "" {
		errState := ui.Local(c.Root(), errorToastKey{}, func() errorToastState { return errorToastState{} })
		if s.ErrorSeq == 0 || s.ErrorSeq != errState.lastSeq {
			errState.lastSeq = s.ErrorSeq
			kit.Toast(c, kit.Failed, s.Error)
		}
	}
	if content != nil {
		content(c)
	}
}

func itemNumber(id uint64) string { return fmt.Sprintf("#T-%d", id) }

// statusLabel returns a localized short label for a work-item status.
func statusLabel(c *ui.Context, status service.Status) string {
	switch status {
	case service.Todo:
		return i18n.T(c, "assistant_todo")
	case service.InProgress:
		return i18n.T(c, "assistant_in_progress")
	case service.InReview:
		return i18n.T(c, "assistant_in_review")
	case service.Failed:
		return i18n.T(c, "assistant_status_abnormal")
	case service.Done:
		return i18n.T(c, "assistant_done")
	case service.Cancelled:
		return i18n.T(c, "assistant_status_cancelled")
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

func renderAvatarAt(c *ui.Context, entry recipientRow, size float32) {
	renderAvatarMoving(c, entry, size, kit.BotStill)
}

// renderAvatarReplying is renderAvatarAt with, while the contact replies,
// Kit's spectrum replying ring around the avatar.
func renderAvatarReplying(c *ui.Context, entry recipientRow, size float32, replying bool) {
	if !replying {
		renderAvatarAt(c, entry, size)
		return
	}
	kit.ReplyingRing(c, size, func() {
		renderAvatarAt(c, entry, size)
	})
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

// Kit's inset Dialog pads its content 20 DIP inside a 1 DIP edge. These are
// Kit's DIPs, not multiples of the theme's spacing; the SDK does not export
// Kit's dialog header and footer.
const taskDialogInset = 21
