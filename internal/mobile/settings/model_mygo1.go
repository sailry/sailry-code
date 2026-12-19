//go:build mygo1

package settings

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func wireEffort(m obj) string { return wire.EffortLabel(m["default_effort"]) }
func (v *View) modelFields(c *ui.Context, inputs *form.Fields) {
	f, t := &v.model, &s.Palette
	card(c, func() {
		field(c, inputs, i18n.T("model_id"), &f.id).Placeholder(i18n.T("model_id_hint"))
		field(c, inputs, i18n.T("model_display_name"), &f.display).Placeholder(i18n.T("common_optional"))
		ui.Row().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
			ui.Column().Style(flex, s.Gap(8)).Children(func() { field(c, inputs, i18n.T("model_context_limit"), &f.limit).Keyboard(ui.KeyboardNumber) })
			ui.Column().Style(flex, s.Gap(8)).Children(func() { field(c, inputs, i18n.T("model_output_limit"), &f.output).Keyboard(ui.KeyboardNumber) })
		})
		if str(f.base, "id") == str(v.provider, "default_model") {
			row(c, nil, i18n.T("model_default"), i18n.T("common_yes"), nil)
		} else {
			toggle(c, i18n.T("model_set_as_default"), f.preferred, func(on bool) { f.preferred = on })
		}
	})
	text(c, i18n.T("model_capabilities"), 14, t.TextMuted).Style(s.PaddingX(6))
	options := ui.NewSignal(0)
	reasoning := ui.NewSignal(f.draft["reasoning"] == true)
	card(c, func() {
		ui.DynamicOn(options.Get, func(int) {
			v.capabilities(c, func() {
				options.Set(options.Peek() + 1)
				reasoning.Set(f.draft["reasoning"] == true)
			})
		})
	})
	ui.Show(reasoning, func() {
		card(c, func() {
			ui.DynamicOn(v.signals.effort.Get, func(title string) {
				if title == "" || title == "default" {
					title = i18n.T("common_default")
				}
				row(c, nil, i18n.T("model_default_reasoning"), title, func() { v.showSheet("effort") })
			})
		})
	})
	if str(f.base, "id") != "" {
		soft(c, i18n.T("model_remove"), nil, t.Danger, func() { v.showSheet("remove") })
	}
}

func (v *View) effortFields(c *ui.Context) {
	var inputs form.Fields
	m, t := v.model.draft, &s.Palette
	size := ui.NewSignal(len(choices(m, "efforts")))
	sheetBody(c, func() {
		ui.DynamicOn(size.Get, func(n int) {
			if n == 0 {
				text(c, i18n.T("model_no_custom_levels"), 14, t.TextMuted).Style(s.PaddingY(14))
			}
			for i, e := range choices(m, "efforts") {
				if i > 0 {
					separator()
				}
				title := wire.EffortLabel(e)
				current := title != "" && wireEffort(m) == title
				ui.Row().Style(s.Width(s.Fill), s.Height(52), s.Align(s.Center)).Children(func() {
					ui.Row().Style(flex, s.Height(50), s.Align(s.Center)).Role(ui.RoleButton).Label(title).AccessSelected(current).OnClick(v.apply(func() { m["default_effort"], m["custom_efforts"] = e, true; v.dismiss() })).Children(func() {
						text(c, title, 16, t.Text).Style(s.Grow(1))
						if current {
							glyph(checkIcon, 18, t.Accent)
						}
					})
					ui.Box().Style(s.Size(44), centered).Role(ui.RoleButton).Label(i18n.T("model_remove_level") + " " + title).OnClick(v.apply(func() { v.removeEffort(i, current); size.Set(n - 1) })).Children(func() { glyph(closeIcon, 16, t.TextMuted) })
				})
			}
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Gap(8), s.Align(s.Center)).Children(func() {
		title := i18n.T("model_level_or_token_budget")
		budget := ui.NewSignal(v.model.budget)
		inputs.Input(budget).Placeholder(title).OnChange(func() { v.model.budget = budget.Peek() }).Label(title).Style(s.FontSize(15), s.Height(46), s.Radius(12), flex, s.BorderWidth(0), s.Background(t.Surface))
		button(c, i18n.T("model_add_level"), inputs.Guard(c, v.apply(func() {
			v.addEffort()
			budget.Set(v.model.budget)
			size.Set(len(choices(m, "efforts")))
		})))
	})
}

func (v *View) discovery(c *ui.Context) {
	selected := ui.NewSignal(len(v.chosen))
	models := make([]inbox.ModelOption, len(v.catalog))
	for i, m := range v.catalog {
		models[i] = inbox.ModelOption{Model: m}
	}
	if len(models) == 0 {
		// Keep the search field even when every discovered model is already present.
		form.ModelSearch(c, ui.NewSignal(v.filter))
		viewport.Frame(c).Children(func() {
			text(c, i18n.T("model_no_new_models"), 15, s.Palette.TextMuted).Style(s.TextAlign(s.Center), s.PaddingY(16))
		})
	} else {
		form.ModelList(c, models, nil, func(c *ui.Context, option inbox.ModelOption) {
			m := option.Model
			id := str(m, "id")
			on := ui.NewSignal(v.chosen[id])
			ui.Row().Style(s.Width(s.Fill), s.PaddingX(16), s.Height(70), s.Align(s.Center), s.Gap(12)).Role(ui.RoleButton).Label(id).AccessSelected(on).OnClick(func() {
				if on.Peek() {
					delete(v.chosen, id)
				} else {
					v.chosen[id] = true
				}
				on.Set(v.chosen[id])
				selected.Set(len(v.chosen))
			}).Children(func() {
				ui.DynamicOn(on.Get, func(active bool) {
					if active {
						glyph(selectedIcon, 22, s.Palette.Accent)
					} else {
						glyph(unselectedIcon, 22, s.Palette.TextMuted)
					}
				})
				info(c, id, modelDetails(m))
			})
		})
	}
	primary(c, i18n.T("model_add_selected"), func() bool { return selected.Get() == 0 || v.signals.busy.Get() }, v.apply(v.addSelected))
}
