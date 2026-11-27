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

// renderBody draws the main content: notices, then the board or the mounted
// conversation with its work-item references.
func renderBody(c *ui.Context, s screen, a screenActions) {
	// Errors stay above the content so the board and conversation remain usable.
	if s.Error != "" {
		notice(c, "err", icons.CircleX, s.Error, true)
	}
	if s.ReadOnly && s.Board {
		notice(c, "ro", nil, i18n.T(c, "assistant_read_only"), false)
	}
	if s.Board {
		renderBoard(c, s, a)
		return
	}
	// The shared conversation component owns its welcome, history and composer.
	if s.Conversation.Render == nil {
		return
	}
	renderReferences(c, s.Linked, a.Locate)
	ui.Column(c.Key("conv")).Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() { s.Conversation.Render(c) })
}

// notice is a full-width line above the content; an error carries its icon
// and the danger color.
func notice(c *ui.Context, key string, icon *ui.SVG, text string, danger bool) {
	p, m := theme.Of(c), metricsOf(c)
	ink, tint := p.MutedForeground, p.Muted
	if danger {
		ink, tint = p.Danger, p.Danger.Alpha(0.10)
	}
	ui.Row(c.Key(key)).FillWidth().Gap(m.item).Padding(m.item, m.edge).Background(tint).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(m.mark).TextColor(ink).Shrink(0)
		}
		ui.Text(c, text).FontSize(m.caption).TextColor(ink).MaxLines(3).Shrink(1).MinWidth(0)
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
	p, m := theme.Of(c), metricsOf(c)
	size := m.mark
	switch status {
	case service.InProgress:
		ui.Icon(c, icons.Clock).FontSize(size).TextColor(p.Warning).Shrink(0)
	case service.InReview:
		ui.Icon(c, icons.Inbox).FontSize(size).TextColor(p.Info).Shrink(0)
	case service.Done:
		ui.Box(c.Key("check")).Size(size, size).Shrink(0).Radius(size / 2).Background(p.Success).Center().Children(func() {
			ui.Icon(c, icons.Check).FontSize(size * 0.8).TextColor(p.Background)
		})
	default:
		ui.Box(c.Key("ring")).Size(size, size).Shrink(0).Radius(size/2).Border(1.5, p.MutedForeground)
	}
}

var boardIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><rect x="4" y="5" width="16" height="14" rx="3"/><path d="M9.3 5v14m5.4-14v9"/></svg>`))

// The Desktop icon SDK does not expose a group chat glyph. Use two speech
// bubbles for the global room, separate from the historical Bot's face.
var sailryGroupChatIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 4h11a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2H8l-4 3v-3a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z"/><path d="M20 8a2 2 0 0 1 2 2v6a2 2 0 0 1-2 2v3l-4-3h-5"/></svg>`))

// Sailry Bot's avatar is an original two-layer vector: a solid head with an
// antenna and ears, and a small face drawn over it in the surface color so it
// reads as cut out. Two layers are needed because a MyGo icon has a single
// color.
var (
	sailryBotHead = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="3.4" r="1.7"/><rect x="11.25" y="4.4" width="1.5" height="3.2" rx=".75"/><rect x="4" y="7" width="16" height="13" rx="4.6"/><rect x="1.6" y="11.2" width="3" height="5" rx="1.3"/><rect x="19.4" y="11.2" width="3" height="5" rx="1.3"/></svg>`))
	sailryBotFace = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="9" cy="12.6" r="1.6" fill="currentColor"/><circle cx="15" cy="12.6" r="1.6" fill="currentColor"/><path d="M9.3 16.2q2.7 1.9 5.4 0" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>`))
)

// renderAvatarAt draws a team or role with Kit's shared avatar for its bare ID
// and saved avatar, as the rest of Desktop shows them. Sailry uses a room
// mark for group chat and its character for ordinary history.
func renderAvatarAt(c *ui.Context, entry recipientRow, size float32) {
	switch entry.Group {
	case "team":
		kit.TeamAvatar(c, entry.ID, entry.Icon, size)
	case "role":
		kit.RoleAvatar(c, entry.ID, entry.Icon, size)
	default:
		if entry.nameKey == sailryGroupChatNameKey {
			p := theme.Of(c)
			ui.Box(c.Key("av")).Size(size, size).Radius(size / 2).Background(p.Primary.Alpha(0.16)).Shrink(0).Center().Children(func() {
				ui.Icon(c, sailryGroupChatIcon).FontSize(size * 0.68).TextColor(p.Primary)
			})
			return
		}
		sailryBotAvatar(c, size)
	}
}

func sailryBotAvatar(c *ui.Context, size float32) {
	p := theme.Of(c)
	glyph := size * 0.78
	ui.Box(c.Key("av")).Size(size, size).Radius(size / 2).Background(p.Primary.Alpha(0.16)).Shrink(0).Center().
		Role(ui.RoleImage).Children(func() {
		ui.Box(c.Key("bot")).Size(glyph, glyph).Children(func() {
			ui.Icon(c, sailryBotHead).FontSize(glyph).TextColor(p.Primary)
			ui.Icon(c, sailryBotFace).FontSize(glyph).TextColor(p.Background).Absolute().Left(0).Top(0)
		})
	})
}
