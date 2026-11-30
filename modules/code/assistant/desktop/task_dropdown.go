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

func renderProjectIconAt(c *ui.Context, project projectRow, size float32) {
	ui.Box(c.Key("proj-ic")).Size(size, size).Shrink(0).Center().Children(func() {
		kit.ProjectGlyph(c, project.Appearance.Icon, project.Appearance.Color, size*0.78)
	})
}

func taskOwnerSelectOptions(c *ui.Context, s screen, unassigned bool) []kit.SelectOption {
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
	seen := map[string]bool{}
	for _, group := range []string{"team", "role"} {
		for _, r := range s.Recipients {
			if r.Group != group || seen[r.Key] {
				continue
			}
			seen[r.Key] = true
			options = append(options, kit.SelectOption{
				Value: r.Key,
				Label: r.displayName(c),
			})
		}
	}
	return options
}

// fillOwnerMenu populates a Kit menu with avatar-led owner entries separated
// into unassigned/self, groups, and Bots (omitting model-only fallback).
func fillOwnerMenu(c *ui.Context, s screen, menu *kit.Menu, selected string, unassigned bool, pick func(string)) {
	add := func(key, label string) {
		k := key
		if menu.Item(label).Mark(func() { renderOwnerAvatarAt(c, s, k, 16) }).Checked(k == selected).Chosen() && k != selected {
			pick(k)
		}
	}
	if unassigned {
		add("", i18n.T(c, "assistant_task_owner_none"))
	}
	add(taskOwnerHuman, i18n.T(c, "assistant_task_owner_human"))
	seen := map[string]bool{}
	for _, group := range []string{"team", "role"} {
		var rows []recipientRow
		for _, r := range s.Recipients {
			if r.Group == group && !seen[r.Key] {
				seen[r.Key] = true
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 {
			continue
		}
		menu.Separator()
		for _, r := range rows {
			add(r.Key, r.displayName(c))
		}
	}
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
