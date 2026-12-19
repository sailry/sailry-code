//go:build !mygo1

package settings

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (*View) publishProviders() {}

func (v *View) list(c *ui.Context) {
	t := c.Theme()
	add := func() { v.provider = newChannel(); v.openConnection() }
	if len(v.providers) == 0 {
		if !v.busy && v.notice == "" {
			empty(c, modelIcon, i18n.T("channel_empty"), i18n.T("channel_add"), add)
		}
		return
	}
	viewport.CardList(c, nil, len(v.providers)+2, func(i int) {
		viewport.CardRow(c.Key(i), i == 0, i > len(v.providers)).PaddingX(16).Children(func() {
			if i == 0 {
				text(c, i18n.T("channel_on_computer"), 14, t.TextMuted).Padding(17, 0, 4, 0)
				return
			}
			if i > len(v.providers) {
				ui.Column(c).FillWidth().PaddingY(12).Children(func() {
					soft(c, i18n.T("channel_add"), plusIcon, t.Accent, add)
				})
				return
			}
			p := v.providers[i-1]
			if i > 1 {
				separator(c)
			}
			title := str(p, "name")
			disabled := p["enabled"] == false
			ui.Row(c.Key(str(p, "id"))).FillWidth().Height(70).AlignItems(ui.Center).Gap(10).Role(ui.RoleButton).Label(title).OnClick(func() {
				v.provider, v.page, v.notice = p, "channel", ""
			}).Children(func() {
				switch {
				case disabled:
					tile(c, serverIcon, t.TextMuted)
				case str(p, "managed_source") != "":
					tile(c, modelIcon, t.Success)
				default:
					tile(c, globeIcon, t.Accent)
				}
				info(c, title, i18n.Count("channel_model_count", len(items(p, "models"))))
				if disabled {
					badge(c, i18n.T("channel_disabled"), t.TextMuted)
				} else if p["id"] == v.DefaultProvider || v.sample != nil && i == 1 {
					badge(c, i18n.T("common_default"), t.Accent)
				}
				arrow(c)
			})
		})
	})
}

func (v *View) channel(c *ui.Context) {
	p, t := v.provider, c.Theme()
	managed := str(p, "managed_source") != ""
	card(c, func() {
		name, _ := api(str(p, "api"))
		tint := t.Accent
		if managed {
			name, tint = i18n.T("channel_managed"), t.Success
		}
		ui.Row(c).FillWidth().MinHeight(44).AlignItems(ui.Center).Gap(10).Children(func() {
			tile(c, modelIcon, tint)
			info(c, str(p, "name"), name)
			if p["enabled"] == false {
				badge(c, i18n.T("channel_disabled"), t.TextMuted)
			} else {
				badge(c, i18n.T("channel_enabled_state"), t.Success)
			}
		})
		if managed {
			ui.Text(c, i18n.T("channel_manage_on_computer")).FontSize(14).TextColor(t.TextMuted)
		} else {
			row(c, configIcon, i18n.T("channel_settings"), "", v.openConnection)
		}
	})
	models := items(p, "models")
	count := len(models) + 1
	if !managed {
		count += 2
	}
	viewport.CardList(c.Key(str(p, "id")), nil, count, func(i int) {
		if i == count-1 && !managed {
			ui.Column(c).FillWidth().PaddingTop(viewport.CardGap).Children(func() {
				soft(c, i18n.T("channel_remove"), nil, t.Danger, func() { v.sheet = "remove" })
			})
			return
		}
		last := len(models)
		if !managed {
			last++
		}
		row := viewport.CardRow(c.Key(i), i == 0, i == last)
		if i == 0 {
			row.Children(func() {
				ui.Row(c).FillWidth().Height(46).Shrink(0).PaddingX(16).AlignItems(ui.Center).Children(func() {
					text(c, i18n.T("common_models"), 14, t.TextMuted).Grow(1)
					if !managed {
						action := i18n.T("channel_discover_models")
						ui.Row(c).Height(44).Center().Gap(5).Role(ui.RoleButton).Label(action).OnClick(v.discover).Children(func() {
							glyph(c, refreshIcon, 16, t.Accent)
							text(c, action, 14, t.Accent)
						})
					}
				})

				if len(models) == 0 {
					text(c, i18n.T("channel_no_models"), 14, t.TextMuted).TextAlign(ui.Center).PaddingY(12)
				}
			})
			return
		}
		i--
		row.PaddingX(16).Children(func() {
			if i == len(models) {
				ui.Column(c).FillWidth().PaddingY(12).Children(func() {
					soft(c, i18n.T("channel_add_model"), plusIcon, t.Accent, func() { v.openModel(configure(obj{})) })
				})
				return
			}
			if i > 0 {
				separator(c)
			}
			m := models[i]
			id := str(m, "id")
			name := first(str(m, "display_name"), id)
			editable := !managed && m["locked"] != true
			r := ui.Row(c.Key(id)).FillWidth().Height(70).Gap(10).AlignItems(ui.Center)
			if editable {
				r.Role(ui.RoleButton).Label(name).OnClick(func() { v.openModel(m) })
			}
			r.Children(func() {
				glyph(c, modelIcon, 20, t.Text)
				detail := ""
				if n := integer(m["context"]); n > 0 {
					detail = i18n.With("channel_model_context", "size", shortNumber(n))
				}
				info(c, name, detail)
				if p["default_model"] == id {
					badge(c, i18n.T("common_default"), t.Accent)
				}
				if editable {
					arrow(c)
				}
			})
		})
	})
}

