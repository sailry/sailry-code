//go:build !mygo1

package settings

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func (v *View) modelFields(c *ui.Context, inputs *form.Fields) {
	f, t := &v.model, c.Theme()
	m := f.draft
	card(c, func() {
		field(c, inputs, i18n.T("model_id"), &f.id, false).Placeholder(i18n.T("model_id_hint"))
		field(c, inputs, i18n.T("model_display_name"), &f.display, false).Placeholder(i18n.T("common_optional"))
		ui.Row(c).FillWidth().Gap(10).Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
				field(c, inputs, i18n.T("model_context_limit"), &f.limit, false).Keyboard(ui.KeyboardNumber)
			})
			ui.Column(c).Grow(1).Basis(0).Gap(8).Children(func() {
				field(c, inputs, i18n.T("model_output_limit"), &f.output, false).Keyboard(ui.KeyboardNumber)
			})
		})
		if str(f.base, "id") == str(v.provider, "default_model") {
			row(c, nil, i18n.T("model_default"), i18n.T("common_yes"), nil)
		} else {
			toggle(c, i18n.T("model_set_as_default"), f.preferred, func(on bool) { f.preferred = on })
		}
	})
	text(c, i18n.T("model_capabilities"), 14, t.TextMuted).PaddingX(6)
	card(c, func() {
		v.capabilities(c, nil)
	})
	if m["reasoning"] == true {
		card(c, func() {
			title := wire.EffortLabel(m["default_effort"])
			if title == "" || title == "default" {
				title = i18n.T("common_default")
			}
			row(c, nil, i18n.T("model_default_reasoning"), title, func() { v.sheet = "effort" })
		})
	}
	if str(f.base, "id") != "" {
		soft(c, i18n.T("model_remove"), nil, t.Danger, func() { v.sheet = "remove" })
	}
}

func (v *View) effortFields(c *ui.Context) {
	var inputs form.Fields
	m, t := v.model.draft, c.Theme()
	efforts := choices(m, "efforts")
	sheetBody(c, func() {
		if len(efforts) == 0 {
			text(c, i18n.T("model_no_custom_levels"), 14, t.TextMuted).PaddingY(14)
		}
		for i, e := range efforts {
			if i > 0 {
				separator(c)
			}
			title := wire.EffortLabel(e)
			current := title != "" && wire.EffortLabel(m["default_effort"]) == title
			ui.Row(c.Key(i)).FillWidth().Height(52).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Grow(1).Basis(0).Height(50).AlignItems(ui.Center).Role(ui.RoleButton).Label(title).AccessSelected(current).OnClick(func() {
					m["default_effort"], m["custom_efforts"] = e, true
					v.dismiss()
				}).Children(func() {
					text(c, title, 16, t.Text).Grow(1)
					if current {
						glyph(c, checkIcon, 18, t.Accent)
					}
				})
				ui.Box(c).Size(44, 44).Center().Role(ui.RoleButton).Label(i18n.T("model_remove_level") + " " + title).OnClick(func() {
					v.removeEffort(i, current)
				}).Children(func() { glyph(c, closeIcon, 16, t.TextMuted) })
			})
		}
	})
	ui.Row(c).FillWidth().Height(48).Gap(8).AlignItems(ui.Center).Children(func() {
		title := i18n.T("model_level_or_token_budget")
		inputs.Editor(c, &v.model.budget, false).Label(title).Placeholder(title).FontSize(15).Height(46).Radius(12).Grow(1).Basis(0).Border(0, t.Border).Background(t.Surface)
		button(c, i18n.T("model_add_level"), t.Accent, inputs.Guard(c, v.addEffort))
	})
}

func (v *View) discovery(c *ui.Context) {
	t := c.Theme()
	bar := form.ModelSearch(c, &v.filter)
	search := viewport.SearchFor(bar, v.filter, len(v.catalog))
	found := viewport.FilterSnapshot(bar, search, v.catalog, func(i int, m obj) bool {
		return search.Matches(i, str(m, "id"), str(m, "display_name"))
	})
	viewport.Frame(c).Children(func() {
		if len(found) == 0 {
			message := i18n.T("model_no_matches")
			if len(v.catalog) == 0 {
				message = i18n.T("model_no_new_models")
			}
			text(c, message, 15, t.TextMuted).TextAlign(ui.Center).PaddingY(16)
			return
		}
		viewport.List(c.Key(search.Query()), nil, len(found), func(i int) {
			m := found[i]
			id := str(m, "id")
			selected := v.chosen[id]
			ui.Column(c.Key(id)).FillWidth().PaddingX(16).Children(func() {
				if i > 0 {
					separator(c)
				}
				ui.Row(c).FillWidth().Height(70).AlignItems(ui.Center).Gap(12).Role(ui.RoleButton).Label(id).AccessSelected(selected).OnClick(func() {
					if selected {
						delete(v.chosen, id)
					} else {
						v.chosen[id] = true
					}
				}).Children(func() {
					if selected {
						glyph(c, selectedIcon, 22, t.Accent)
					} else {
						glyph(c, unselectedIcon, 22, t.TextMuted)
					}
					info(c, id, modelDetails(m))
				})
			})
		}).Fill()
	})
	primary(c, i18n.T("model_add_selected"), len(v.chosen) == 0 || v.busy, v.addSelected)
}

func chipRow(c *ui.Context, body func()) { ui.Row(c).Wrap().Gap(5).Children(body) }
