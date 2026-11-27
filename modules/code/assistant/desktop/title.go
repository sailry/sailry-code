package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderTitle draws the shell header: the board or the recipient with its
// kind, the project picker, and a tag while the conversation waits for you.
func renderTitle(c *ui.Context, s screen, a screenActions) {
	p := theme.Of(c)
	ui.Row(c.Key("title")).Gap(8).AlignItems(ui.Center).MinWidth(0).Children(func() {
		heading := s.Heading
		if s.Board {
			// No board glyph here: it would sit beside the shell's similar
			// sidebar toggle and read as a second control.
			heading = i18n.T(c, "assistant_board")
		} else if s.Identity.Key != "" {
			renderAvatarAt(c, s.Identity, titleAvatarSize)
		}
		if heading != "" {
			ui.Text(c, heading).FontSize(14).FontWeight(600).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		}
		if kind := groupLabel(c, s.Identity.Group); !s.Board && kind != "" {
			ui.Text(c, kind).FontSize(12).TextColor(p.MutedForeground).SingleLine().Shrink(0)
		}
		renderProjectPicker(c, s, a)
		for _, r := range s.Recipients {
			if !s.Board && r.Key == s.Selected && r.Waiting {
				ui.Text(c, i18n.T(c, "assistant_waiting_badge")).FontSize(11).FontWeight(500).SingleLine().
					Padding(1, 8).Radius(999).Background(p.Warning.Alpha(0.14)).TextColor(p.Warning).Shrink(0)
				break
			}
		}
	})
}

func groupLabel(c *ui.Context, group string) string {
	switch group {
	case "team":
		return i18n.T(c, "assistant_team")
	case "role":
		return i18n.T(c, "assistant_role")
	}
	return ""
}

// renderProjectPicker lets the board filter its cards and a conversation
// choose its project; a single project is shown as text.
func renderProjectPicker(c *ui.Context, s screen, a screenActions) {
	if len(s.Projects) == 1 && s.Projects[0].Name != "" {
		ui.Text(c, s.Projects[0].Name).FontSize(12).TextColor(theme.Of(c).MutedForeground).SingleLine().Shrink(1).MinWidth(0)
		return
	}
	if len(s.Projects) < 2 {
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
	el.MinWidth(0)
	if changed && a.SelectProject != nil {
		a.SelectProject(chosen)
	}
}
