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
// A transparent dashed frame reads clearly as an empty drop zone rather than a card.
func laneEmpty(c *ui.Context, s screen, status service.Status) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("empty")).FillWidth().Padding(m.pane, m.cardInset).Radius(p.Radius).
		Border(1, cardDivider(p)).BorderStyle(ui.BorderDashed).Center().Children(func() {
		switch {
		case !s.CanWrite && !s.ReadOnly && len(s.Items) == 0:
			kit.Loader(c, m.mark+m.hair)
		case status == service.Todo:
			ui.Text(c, i18n.T(c, "assistant_assignments_empty")).FillWidth().FontSize(m.title).
				TextColor(p.Description()).TextAlign(ui.Center)
		default:
			ui.Text(c, i18n.T(c, "assistant_column_empty")).FontSize(m.title).TextColor(p.Description())
		}
	})
}

// Each card follows a calm three-zone layout: a tightly paired header (number,
// project, live work state and conversation shortcut over the title), optional
// waiting alert or preview, and a clean two-item footer (owner on the left,
// compact timestamp on the right). The whole card drags across lanes.
func boardCard(c *ui.Context, item service.Item, s screen, a screenActions, mover boardMover) {
	p, m := theme.Of(c), metricsOf(c)
	meta := s.CardMeta[item.ID]
	meta.WorkState = taskVisibleWorkState(meta.WorkState)
	fill := cardFill(c, false)
	card := ui.Column(c.Key(item.ID)).FillWidth().MinWidth(0).Shrink(0).Gap(m.item + m.hair).Padding(m.cardInset).Radius(p.Radius).
		Background(fill).TextColor(p.SurfaceForeground)
	var open func()
	hovered := false
	if a.Open != nil {
		open = func() { a.Open(item) }
		// The card catches clicks on the surrounding content. MyGo sends the
		// click only to the nearest target, so the separate buttons keep it;
		// a press that moves into a drag clicks neither.
		card.Cursor(ui.CursorPointer).OnClick(open)
		hovered = card.Hovered()
		if hovered {
			fill = cardFill(c, true)
			card.Background(fill)
		}
	}
	mover.source(c, card, item)
	attachCardContextMenu(c, card, item, s, a, mover)
	selected := s.Task != nil && s.Task.item.ID == item.ID
	revealed := ui.Local(card, "assistant-item-reveal", func() bool { return false })
	if selected {
		if !*revealed {
			*revealed = true
			card.ScrollIntoView()
		}
	} else {
		*revealed = false
	}
	card.Border(1, cardBorder(p, selected))
	card.Children(func() {
		// Header group: eyebrow hugs the title tightly so identity and title
		// read as one cohesive unit rather than detached bands.
		ui.Column(c.Key("head")).FillWidth().MinWidth(0).Gap(kit.TitleGap).Children(func() {
			ui.Row(c.Key("eyebrow")).FillWidth().Gap(m.tight + m.hair).AlignItems(ui.Center).Children(func() {
				statusMarkAt(c, item.Status, m.mark)
				ui.Text(c, itemNumber(item.ID)).Font("monospace").FontSize(m.title).
					TextColor(p.MutedForeground).SingleLine().Shrink(0)
				ui.Box(c.Key("fill")).Grow(1)
				if meta.WorkState != cardWorkNone {
					renderCardWorkState(c.Key("activity"), meta.WorkState)
				}
				cardConversationAction(c, item, s, a)
			})
			// Title remains the keyboard target for selecting the card and keeps
			// a steady single-line height across lane resizes.
			ui.Row(c.Key("headline")).FillWidth().AlignItems(ui.Start).Children(func() {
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
				title.Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Start).Justify(ui.Start).
					Radius(p.Radius - 2).Children(func() {
					ui.Text(c, item.Title).Grow(1).Shrink(1).MinWidth(0).FontSize(m.title).LineHeight(1.42).
						TextColor(p.Foreground).MaxLines(2).Ellipsis("…")
				})
			})
		})
		// The Node's question outranks every other preview: it is what the
		// task waits for. A late delivery on a manually-Done card also surfaces
		// a clear warning cue so it is never mistaken for an accepted Done card.
		if item.NeedsInput != "" {
			cardNeedsInput(c.Key("needs-input"), item.NeedsInput)
		} else if item.Status == service.Done && item.PendingDelivery != "" {
			summary := i18n.T(c, "assistant_task_late_delivery")
			if text := strings.Join(strings.Fields(item.PendingDelivery), " "); text != "" {
				summary += i18n.T(c, "assistant_colon") + text
			}
			cardNeedsInput(c.Key("late-delivery"), summary)
		} else if preview := cardPreview(item, meta); preview != "" {
			ui.Text(c.Key("message"), preview).FillWidth().MinWidth(0).FontSize(m.title).LineHeight(1.45).
				TextColor(p.MutedForeground).MaxLines(2).Ellipsis("…")
		}
		// Compact Linear/Multica-style metadata tags: project pill and
		// acceptance-criteria indicator when present on the task.
		cardMetadataChips(c, item, s)
		// Footer under a thin dashed rule: overlapping owner + executor avatar stack on the left,
		// compact timestamp on the right.
		ui.Row(c.Key("foot")).FillWidth().MinHeight(m.cardAvatar+2*m.avatarRing).Padding(m.item, 0, 0, 0).
			BorderWidth(1, 0, 0, 0).BorderColor(cardDivider(p)).BorderStyle(ui.BorderDashed).Gap(m.item).AlignItems(ui.Center).Children(func() {
			cardOwner(c.Key("owner"), item, s, meta, cardRing(p, fill))
			ui.Box(c.Key("fill")).Grow(1)
			if meta.UpdatedAt != 0 {
				cardTimestamp(c.Key("updated"), meta.UpdatedAt)
			}
		})
	})
}

