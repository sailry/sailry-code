package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderOwnerAvatarAt draws an avatar for every owner key: team/role Kit
// avatars, a user badge for "self", Sailry Bot for model-owned runs,
// and a dashed empty circle for unassigned work.
func renderOwnerAvatarAt(c *ui.Context, s screen, owner string, size float32) {
	p := theme.Of(c)
	switch owner {
	case "":
		ui.Box(c.Key("unassigned")).Size(size, size).Radius(size/2).
			Border(1, p.Description()).BorderStyle(ui.BorderDashed).
			Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.User).FontSize(size * 0.58).TextColor(p.Description())
		})
	case taskOwnerHuman:
		ui.Box(c.Key("self")).Size(size, size).Radius(size / 2).
			Background(p.Secondary).Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.User).FontSize(size * 0.62).TextColor(p.Primary)
		})
	case service.OwnerModel:
		sailryBotAvatar(c, size)
	default:
		if row, ok := taskOwnerAvatar(s, owner); ok {
			renderAvatarAt(c, row, size)
			return
		}
		ui.Box(c.Key("unknown")).Size(size, size).Radius(size / 2).
			Background(p.Muted).Shrink(0).Center().Children(func() {
			ui.Icon(c, icons.User).FontSize(size * 0.6).TextColor(p.MutedForeground)
		})
	}
}

func renderProjectIconAt(c *ui.Context, projectKey string, size float32) {
	p := theme.Of(c)
	ink := p.MutedForeground
	if projectKey == "" {
		ink = p.Description()
	}
	ui.Box(c.Key("proj-ic")).Size(size, size).Shrink(0).Center().Children(func() {
		ui.Icon(c, icons.Folder).FontSize(size * 0.78).TextColor(ink)
	})
}

func taskOwnerSelectOptions(c *ui.Context, s screen, unassigned bool, current string) []kit.SelectOption {
	var options []kit.SelectOption
	if unassigned {
		options = append(options, kit.SelectOption{
			Value: "",
			Label: i18n.T(c, "assistant_task_owner_none"),
		})
	}
	options = append(options, kit.SelectOption{
		Value: taskOwnerHuman,
		Label: i18n.T(c, "assistant_task_owner_human"),
	})
	for _, r := range s.Recipients {
		if r.Group != "team" && r.Group != "role" {
			continue
		}
		options = append(options, kit.SelectOption{
			Value: r.Key,
			Label: r.displayName(c),
		})
	}
	if current == service.OwnerModel {
		options = append(options, kit.SelectOption{
			Value: service.OwnerModel,
			Label: i18n.T(c, "assistant_task_owner_model"),
		})
	}
	return options
}

func taskProjectSelectOptions(c *ui.Context, s screen) []kit.SelectOption {
	var options []kit.SelectOption
	for _, row := range s.Projects {
		if row.Key == boardAllProjects {
			continue
		}
		label := row.Name
		if row.Key == "" || label == "" {
			label = i18n.T(c, "assistant_no_project")
		}
		options = append(options, kit.SelectOption{
			Value: row.Key,
			Label: label,
		})
	}
	if len(options) == 0 {
		options = append(options, kit.SelectOption{
			Value: "",
			Label: i18n.T(c, "assistant_no_project"),
		})
	}
	return options
}

func taskStageSelectOptions(c *ui.Context) []kit.SelectOption {
	options := make([]kit.SelectOption, 0, len(boardStages))
	for _, st := range boardStages {
		options = append(options, kit.SelectOption{
			Value: string(st),
			Label: statusLabel(c, st),
		})
	}
	return options
}
