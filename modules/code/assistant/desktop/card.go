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

// The title leads the card; identity, people, run state and time follow as
// captions. The lane is the card's stage, so the card shows no stage control;
// the whole card drags to another lane (boardMover).
func boardCard(c *ui.Context, item service.Item, s screen, a screenActions, mover boardMover) {
	p, m := theme.Of(c), metricsOf(c)
	meta := s.CardMeta[item.ID]
	meta.WorkState = taskVisibleWorkState(meta.WorkState)
	fill := cardFill(p)
	card := ui.Column(c.Key(item.ID)).FillWidth().MinWidth(0).Shrink(0).Gap(m.cardLine).Padding(m.cardInset).Radius(p.Radius).
		Background(fill).Border(1, p.Border).TextColor(p.SurfaceForeground)
	var open func()
	if a.Open != nil {
		open = func() { a.Open(item) }
		// The card catches clicks on the surrounding content. MyGo sends the
		// click only to the nearest target, so the separate buttons keep it;
		// a press that moves into a drag clicks neither.
		card.Cursor(ui.CursorPointer).OnClick(open)
		if card.Hovered() {
			card.Border(1, p.Ring.Alpha(0.5))
		}
	}
	mover.source(c, card, item)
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
		ui.Row(c.Key("headline")).FillWidth().Gap(m.tight).AlignItems(ui.Start).Children(func() {
			// Center the first title line on the conversation target. The title
			// remains the keyboard target for selecting the card.
			var title ui.Element
			if open != nil {
				title = ui.ButtonBase(c.Key("select")).Label(item.Title).Description(cardDescription(c, item, meta, mover.enabled())).AccessSelected(selected).
					FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(open)
				if tasks := taskUIOf(c); mover.focus(item) || tasks.refocus == item.ID {
					tasks.refocus = 0
					title.Focus()
				}
			} else {
				title = ui.Row(c.Key("select"))
			}
			title.Grow(1).Shrink(1).MinWidth(0).MinHeight(m.control).AlignItems(ui.Start).Justify(ui.Start).
				Padding((m.control-m.title*1.4)/2, 0, 0, 0).Radius(p.Radius).Children(func() {
				ui.Text(c, item.Title).Grow(1).Shrink(1).MinWidth(0).FontSize(m.title).FontWeight(600).
					TextColor(p.SurfaceForeground).MaxLines(2).Ellipsis("…")
			})
			cardConversationAction(c, item, s, a)
		})
		// The Node's question outranks every other preview: it is what the
		// task waits for.
		if item.NeedsInput != "" {
			cardNeedsInput(c.Key("needs-input"), item.NeedsInput)
		} else if preview := cardPreview(item, meta); preview != "" {
			ui.Text(c.Key("message"), preview).FillWidth().MinWidth(0).FontSize(m.caption).TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
		}
		// Avatars never shrink; the project and then the owner's name give way.
		ui.Row(c.Key("meta")).FillWidth().MinHeight(m.cardAvatar + 2*m.avatarRing).Gap(m.item).AlignItems(ui.Center).Children(func() {
			ui.Text(c, itemNumber(item.ID)).FontSize(m.caption).FontWeight(500).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			if s.Project == boardAllProjects {
				// Muted rather than Description: the light description ink is
				// too faint for a caption on the card.
				ui.Text(c, itemProjectName(c, s, item.Project)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(2).MinWidth(0)
			}
			ui.Box(c.Key("fill")).Grow(1)
			cardOwner(c.Key("owner"), item, s, meta, fill)
		})
		if meta.WorkState != cardWorkNone || meta.UpdatedAt != 0 {
			ui.Row(c.Key("foot")).FillWidth().Gap(m.item).AlignItems(ui.Center).Children(func() {
				renderCardWorkState(c.Key("activity"), meta.WorkState)
				ui.Box(c.Key("fill")).Grow(1)
				if meta.UpdatedAt != 0 {
					cardTimestamp(c.Key("updated"), meta.UpdatedAt)
				}
			})
		}
	})
}

// cardDescription tells assistive technology what the lane shows by place:
// the number, the stage, the task conversation's state when the card has
// one, and how to move the card without a pointer.
func cardDescription(c *ui.Context, item service.Item, meta cardMeta, movable bool) string {
	parts := []string{itemNumber(item.ID), i18n.T(c, "assistant_current_stage", "stage", statusLabel(c, item.Status))}
	if item.NeedsInput != "" {
		parts = append(parts, i18n.T(c, "assistant_activity_input")+": "+item.NeedsInput)
	}
	if meta.WorkState != cardWorkNone {
		parts = append(parts, cardWorkStateLabel(c, meta.WorkState))
	}
	if movable {
		parts = append(parts, i18n.T(c, "assistant_move_hint"))
	}
	return strings.Join(parts, ". ")
}

