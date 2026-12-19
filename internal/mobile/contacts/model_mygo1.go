//go:build mygo1

package contacts

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func modelLabel(name string, model obj, right bool) {
	t := &s.Palette
	ui.Text(name).Style(singleLine, s.MinWidth(0), s.Shrink(1), s.FontSize(14), s.TextColor(t.TextMuted), s.When(right, flexWidth, s.TextAlign(s.End)))
	if effort := wire.EffortLabel(model["effort"]); effort != "" && effort != "default" {
		ui.Text(effort).Style(s.SingleLine(true), s.FontSize(14), s.TextColor(t.TextMuted), s.Shrink(0))
	}
}

func (v *View) modelRow() {
	t := &s.Palette
	ui.Row().Style(s.Height(54), s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Role(ui.RoleButton).Label(i18n.T("contact_choose_model")).OnClick(func() { v.pick("role") }).Children(func() {
		ui.Icon(modelIcon).Style(s.Size(20), s.TextColor(t.Text))
		ui.Text(i18n.T("common_model")).Style(s.FontSize(16), s.TextColor(t.Text))
		modelLabel(v.modelName(v.model), v.model, true)
		ui.Icon(backIcon).Style(s.Size(16), s.Pose(s.Transform{Rotate: 180}), s.TextColor(t.TextMuted))
	})
}

func modelButton(name string, selected bool, choose func()) {
	t := &s.Palette
	ui.Row().Style(s.Width(s.Fill), s.Height(54), s.Align(s.Center), s.Gap(12)).Role(ui.RoleButton).Label(name).AccessSelected(selected).OnClick(choose).Children(func() {
		ui.Icon(modelIcon).Style(s.Size(20), s.TextColor(t.Text))
		ui.Text(name).Style(singleLine, flexWidth, s.FontSize(16), s.TextColor(t.Text))
		if selected {
			ui.Icon(memberCheck).Style(s.Size(19), s.TextColor(t.Accent))
		}
	})
}

func (v *View) modelList(c *ui.Context) {
	current := v.currentModel()
	ui.Column().Style(fillBody, s.Padding(12, 16, 16, 16)).Children(func() {
		form.ModelList(c, v.models, func(c *ui.Context) {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				viewport.Card(c).Style(s.Padding(3, 16)).Children(func() {
					modelButton(v.modelName(nil), str(current, "model") == "", func() { v.selectModel(nil) })
				})
				if len(v.models) == 0 {
					ui.Text(i18n.T("contact_no_enabled_models")).Style(s.FontSize(15), s.TextColor(s.Palette.TextMuted), s.Padding(16, 5))
				}
			})
		}, func(c *ui.Context, m inbox.ModelOption) {
			ui.Column().Style(s.Width(s.Fill), s.PaddingX(16)).Children(func() { v.modelOption(c, m, current) })
		})
	})
}

func (v *View) modelOption(c *ui.Context, m inbox.ModelOption, current obj) {
	t := &s.Palette
	selected, choose := v.modelChoice(m, current)
	modelButton(modelTitle(m), selected, func() { choose(nil) })
	efforts := wire.Efforts(m.Model)
	if len(efforts) == 0 {
		return
	}
	currentLevel := wire.EffortLabel(current["effort"])
	viewport.SurfaceStrip(c).Style(s.Width(s.Fill), s.Height(44), s.MarginBottom(10)).Children(func() {
		ui.Row().Style(s.Height(44), s.Gap(8), s.Align(s.Center)).Children(func() {
			for _, effort := range efforts {
				level := effort.Label
				active := selected && currentLevel == level
				ink, fill := t.Text, t.SurfaceHover
				if active {
					ink, fill = t.Accent, t.Accent.Alpha(.12)
				}
				ui.Box().Style(s.Height(44), centered, s.MinWidth(44)).Role(ui.RoleButton).Label(level).AccessSelected(active).OnClick(func() { choose(effort.Value) }).Children(func() {
					ui.Box().Style(s.Height(36), s.MinWidth(48), s.PaddingX(12), centered, s.Radius(12), s.Background(fill)).Children(func() {
						ui.Text(level).Style(s.SingleLine(true), s.FontSize(14), s.TextColor(ink))
					})
				})
			}
		})
	})
}