func (v *View) connectionForm(c *ui.Context, inputs *form.Fields) {
	e, p := &v.edit, v.provider
	usesKey := p["authentication"] == "api_key"
	card(c, func() {
		field(c, inputs, i18n.T("channel_name"), &e.name, false).Placeholder(i18n.T("channel_name_hint"))
		name, fixed := api(e.api)
		var choose func()
		if usesKey && p["preset"] == nil && name != e.api {
			choose = func() { v.sheet = "protocol" }
		}
		row(c, globeIcon, i18n.T("channel_protocol"), name, choose)
		if e.customEndpoint && fixed == "" {
			field(c, inputs, i18n.T("channel_endpoint"), &e.endpoint, false).Placeholder("https://")
		} else {
			row(c, nil, i18n.T("channel_endpoint"), first(fixed, e.endpoint), nil)
		}
		if e.api == "azure_open_ai" {
			field(c, inputs, i18n.T("channel_api_version"), &e.version, false)
		}
		if usesKey && !e.clear {
			placeholder := i18n.T("channel_enter_key")
			if p["credential"] != nil {
				placeholder = i18n.T("channel_keep_key_hint")
			}
			field(c, inputs, i18n.T("channel_api_key"), &e.key, false).Password().Placeholder(placeholder)
		}
		toggle(c, i18n.T("channel_enabled_switch"), e.enabled, func(on bool) { e.enabled = on })
	})
	if usesKey {
		card(c, func() {
			field(c, inputs, i18n.T("channel_request_headers"), &e.headers, true).Height(94).Placeholder(i18n.T("channel_headers_hint"))
			if p["credential"] != nil {
				toggle(c, i18n.T("channel_remove_stored_key"), e.clear, func(on bool) { e.clear = on; e.key = "" })
			}
		})
	}
}

func (v *View) protocols(c *ui.Context) {
	t := c.Theme()
	sheetBody(c, func() {
		for i, p := range protocols {
			if i > 0 {
				separator(c)
			}
			selected := p.id == v.edit.api
			ui.Row(c.Key(p.id)).Height(54).AlignItems(ui.Center).Role(ui.RoleButton).Label(p.name).AccessSelected(selected).OnClick(func() {
				v.edit.api = p.id
				v.dismiss()
			}).Children(func() {
				text(c, p.name, 16, t.Text).Grow(1).Basis(0)
				if selected {
					glyph(c, checkIcon, 19, t.Accent)
				}
			})
		}
	})
}

func (v *View) confirmRemove(c *ui.Context) {
	t := c.Theme()
	name := str(v.provider, "name")
	if v.page == "model" {
		name = first(str(v.model.base, "display_name"), str(v.model.base, "id"))
	}
	viewport.Scroll(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Children(func() {
		card(c, func() {
			ui.Text(c, i18n.With("channel_remove_warning", "channel", name)).FontSize(15).LineHeight(1.5).TextColor(t.TextMuted)
		})
	})
	ui.Row(c).FillWidth().Height(48).Gap(10).Children(func() {
		action(c, i18n.T("common_cancel"), nil, t.Surface, t.Text, false, v.dismiss)
		action(c, i18n.T("channel_confirm_remove"), nil, t.Danger.Alpha(.11), t.Danger, false, v.remove)
	})
}
