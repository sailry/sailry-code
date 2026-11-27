package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The empty To do lane explains where assignments come from once the board loads.
func laneEmpty(c *ui.Context, s screen, status service.Status) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("empty")).FillWidth().Padding(m.section, m.item).Center().Children(func() {
		switch {
		case !s.CanWrite && !s.ReadOnly && len(s.Items) == 0:
			kit.Loader(c, m.mark+m.hair)
		case status == service.Todo:
			ui.Text(c, i18n.T(c, "assistant_assignments_empty")).FillWidth().FontSize(m.caption).TextColor(p.MutedForeground).TextAlign(ui.Center)
		default:
			ui.Text(c, i18n.T(c, "assistant_column_empty")).FontSize(m.caption).TextColor(p.Description())
		}
	})
}

// A card reads top to bottom as identity (number, project, people), the
// status action beside the title, the latest message, then time and the
// conversation action.
func boardCard(c *ui.Context, item service.Item, s screen, a screenActions, activity activityRow) {
	p, m := theme.Of(c), metricsOf(c)
	meta := s.CardMeta[item.ID]
	fill := cardFill(p)
	card := ui.Column(c.Key(item.ID)).FillWidth().MinWidth(0).Shrink(0).Gap(m.cardLine).Padding(m.cardInset).Radius(p.Radius).
		Background(fill).Border(1, p.Border).TextColor(p.SurfaceForeground)
	var open func()
	if a.Open != nil {
		open = func() { a.Open(item) }
		// The card catches clicks on the surrounding content. MyGo sends the
		// click only to the nearest target, so the separate buttons keep it.
		card.Cursor(ui.CursorPointer).OnClick(open)
		if card.Hovered() {
			card.Border(1, p.Ring.Alpha(0.5))
		}
	}
	selected := s.Task != nil && s.Task.item.ID == item.ID
	revealed := ui.Local(card, "assistant-item-reveal", func() bool { return false })
	if selected {
		card.Border(1, p.Ring)
		if !*revealed {
			*revealed = true
			card.ScrollIntoView()
		}
	} else {
		*revealed = false
	}
	card.Children(func() {
		if activity.ItemID != 0 {
			ink := p.Info
			if activity.Waiting {
				ink = p.Warning
			}
			ui.Row(c.Key("activity")).FillWidth().Padding(m.hair, m.item).Radius(p.Radius).Background(ink.Alpha(0.12)).Children(func() {
				ui.Text(c, activityStatus(c, activity.Kind)).FontSize(m.caption).TextColor(ink).SingleLine().Ellipsis("…")
			})
		}
		// People never shrink; a long project name gives way first.
		ui.Row(c.Key("meta")).FillWidth().MinHeight(m.cardAvatar + 2*m.avatarRing).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c, itemNumber(item.ID)).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			if s.Project == boardAllProjects {
				// Muted rather than Description: the light description ink is
				// too faint for a caption on the card.
				ui.Text(c, itemProjectName(c, s, item.Project)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			if len(meta.People) != 0 {
				ui.Box(c.Key("fill")).Grow(1)
				cardPeople(c.Key("people"), meta.People, fill)
			}
		})
		ui.Row(c.Key("headline")).FillWidth().Gap(m.tight).AlignItems(ui.Start).Children(func() {
			cardStatus(c, item, s.CanWrite, a.Move)
			// The top pad centers the first title line (about 1.4 em high) on
			// the fixed status target.
			// Only the title takes keyboard focus for card selection. The
			// status and conversation actions remain sibling controls.
			var title ui.Element
			if open != nil {
				title = ui.ButtonBase(c.Key("select")).Label(item.Title).Description(itemNumber(item.ID)).AccessSelected(selected).
					FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(open)
			} else {
				title = ui.Row(c.Key("select"))
			}
			title.Grow(1).Shrink(1).MinWidth(0).MinHeight(m.control).AlignItems(ui.Start).Justify(ui.Start).
				Padding((m.control-m.title*1.4)/2, 0, 0, 0).Radius(p.Radius).Children(func() {
				ui.Text(c, item.Title).Grow(1).Shrink(1).MinWidth(0).FontSize(m.title).FontWeight(600).
					TextColor(p.SurfaceForeground).MaxLines(2).Ellipsis("…")
			})
			if meta.UpdatedAt == 0 {
				cardConversationAction(c, item, s, a)
			}
		})
		if meta.Message != "" {
			ui.Text(c.Key("message"), meta.Message).FillWidth().MinWidth(0).FontSize(m.caption).TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
		}
		if meta.UpdatedAt != 0 {
			ui.Row(c.Key("foot")).FillWidth().Gap(m.tight).AlignItems(ui.Center).Children(func() {
				cardTimestamp(c.Key("updated"), meta.UpdatedAt)
				ui.Box(c.Key("fill")).Grow(1)
				cardConversationAction(c, item, s, a)
			})
		}
	})
}

