package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The title stays on one line. The board's project filter sits in the
// header's trailing slot (renderHeader), as page controls do.
func renderTitle(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("title")).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if s.Board {
			ui.Text(c, i18n.T(c, "assistant_board")).FontSize(m.title).TextColor(p.Foreground).SingleLine().Shrink(0)
			return
		}
		ui.Text(c, s.Identity.displayName(c)).FontSize(m.title).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if s.Identity.Waiting {
			dot := ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			kit.Tooltip(c, dot, i18n.T(c, "assistant_waiting_badge"))
		}
	})
}

// renderHeader fills the header's trailing slot with the board's controls.
func renderHeader(c *ui.Context, s screen, a screenActions) {
	ui.Row(c.Key("board-header")).Shrink(0).Gap(metricsOf(c).item).AlignItems(ui.Center).Children(func() {
		renderProjectPicker(c, s, a)
		renderNewTaskButton(c, s, a, s)
	})
}

// renderNewTaskButton opens the New task dialog over a board, for the
// board's project (from) when it has one. Focus comes back to it when the
// dialog closes.
func renderNewTaskButton(c *ui.Context, s screen, a screenActions, from screen) {
	if a.CreateTask == nil {
		return
	}
	state := taskUIOf(c)
	label := i18n.T(c, "assistant_task_new")
	b := kit.IconButtonHint(c.Key("task-new"), icons.Plus, label, i18n.T(c, "assistant_task_new_hint"), metricsOf(c).control, false).
		Disabled(!s.CanWrite).OnClick(func() { state.create.start(from) })
	if state.create.refocus {
		state.create.refocus = false
		b.Focus()
	}
}

// renderProjectPicker filters board cards from the header's trailing slot.
// Without a project there is nothing to filter.
func renderProjectPicker(c *ui.Context, s screen, a screenActions) {
	if len(s.Projects) < 2 {
		return
	}
	headerProjectPicker(c, "assistant-board-project", s.Projects, s.Project, func(key string) {
		if a.SelectProject != nil {
			a.SelectProject(key)
		}
	})
}

// headerProjectPicker is a page's project filter in the Shell header's
// trailing slot: a quiet ghost menu button showing the chosen project, its
// menu opening toward the page and marking the chosen option by its fill.
// rows lead with boardAllProjects; selected is the chosen key.
func headerProjectPicker(c *ui.Context, id string, rows []projectRow, selected string, pick func(string)) {
	p, m := theme.Of(c), metricsOf(c)
	label := func(row projectRow) string {
		switch {
		case row.Key == boardAllProjects:
			return i18n.T(c, "assistant_all_projects")
		case row.Name == "":
			return i18n.T(c, "assistant_no_project")
		}
		return row.Name
	}
	shown := i18n.T(c, "assistant_all_projects")
	for _, row := range rows {
		if row.Key == selected {
			shown = label(row)
		}
	}
	kit.MenuButton(c.Key(id), id, func(b ui.Element) {
		open := kit.MenuOpen(c, id)
		kit.GhostLook(c, b.Label(i18n.T(c, "assistant_project")), open).MinWidth(0).Shrink(1).MaxWidth(c.Theme().Space(60)).
			MinHeight(m.control).PaddingX(m.item).Gap(m.tight).AlignItems(ui.Center).FocusRingColor(p.Ring)
		ink := p.MutedForeground
		if open || b.Hovered() || b.FocusVisible() {
			ink = p.Foreground
		}
		b.Children(func() {
			ui.Icon(c, icons.Folder).FontSize(m.mark).TextColor(ink).Shrink(0)
			ui.Text(c, shown).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).FontSize(m.caption).TextColor(ink).Shrink(0)
		})
	}, func(menu *kit.Menu) {
		for _, row := range rows {
			if menu.Item(label(row)).Checked(row.Key == selected).Chosen() && row.Key != selected {
				pick(row.Key)
			}
		}
	}, kit.MenuOptions{Fill: true, MaxHeight: 320, At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd})
}
