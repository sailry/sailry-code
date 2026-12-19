//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func permissionIcon(c *ui.Context, value string) (*ui.SVG, ui.Color) {
	t := c.Theme()
	switch value {
	case "full":
		return shieldWarning, t.Warning
	case "ask":
		return askIcon, t.TextMuted
	default:
		return shieldIcon, t.TextMuted
	}
}

func choice(c *ui.Context, key, title, subtitle string, checked bool, selectItem func(), symbol ...*ui.SVG) {
	t := c.Theme()
	button(ui.Row(c.Key(key)).FillWidth().MinHeight(55).AlignItems(ui.Center).Padding(11, 15).Gap(11), title, selectItem).AccessSelected(checked).Children(func() {
		if len(symbol) > 0 {
			if symbol[0] == modelsIcon {
				squareIcon(c, modelsIcon, t.Accent, 36)
			} else {
				_, ink := permissionIcon(c, key)
				icon(c, symbol[0], 20, ink)
			}
		}
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(4).Children(func() {
			label(c, title, 16, t.Text)
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(14).TextColor(t.TextMuted)
			}
		})
		if checked {
			icon(c, check, 20, t.Accent)
		}
	})
}

func (a *app) configView(c *ui.Context) {
	s := a.thread.cfg
	if s == nil {
		return
	}
	cfg, t := s.value, c.Theme()
	if s.field != "" {
		a.valueSheet(c, s)
	}
	viewport.Sections(c).Children(func() {
		ui.Column(c).FillWidth().Gap(viewport.CardGap).Children(func() {
			viewport.Card(c).Padding(16, 0, 4, 0).Children(func() {
				label(c, i18n.T("config_this_chat"), 14, t.TextMuted).PaddingX(16).MarginBottom(4)
				a.configModelRows(c, s)
				if s.scope != inbox.PermissionWorkspace {
					if s.scope == inbox.PermissionDirectory {
						line(c, 16)
						row(c, i18n.T("common_permissions"), permissionName(wire.String(cfg, "permission")), shieldIcon, func() { s.field = "permission" })
					}
					return
				}
				value := s.modeDisplay()
				line(c, 16)
				row(c, i18n.T("config_mode"), value, modeIcon, func() { a.browseModes(s) })
			})
			if s.scope != inbox.PermissionWorkspace {
				return
			}
			viewport.Card(c).Padding(16, 0, 4, 0).Children(func() {
				label(c, i18n.T("config_workspace"), 14, t.TextMuted).PaddingX(16).MarginBottom(4)
				row(c, i18n.T("common_permissions"), permissionName(wire.String(cfg, "permission")), shieldIcon, func() { s.field = "permission" })
				if current := s.treeDisplay(a.overview); current != "" {
					line(c, 16)
					row(c, i18n.T("common_worktree"), current, branchIcon, func() { s.field = "worktree" })
				}
			})
		})
	})
	if cfg["permission"] == "full" {
		accessNotice(c)
	}
	primary(c, i18n.T("common_save"), func() { a.saveConfiguration(s) })
}

func accessNotice(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().MinHeight(54).AlignItems(ui.Center).Radius(17).Padding(12, 15).Gap(9).Background(t.Warning.Alpha(.11)).Children(func() {
		icon(c, shieldWarning, 20, t.Warning)
		ui.Text(c, i18n.T("config_full_access_warning")).FontSize(14).TextColor(t.Warning).Grow(1).Basis(0)
	})
}

func featureRow(c *ui.Context, i int, title, value string, selectItem func()) {
	ui.Box(c.Key(i)).Children(func() { row(c, title, value, appearance, selectItem) })
}

func (a *app) valueSheet(c *ui.Context, s *configuration) {
	t := c.Theme()
	if s.field == "confirm" {
		a.chatDrawer(c.Key("confirm"), i18n.T("config_enable_full_access"), 126, func() {
			accessNotice(c)
			drawerActions(c, i18n.T("config_enable_confirm"), true, a.back, func() {
				a.confirmFull(s)
			})
		})
		return
	}
	field, title, height := a.valueSheetInfo(s)
	split := s.field == "model" && len(s.models) > 0 && form.SplitModelSearch(c)
	a.chatDrawerLayout(c.Key(field), title, float32(height), split, func() {
		if s.field == "" && s.shortcut != "" {
			if field == "permission" && s.value["permission"] == "full" {
				accessNotice(c)
			}
			primary(c, i18n.T("common_confirm"), func() { a.saveConfiguration(s) })
			return
		}
		if field == "model" {
			a.modelChoices(c, s)
		} else {
			viewport.Frame(c).Children(func() {
				viewport.Surface(c, ui.Scroll(c.Key(field)), nil, 0).Fill().Scrollbars(true).ScrollbarInsets(14, 3).Children(func() { a.chooseValue(c, s) })
			})
		}
		if s.shortcut != "" && !split {
			link := i18n.T("chat_model_and_permissions")
			button(ui.Row(c.Key("settings")).Height(44).FillWidth().Center().Gap(6).Shrink(0), link, func() {
				a.showFullConfiguration(s)
			}).Children(func() { label(c, link, 15, t.Accent); icon(c, arrow, 16, t.Accent) })
		}
	})
}
