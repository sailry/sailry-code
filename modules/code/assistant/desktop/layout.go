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
	ui.Column(c.Key("conv")).Fill().MinWidth(0).MinHeight(0).Children(func() { s.Conversation.Render(c) })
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
	case service.Done:
		ui.Box(c.Key("check")).Size(size, size).Shrink(0).Radius(size / 2).Background(p.Success).Center().Children(func() {
			ui.Icon(c, icons.Check).FontSize(size * 0.8).TextColor(p.Background)
		})
	default:
		ui.Box(c.Key("ring")).Size(size, size).Shrink(0).Radius(size/2).Border(1.5, p.MutedForeground)
	}
}

var boardIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"><rect x="4" y="5" width="16" height="14" rx="3"/><path d="M9.3 5v14m5.4-14v9"/></svg>`))

// renderAvatarAt draws a team or role with Kit's shared avatar for its bare ID
// and saved avatar, as the rest of Desktop shows them. Sailry keeps its own mark.
func renderAvatarAt(c *ui.Context, entry recipientRow, size float32) {
	switch entry.Group {
	case "team":
		kit.TeamAvatar(c, entry.ID, entry.Icon, size)
	case "role":
		kit.RoleAvatar(c, entry.ID, entry.Icon, size)
	default:
		p := theme.Of(c)
		ui.Box(c.Key("av")).Size(size, size).Radius(size/2).Background(p.Muted).Border(1, p.Border).Shrink(0).Center().Children(func() {
			ui.Icon(c, assistantIcon).FontSize(size / 2).TextColor(p.Foreground)
		})
	}
}
