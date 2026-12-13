package contacts

import (
	"cmp"
	"maps"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func modelTitle(m inbox.ModelOption) string {
	return cmp.Or(str(m.Model, "display_name"), str(m.Model, "id"))
}

func (v *View) modelName(model obj) string {
	name := str(model, "model")
	if name == "" {
		if v.kind == "team" {
			return i18n.T("contact_follow_assistant")
		}
		return i18n.T("contact_follow_default")
	}
	for _, m := range v.models {
		if m.Matches(model) {
			name = modelTitle(m)
			break
		}
	}
	return name
}

// Keep the selected effort visible when a long model name is truncated.
func modelLabel(c *ui.Context, name string, model obj, right bool) {
	t := c.Theme()
	text := ui.Text(c, name).SingleLine().MinWidth(0).Shrink(1).Ellipsis("…").FontSize(14).TextColor(t.TextMuted)
	if right {
		text.Grow(1).Basis(0).TextAlign(ui.End)
	}
	if effort := wire.EffortLabel(model["effort"]); effort != "" && effort != "default" {
		ui.Text(c, effort).SingleLine().FontSize(14).TextColor(t.TextMuted).Shrink(0)
	}
}

func (v *View) modelRow(c *ui.Context) {
	t := c.Theme()
	ui.Row(c.Key("model:role")).Height(54).FillWidth().AlignItems(ui.Center).Gap(10).Role(ui.RoleButton).
		Label(i18n.T("contact_choose_model")).OnClick(func() { v.picking = "role"; v.notice = "" }).Children(func() {
		ui.Icon(c, modelIcon).Size(20, 20).TextColor(t.Text)
		ui.Text(c, i18n.T("common_model")).FontSize(16).TextColor(t.Text)
		modelLabel(c, v.modelName(v.model), v.model, true)
		ui.Icon(c, backIcon).Size(16, 16).Rotate(180).TextColor(t.TextMuted)
	})
}

func (v *View) selectModel(model obj) {
	if v.kind == "role" {
		v.model = model
	} else if model == nil {
		delete(v.overrides, v.picking)
	} else {
		v.overrides[v.picking] = model
	}
	v.picking = ""
}

func modelButton(c *ui.Context, name string, selected bool, choose func()) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(54).AlignItems(ui.Center).Gap(12).Role(ui.RoleButton).Label(name).AccessSelected(selected).OnClick(choose).Children(func() {
		ui.Icon(c, modelIcon).Size(20, 20).TextColor(t.Text)
		ui.Text(c, name).SingleLine().Ellipsis("…").MinWidth(0).Grow(1).Basis(0).FontSize(16).TextColor(t.Text)
		if selected {
			ui.Icon(c, memberCheck).Size(19, 19).TextColor(t.Accent)
		}
	})
}

func (v *View) modelList(c *ui.Context) {
	current := v.model
	if v.kind == "team" {
		current = child(v.overrides, v.picking)
	}
	ui.Column(c).Fill().MinHeight(0).Padding(12, 16, 16, 16).Children(func() {
		form.ModelList(c.Key(v.picking), v.models, func(c *ui.Context) {
			ui.Column(c).FillWidth().Children(func() {
				viewport.Card(c).Padding(3, 16).Children(func() {
					modelButton(c, v.modelName(nil), str(current, "model") == "", func() { v.selectModel(nil) })
				})
				if len(v.models) == 0 {
					ui.Text(c, i18n.T("contact_no_enabled_models")).FontSize(15).TextColor(c.Theme().TextMuted).Padding(16, 5)
				}
			})
		}, func(c *ui.Context, m inbox.ModelOption) {
			ui.Column(c).FillWidth().PaddingX(16).Children(func() { v.modelOption(c, m, current) })
		})
	})
}

func (v *View) modelOption(c *ui.Context, m inbox.ModelOption, current obj) {
	t := c.Theme()
	selected := m.Matches(current)
	choose := func(effort any) {
		next := obj{"provider": m.Provider["id"], "model": m.Model["id"]}
		if selected {
			next = maps.Clone(current)
		}
		next["effort"] = effort
		v.selectModel(next)
	}
	modelButton(c, modelTitle(m), selected, func() { choose(nil) })
	efforts := wire.Efforts(m.Model)
	if len(efforts) == 0 {
		return
	}
	currentLevel := wire.EffortLabel(current["effort"])
	viewport.SurfaceStrip(c).FillWidth().Height(44).MarginBottom(10).Children(func() {
		ui.Row(c).Height(44).Gap(8).AlignItems(ui.Center).Children(func() {
			for j, effort := range efforts {
				level := effort.Label
				active := selected && currentLevel == level
				ink, fill := t.Text, t.SurfaceHover
				if active {
					ink, fill = t.Accent, t.Accent.Alpha(.12)
				}
				ui.Box(c.Key(j)).Height(44).Center().MinWidth(44).Role(ui.RoleButton).Label(level).AccessSelected(active).
					OnClick(func() { choose(effort.Value) }).Children(func() {
					ui.Box(c).Height(36).MinWidth(48).PaddingX(12).Center().Radius(12).Background(fill).Children(func() {
						ui.Text(c, level).SingleLine().FontSize(14).TextColor(ink)
					})
				})
			}
		})
	})
}
