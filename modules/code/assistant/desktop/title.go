package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The title stays on one line and includes the project filter only on the board.
func renderTitle(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("title")).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if s.Board {
			ui.Text(c, i18n.T(c, "assistant_board")).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(0)
			renderProjectPicker(c, s, a)
			renderTaskNew(c, s)
			return
		}
		if s.Identity.Key != "" {
			renderAvatarAt(c, s.Identity, m.avatar)
		}
		ui.Text(c, s.Identity.displayName(c)).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if s.Identity.Waiting {
			dot := ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			kit.Tooltip(c, dot, i18n.T(c, "assistant_waiting_badge"))
		}
	})
}

// renderProjectPicker filters board cards. Beside the board's name it is a
// quiet menu button showing the chosen project, not a bordered field; the
// menu checks the chosen option. Without a project there is nothing to filter.
func renderProjectPicker(c *ui.Context, s screen, a screenActions) {
	if len(s.Projects) < 2 {
		return
	}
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
	for _, row := range s.Projects {
		if row.Key == s.Project {
			shown = label(row)
		}
	}
	const id = "assistant-board-project"
	kit.MenuButton(c.Key("project-pick"), id, func(b ui.Element) {
		b.Label(i18n.T(c, "assistant_project")).MinWidth(0).Shrink(1).MinHeight(m.control).PaddingX(m.item).Gap(m.tight).
			Radius(p.Radius).AlignItems(ui.Center).FocusRingColor(p.Ring).Cursor(ui.CursorPointer)
		ink := p.MutedForeground
		switch {
		case b.Pressed():
			b.Background(p.Active)
			ink = p.Foreground
		case b.Hovered() || b.FocusVisible():
			b.Background(p.Hover)
			ink = p.Foreground
		}
		b.Children(func() {
			ui.Text(c, shown).FontSize(m.title).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).FontSize(m.caption).TextColor(ink).Shrink(0)
		})
	}, func(menu *kit.Menu) {
		for _, row := range s.Projects {
			if menu.Item(label(row)).Checked(row.Key == s.Project).Chosen() && row.Key != s.Project && a.SelectProject != nil {
				a.SelectProject(row.Key)
			}
		}
	}, kit.MenuOptions{CheckRight: true, MaxHeight: 320})
}
