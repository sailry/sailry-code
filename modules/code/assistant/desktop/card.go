package desktop

import (
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// boardComposer adds a To do item at the top of its lane. The draft lives in
// the controller so a failed create keeps it; the controller clears it only
// after a successful save.
func boardComposer(c *ui.Context, s screen, a screenActions) {
	if s.ItemDraft == nil {
		return
	}
	draft := s.ItemDraft
	submit := func() {
		if s.CanWrite && strings.TrimSpace(*draft) != "" && a.Create != nil {
			a.Create(*draft)
		}
	}
	ui.Row(c.Key("new")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		label := i18n.T(c, "assistant_new_item")
		ui.TextInput(c.Key("title"), draft).Label(label).Placeholder(label).Grow(1).MinWidth(0).OnSubmit(submit)
		disabled := !s.CanWrite || strings.TrimSpace(*draft) == ""
		kit.PrimaryBusy(c.Key("add"), i18n.T(c, "assistant_add"), disabled, !s.CanWrite && !s.ReadOnly).OnClick(submit)
	})
}

// laneEmpty fills an empty lane: a loader while a read runs on an empty
// board, a hint on a writable To do lane, otherwise a short note.
func laneEmpty(c *ui.Context, s screen, status service.Status) {
	p := theme.Of(c)
	ui.Column(c.Key("empty")).FillWidth().Padding(28, 8).Gap(6).Center().Children(func() {
		switch {
		case !s.CanWrite && !s.ReadOnly && len(s.Items) == 0:
			kit.Loader(c, 16)
		case status == service.Todo && s.CanWrite:
			ui.Text(c, i18n.T(c, "assistant_todo_hint")).FontSize(12).TextColor(p.MutedForeground)
		default:
			ui.Text(c, i18n.T(c, "assistant_column_empty")).FontSize(12).TextColor(p.Description())
		}
	})
}

// boardCard is a work item on its lane: number and, on the all-projects
// board, project above the title, with the workflow and conversation actions
// at the top right. A located card carries the focus ring color.
func boardCard(c *ui.Context, item service.Item, s screen, a screenActions) {
	p := theme.Of(c)
	card := ui.Column(c.Key(item.ID)).FillWidth().Gap(6).Padding(10, 12).Radius(p.Radius).
		Background(p.Surface).Border(1, p.Border).TextColor(p.SurfaceForeground)
	revealed := ui.Local(card, "assistant-item-reveal", func() bool { return false })
	if item.ID == s.Located {
		card.Border(1, p.Ring)
		if !*revealed {
			*revealed = true
			card.ScrollIntoView()
		}
	} else {
		*revealed = false
	}
	card.Children(func() {
		ui.Row(c.Key("meta")).FillWidth().Gap(6).MinHeight(28).AlignItems(ui.Center).Children(func() {
			ui.Text(c, itemNumber(item.ID)).FontSize(12).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			if s.Project == boardAllProjects {
				ui.Text(c, itemProjectName(c, s, item.Project)).FontSize(12).TextColor(p.Description()).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			}
			ui.Box(c.Key("fill")).Grow(1)
			cardActions(c, item, s, a)
		})
		ui.Text(c, item.Title).FontSize(13).FontWeight(500).TextColor(p.SurfaceForeground).MaxLines(3)
	})
}

// cardActions advance or reopen the item independently of any run, then open
// its conversation or link it to the current one. Linking binds the current
// conversation, so the overview offers it only on that project's cards.
func cardActions(c *ui.Context, item service.Item, s screen, a screenActions) {
	move := func(status service.Status) func() {
		return func() {
			if a.Move != nil {
				a.Move(item, status)
			}
		}
	}
	if s.CanWrite {
		switch item.Status {
		case service.Todo:
			kit.Action(c.Key("start"), icons.ChevronRight, i18n.T(c, "assistant_in_progress"), false).OnClick(move(service.InProgress))
		case service.InProgress:
			kit.Action(c.Key("done"), icons.Check, i18n.T(c, "assistant_done"), false).OnClick(move(service.Done))
		case service.Done:
			kit.Action(c.Key("reopen"), icons.RotateCw, i18n.T(c, "assistant_todo"), false).OnClick(move(service.Todo))
		}
	}
	if s.AvailableLinks[item.ID] {
		kit.Action(c.Key("open"), icons.Maximize, i18n.T(c, "assistant_open"), false).OnClick(func() {
			if a.Open != nil {
				a.Open(item)
			}
		})
	} else if s.CanLink && item.Project == s.LinkProject {
		kit.Action(c.Key("link"), icons.Plus, i18n.T(c, "assistant_link"), false).OnClick(func() {
			if a.Link != nil {
				a.Link(item)
			}
		})
	}
}