func cardMetadataChips(c *ui.Context, item service.Item, s screen) {
	m := metricsOf(c)
	showProject := s.Project == boardAllProjects && item.Project != (protocol.ProjectID{})
	showCriteria := strings.TrimSpace(item.AcceptanceCriteria) != ""
	extCount := item.ExternalRefs.Len()
	if !showProject && !showCriteria && extCount == 0 {
		return
	}
	chip := func(key string) ui.Element { return ui.Box(c.Key(key)).Shrink(1).MinWidth(0) }
	ui.Row(c.Key("tags")).FillWidth().Wrap().Gap(m.tight + m.hair).AlignItems(ui.Center).Children(func() {
		if showProject {
			project := itemProject(c, s, item.Project)
			chip("project").Children(func() {
				kit.ProjectBadge(c, project.Appearance.Icon, project.Appearance.Color, project.Name)
			})
		}
		if showCriteria {
			chip("criteria").Children(func() {
				kit.IconBadge(c, icons.Check, i18n.T(c, "assistant_task_acceptance"), kit.Neutral)
			})
		}
		const maxExtChips = 2
		shown := min(extCount, maxExtChips)
		for i := 0; i < shown; i++ {
			ref := item.ExternalRefs.At(i)
			chip(fmt.Sprintf("ext-%d", i)).Children(func() {
				kit.IconBadge(c, externalRefIcon(ref), externalRefChipLabel(ref), externalRefTone(ref))
			})
		}
		if extCount > maxExtChips {
			ui.Box(c.Key("ext-more")).Shrink(0).Children(func() {
				kit.Badge(c, fmt.Sprintf("+%d", extCount-maxExtChips), kit.Neutral)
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
	if item.Status == service.Done && item.PendingDelivery != "" {
		parts = append(parts, i18n.T(c, "assistant_task_late_delivery"))
	}
	if meta.WorkState != cardWorkNone {
		parts = append(parts, cardWorkStateLabel(c, meta.WorkState))
	}
	if movable {
		parts = append(parts, i18n.T(c, "assistant_move_hint"))
	}
	return strings.Join(parts, ". ")
}

// cardPreview is the line under the title: the delivery once the task is handed
// in, then the reported progress, then the brief, and only then the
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

// cardOwner renders the owner's avatar stacked with any distinct executing
// role/participants using a cutout ring in the card's fill, followed by the
// owner name so every card carries immediate visual identity.
func cardOwner(c *ui.Context, item service.Item, s screen, meta cardMeta, fill ui.Color) {
	p, m := theme.Of(c), metricsOf(c)
	var extra []string
	seen := map[string]bool{}
	if item.Owner != "" {
		seen[item.Owner] = true
	}
	if item.WorkExecutor != "" && !seen[item.WorkExecutor] {
		seen[item.WorkExecutor] = true
		extra = append(extra, item.WorkExecutor)
	}
	for _, person := range meta.People {
		if person.Key != "" && !seen[person.Key] && (person.Group == "team" || person.Group == "role") {
			seen[person.Key] = true
			extra = append(extra, person.Key)
		}
	}
	name := taskOwnerName(c, s, item.Owner)
	tip := i18n.T(c, "assistant_task_owner") + ": " + name
	var execNames []string
	if len(extra) > 0 {
		execNames = make([]string, len(extra))
		for i, k := range extra {
			execNames[i] = taskOwnerName(c, s, k)
		}
		tip += ", " + i18n.T(c, "assistant_task_executor") + ": " + strings.Join(execNames, ", ")
	}
	tile := m.cardAvatar + 2*m.avatarRing
	overlap := m.cardAvatar * 0.34
	owner := ui.Row(c).Role(ui.RoleGroup).Label(tip).Shrink(1).MinWidth(0).Gap(m.tight + m.hair).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("avatars")).Shrink(0).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("primary")).Size(tile, tile).Shrink(0).Radius(tile / 2).Background(fill).Center().Children(func() {
				renderOwnerAvatarAt(c, s, item.Owner, m.cardAvatar)
			})
			const maxExtra = 2
			for _, key := range extra[:min(len(extra), maxExtra)] {
				ui.Box(c.Key("exec-"+key)).Size(tile, tile).Shrink(0).Radius(tile/2).Background(fill).Center().
					Margin(0, 0, 0, -overlap).Children(func() {
					renderOwnerAvatarAt(c, s, key, m.cardAvatar)
				})
			}
			if len(extra) > maxExtra {
				ui.Text(c.Key("more"), fmt.Sprintf("+%d", len(extra)-maxExtra)).PaddingX(m.tight).
					FontSize(m.title).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			}
		})
		if len(execNames) > 0 {
			peopleTags := append([]string{name}, execNames...)
			kit.Tags(c.Key("people-tags"), peopleTags...).Wrap()
		} else {
			ink := p.MutedForeground
			if item.Owner != "" {
				ink = p.SurfaceForeground
			}
			ui.Text(c, name).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
	})
	kit.Tooltip(c, owner, tip)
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

// cardNeedsInput is the Node's open question on the card: a soft warning
// tint and dot without an outline, so it does not nest a frame inside the
// card's own border.
func cardNeedsInput(c *ui.Context, question string) {
	p, m := theme.Of(c), metricsOf(c)
	dot := m.dot * 0.75
	ui.Row(c).FillWidth().MinWidth(0).Gap(m.item).Padding(m.tight+m.hair, m.item+m.hair).Radius(p.Radius - 2).
		Background(p.Muted).AlignItems(ui.Start).Children(func() {
		ui.Box(c.Key("dot")).Size(dot, dot).Margin((m.title*1.42-dot)/2, 0, 0, 0).Radius(dot / 2).Background(p.Warning).Shrink(0)
		ui.Text(c.Key("question"), question).FontSize(m.title).LineHeight(1.42).TextColor(p.Foreground).MaxLines(2).Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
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
		button := kit.IconButton(c.Key("conversation"), glyph, label, m.control, false).Shrink(0).FocusRingColor(p.Ring).
			Description(itemNumber(item.ID) + " " + item.Title).OnClick(func() { action(item) })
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
	date := taskStamp(c, millis, time.Now().UnixMilli())
	full := i18n.T(c, "assistant_card_updated", "time", updated.Format("2006-01-02 15:04:05 MST -07:00"))
	stamp := ui.Text(c, date).Role(ui.RoleGroup).Label(full).FontSize(m.title).TextColor(p.Description()).
		SingleLine().Shrink(0)
	kit.Tooltip(c, stamp, full)
}
