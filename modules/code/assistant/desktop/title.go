package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The title stays on one line. Only the board filter belongs here; the
// recipient's optional project scope lives beside the conversation.
func renderTitle(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("title")).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
		if s.Board {
			ui.Text(c, i18n.T(c, "assistant_board")).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Shrink(0)
			renderProjectPicker(c, s, a)
			return
		}
		if s.Identity.Key != "" {
			renderAvatarAt(c, s.Identity, m.avatar)
		}
		ui.Text(c, s.Heading).FontSize(m.title).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if s.Identity.Waiting {
			dot := ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			kit.Tooltip(c, dot, i18n.T(c, "assistant_waiting_badge"))
		}
	})
}

// renderProjectPicker lets the board filter its cards and a conversation
// choose its project; a single project is shown as text.
func renderProjectPicker(c *ui.Context, s screen, a screenActions) {
	if len(s.Projects) == 0 || len(s.Projects) == 1 && s.Projects[0].Name == "" {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	if s.Board {
		ui.Box(c.Key("project-rule")).Size(1, m.inset).Background(p.Separator()).Shrink(0)
	}
	if len(s.Projects) == 1 {
		ui.Text(c, s.Projects[0].Name).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		return
	}
	options := make([]kit.SelectOption, len(s.Projects))
	for i, p := range s.Projects {
		label := p.Name
		switch {
		case p.Key == boardAllProjects:
			label = i18n.T(c, "assistant_all_projects")
		case label == "":
			label = i18n.T(c, "assistant_no_project")
		}
		options[i] = kit.SelectOption{Value: p.Key, Label: label}
	}
	chosen := s.Project
	el, changed := kit.SelectField(c, "project-pick", &chosen, kit.SelectProps{
		Label:       i18n.T(c, "assistant_project"),
		Placeholder: i18n.T(c, "assistant_no_project"),
		Options:     options,
	})
	if s.Board {
		el.MinWidth(0)
	}
	if changed && a.SelectProject != nil {
		a.SelectProject(chosen)
	}
}