// cardPreview is the line under the title: the delivery once the task is
// handed in, then the reported progress, then the brief, and only then the
// conversation's latest message.
func cardPreview(item service.Item, meta cardMeta) string {
	if item.Status == service.InReview || item.Status == service.Done {
		if text := strings.Join(strings.Fields(item.Delivery), " "); text != "" {
			return text
		}
	}
	for _, text := range []string{item.Progress, item.Description, meta.Message} {
		if text = strings.Join(strings.Fields(text), " "); text != "" {
			return text
		}
	}
	return ""
}

// cardOwner always names the task's owner. Executors the conversation
// shows, other than the owner, follow as avatars; the discussion the task
// came from never stands in for the owner.
func cardOwner(c *ui.Context, item service.Item, s screen, meta cardMeta, fill ui.Color) {
	p, m := theme.Of(c), metricsOf(c)
	var executors []recipientRow
	for _, person := range meta.People {
		if person.Key != item.Owner && (person.Group == "team" || person.Group == "role") {
			executors = append(executors, person)
		}
	}
	name := taskOwnerName(c, s, item.Owner)
	ui.Row(c).Shrink(1).MinWidth(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		owner := ui.Row(c.Key("owner")).Role(ui.RoleGroup).Label(i18n.T(c, "assistant_task_owner") + ": " + name).
			Shrink(1).MinWidth(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
			if row, ok := taskOwnerAvatar(s, item.Owner); ok {
				renderAvatarAt(c, row, m.cardAvatar)
			}
			ink := p.MutedForeground
			if item.Owner != "" {
				ink = p.SurfaceForeground
			}
			ui.Text(c, name).FontSize(m.caption).FontWeight(500).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
		kit.Tooltip(c, owner, i18n.T(c, "assistant_task_owner")+": "+name)
		if len(executors) != 0 {
			names := make([]string, len(executors))
			for i, r := range executors {
				names[i] = r.displayName(c)
			}
			label := i18n.T(c, "assistant_task_executor") + ": " + strings.Join(names, ", ")
			ui.Row(c.Key("executors")).Role(ui.RoleGroup).Label(label).Shrink(0).Gap(m.tight).AlignItems(ui.Center).Children(func() {
				// A thin rule separates who runs the work from who owns it.
				ui.Box(c.Key("rule")).Size(1, m.cardAvatar*0.7).Background(p.Separator()).Shrink(0)
				cardPeople(c.Key("people"), executors, fill)
			})
		}
	})
}

// taskOwnerAvatar resolves a team or role owner for its avatar, keeping the
// stored key's face when the configuration is gone.
func taskOwnerAvatar(s screen, owner string) (recipientRow, bool) {
	if row, ok := taskOwnerRow(s, owner); ok {
		return row, row.Group == "team" || row.Group == "role"
	}
	group, id, ok := strings.Cut(owner, ":")
	if !ok || group != "team" && group != "role" {
		return recipientRow{}, false
	}
	return recipientRow{Key: owner, ID: id, Group: group, Name: id}, true
}

// cardNeedsInput is the Node's open question on the card, marked with the
// waiting dot the navigation uses.
func cardNeedsInput(c *ui.Context, question string) {
	p, m := theme.Of(c), metricsOf(c)
	dot := m.dot * 0.75
	ui.Row(c).FillWidth().MinWidth(0).Gap(m.tight).Padding(m.tight, m.item).Radius(p.Radius).Background(p.Warning.Alpha(0.12)).
		AlignItems(ui.Start).Children(func() {
		ui.Box(c.Key("dot")).Size(dot, dot).Margin((m.caption*1.4-dot)/2, 0, 0, 0).Radius(dot / 2).Background(p.Warning).Shrink(0)
		ui.Text(c.Key("question"), question).FontSize(m.caption).TextColor(p.Foreground).MaxLines(3).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
	})
}

func cardConversationAction(c *ui.Context, item service.Item, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	var action func(service.Item)
	var glyph *ui.SVG
	var label string
	switch {
	case s.AvailableLinks[item.ID]:
		// Opens the task with its conversation expanded below the details;
		// a click on the card opens the details alone.
		action, glyph, label = func(item service.Item) { openTaskConversation(c, item, a.Open) }, icons.Maximize, i18n.T(c, "assistant_task_open_conversation")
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
