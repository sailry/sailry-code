package mobile

import (
	"reflect"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

func permissionIcon(_ *ui.Context, value string) (*ui.SVG, s.Color) {
	t := &s.Palette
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
	t := &s.Palette
	button(ui.Row().Key(key).Style(s.Width(s.Fill), s.MinHeight(55), s.Align(s.Center), s.Padding(11, 15), s.Gap(11)), title, selectItem).AccessSelected(checked).Checked(checked).Children(func() {
		if len(symbol) > 0 {
			if symbol[0] == modelsIcon {
				squareIcon(c, modelsIcon, t.Accent, 36)
			} else {
				_, ink := permissionIcon(c, key)
				icon(c, symbol[0], 20, ink)
			}
		}
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Gap(4)).Children(func() {
			label(c, title, 16, t.Text)
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(14), s.TextColor(t.TextMuted))
			}
		})
		if checked {
			icon(c, check, 20, t.Accent)
		}
	})
}

func featureRow(c *ui.Context, i int, title, value string, selectItem func()) {
	ui.Box().Key(i).Children(func() { row(c, title, value, appearance, selectItem) })
}

func (a *app) configView(c *ui.Context) {
	cfg := a.thread.cfg
	if cfg == nil {
		return
	}
	a.valueSheet(c, cfg)
	permission := ui.NewMemo(func() string { a.observe(); return wire.String(cfg.value, "permission") })
	permissionRow := func() {
		ui.DynamicOn(permission.Get, func(value string) {
			row(c, i18n.T("common_permissions"), permissionName(value), shieldIcon, a.action(func() { cfg.field = "permission" }))
		})
	}
	section := func(title string, body func()) {
		viewport.Card(c).Style(s.Padding(16, 0, 4, 0)).Children(func() {
			label(c, title, 14, s.Palette.TextMuted).Style(s.PaddingX(16), s.MarginBottom(4))
			body()
		})
	}
	viewport.Sections(c).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(viewport.CardGap)).Children(func() {
			section(i18n.T("config_this_chat"), func() {
				// Model capabilities change together; unrelated mode loads and sheet
				// navigation must not replace these rows or the section's scroller.
				type modelKey struct{ provider, model, effort, features string }
				ui.DynamicOn(func() modelKey {
					a.observe()
					v := cfg.value
					return modelKey{wire.String(v, "provider"), wire.String(v, "model"), wire.EffortLabel(v["effort"]), wire.Encode(v["features"])}
				}, func(modelKey) { a.configModelRows(c, cfg) })
				switch cfg.scope {
				case inbox.PermissionDirectory:
					line(c, 16)
					permissionRow()
				case inbox.PermissionWorkspace:
					line(c, 16)
					ui.DynamicOn(func() string { a.observe(); return cfg.modeDisplay() }, func(value string) {
						row(c, i18n.T("config_mode"), value, modeIcon, a.action(func() { a.browseModes(cfg) }))
					})
				}
			})
			if cfg.scope == inbox.PermissionWorkspace {
				section(i18n.T("config_workspace"), func() {
					permissionRow()
					ui.DynamicOn(func() string { a.observe(); return cfg.treeDisplay(a.overview) }, func(current string) {
						if current != "" {
							line(c, 16)
							row(c, i18n.T("common_worktree"), current, branchIcon, a.action(func() { cfg.field = "worktree" }))
						}
					})
				})
			}
		})
	})
	ui.Show(func() bool { return permission.Get() == "full" }, func() { accessNotice(c) })
	primary(c, i18n.T("common_save"), a.action(func() { a.saveConfiguration(cfg) }))
}

func accessNotice(c *ui.Context) {
	ink := s.Palette.Warning
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(54), s.Align(s.Center), s.Radius(17), s.Padding(12, 15), s.Gap(9), s.Background(ink.Alpha(.11))).Children(func() {
		icon(c, shieldWarning, 20, ink)
		ui.Text(i18n.T("config_full_access_warning")).Style(s.FontSize(14), s.TextColor(ink), s.Grow(1), s.Basis(0))
	})
}

func (a *app) valueSheet(c *ui.Context, cfg *configuration) {
	th := a.thread
	// The host invalidates cfg.models on every overview refresh. Keep the
	// search editor when the new snapshot describes the same catalog.
	type catalog struct {
		providers       []wire.Object
		provider, model string
	}
	var last *catalog
	type picker struct {
		field, shortcut, options string
		models                   *catalog
	}
	ui.DynamicOn(func() picker {
		a.observe()
		if a.thread != th || th.cfg != cfg {
			return picker{}
		}
		p := picker{field: cfg.field, shortcut: cfg.shortcut}
		switch cfg.field {
		case "model":
			if cfg.models == nil || last == nil {
				// An equal catalog keeps the mounted sheet, so its builder won't
				// run valueSheetInfo to consume this invalidation.
				if cfg.models == nil {
					cfg.loadModels(a.overview)
				}
				d := a.overview.Defaults
				next := &catalog{a.overview.Providers, wire.String(d, "provider"), wire.String(d, "model")}
				if !reflect.DeepEqual(last, next) {
					last = next
				}
			}
			p.models = last
		case "mode":
			p.options = wire.Encode(cfg.available)
		case "worktree":
			p.options = wire.Encode(cfg.worktrees(a.overview))
		case "feature":
			p.options = cfg.feature
		}
		return p
	}, func(p picker) {
		if p.field == "" && p.shortcut == "" {
			return
		}
		if p.field == "confirm" {
			a.chatDrawer(c, i18n.T("config_enable_full_access"), 126, func() {
				accessNotice(c)
				drawerActions(c, i18n.T("config_enable_confirm"), true, a.back, a.action(func() { a.confirmFull(cfg) }))
			})
			return
		}
		field, title, height := a.valueSheetInfo(cfg)
		modelSearch := p.field == "model" && len(cfg.models) > 0
		a.chatDrawerLayout(c, title, float32(height), modelSearch, func() {
			if p.field == "" {
				if field == "permission" && cfg.value["permission"] == "full" {
					accessNotice(c)
				}
				primary(c, i18n.T("common_confirm"), a.action(func() { a.saveConfiguration(cfg) }))
				return
			}
			if field == "model" {
				a.modelChoices(c, cfg)
			} else {
				viewport.Frame(c).Children(func() {
					viewport.Surface(c, ui.ScrollView().Key(field), nil, 0).Style(s.Size(s.Fill)).Scrollbars(true).ScrollbarInsets(s.Pad(14, 3)).Children(func() { a.chooseValue(c, cfg) })
				})
			}
			if p.shortcut != "" {
				ui.Show(func() bool { return !modelSearch || !form.SplitModelSearch(c) }, func() {
					link := i18n.T("chat_model_and_permissions")
					button(ui.Row().Key("settings").Style(s.Height(44), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(6), s.Shrink(0)), link, a.action(func() { a.showFullConfiguration(cfg) })).Children(func() {
						label(c, link, 15, s.Palette.Accent)
						icon(c, arrow, 16, s.Palette.Accent)
					})
				})
			}
		})
	})
}