// The status mark shows the current state at rest and the next action when
// hovered or keyboard-focused. Its native button retains the destination label.
func cardStatus(c *ui.Context, item service.Item, writable bool, move func(service.Item, service.Status)) {
	p, m := theme.Of(c), metricsOf(c)
	next, glyph := service.InProgress, icons.ChevronRight
	switch item.Status {
	case service.InProgress:
		next, glyph = service.Done, icons.Check
	case service.Done:
		next, glyph = service.Todo, icons.RotateCw
	}
	if !writable || move == nil {
		ui.Box(c.Key("status")).Size(m.control, m.control).MinWidth(m.control).MinHeight(m.control).
			Shrink(0).Center().Children(func() { statusMark(c, item.Status) })
		return
	}
	label := statusLabel(c, next)
	// MyGo draws the keyboard focus ring; only its color follows the theme,
	// so the target is not outlined twice.
	button := ui.ButtonBase(c.Key("move")).Label(label).Description(itemNumber(item.ID)+" "+item.Title).
		Size(m.control, m.control).MinWidth(m.control).MinHeight(m.control).FocusRingColor(p.Ring).
		Shrink(0).Radius(p.Radius).Center().Cursor(ui.CursorPointer).OnClick(func() { move(item, next) })
	active := button.Hovered() || button.FocusVisible()
	switch {
	case button.Pressed():
		button.Background(p.Active)
	case active:
		button.Background(p.Hover)
	}
	button.Children(func() {
		if active {
			ui.Icon(c, glyph).FontSize(m.mark).TextColor(p.Foreground)
		} else {
			statusMark(c, item.Status)
		}
	})
	kit.Tooltip(c, button, i18n.T(c, "assistant_move_to", "status", label))
}

func cardConversationAction(c *ui.Context, item service.Item, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	var action func(service.Item)
	var glyph *ui.SVG
	var label string
	switch {
	case s.AvailableLinks[item.ID]:
		action, glyph, label = a.Open, icons.Maximize, i18n.T(c, "assistant_task_conversation")
	case s.CanLink && item.Project == s.LinkProject && item.Assignment == (protocol.SessionID{}):
		action, glyph, label = a.Link, icons.Plus, i18n.T(c, "assistant_link")
	}
	if action != nil {
		button := ui.ButtonBase(c.Key("conversation")).Shrink(0).MinWidth(m.control).MinHeight(m.control).FocusRingColor(p.Ring).
			Description(itemNumber(item.ID) + " " + item.Title).OnClick(func() { action(item) })
		kit.IconLook(c, button, glyph, label, "", m.control, false)
		// Kit's ghost ink is full foreground; at rest the secondary action
		// stays below the title in the card's hierarchy.
		if !button.Hovered() && !button.FocusVisible() && !button.Pressed() {
			button.TextColor(p.MutedForeground)
		}
	}
}

func cardTimestamp(c *ui.Context, millis int64) {
	p, m := theme.Of(c), metricsOf(c)
	updated := time.UnixMilli(millis).Local()
	date := updated.Format(i18n.T(c, "assistant_card_date"))
	full := i18n.T(c, "assistant_card_updated", "time", updated.Format("2006-01-02 15:04:05 MST -07:00"))
	stamp := ui.Row(c).Role(ui.RoleGroup).Label(full).MinWidth(0).Shrink(1).Gap(m.tight).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icons.Clock).FontSize(m.caption).TextColor(p.Description()).Shrink(0)
		ui.Text(c, date).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
	})
	kit.Tooltip(c, stamp, full)
}

func cardPeople(c *ui.Context, people []recipientRow, fill ui.Color) {
	const maxVisible = 3
	p, m := theme.Of(c), metricsOf(c)
	tile := m.cardAvatar + 2*m.avatarRing
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
		for i, person := range people[:min(len(people), maxVisible)] {
			// A circular ring of the card's own fill separates the overlapping
			// round avatars.
			avatar := ui.Box(c.Key(person.Key)).Size(tile, tile).Shrink(0).Radius(tile / 2).Background(fill).Center().Role(ui.RoleImage).Label(person.Name)
			if i > 0 {
				avatar.Margin(0, 0, 0, -m.avatarOverlap)
			}
			avatar.Children(func() { renderAvatarAt(c, person, m.cardAvatar) })
			kit.Tooltip(c, avatar, person.Name)
		}
		if len(people) > maxVisible {
			more := ui.Text(c.Key("more"), fmt.Sprintf("+%d", len(people)-maxVisible)).PaddingX(m.tight).
				FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			var names []string
			for _, person := range people[maxVisible:] {
				names = append(names, person.Name)
			}
			kit.Tooltip(c, more, strings.Join(names, ", "))
		}
	})
}
