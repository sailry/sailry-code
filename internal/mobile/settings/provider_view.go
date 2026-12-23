package settings

import (
	"cmp"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func (v *View) publishProviders() {
	if b := v.signals; b != nil {
		b.providers.Set(b.providers.Peek() + 1)
	}
}

func (v *View) list(c *ui.Context, scroll *ui.ScrollState, count int) {
	t := &s.Palette
	add := v.apply(func() { v.provider = newChannel(); v.openConnection() })
	if count == 0 {
		ui.Show(func() bool { return !v.signals.busy.Get() && v.signals.notice.Get() == "" }, func() { empty(c, modelIcon, i18n.T("channel_empty"), i18n.T("channel_add"), add) })
		return
	}
	viewport.CardList(c, scroll, count+2, func(i int) {
		viewport.CardRow(c, i == 0, i > count).Style(s.PaddingX(16)).Children(func() {
			switch i {
			case 0:
				text(c, i18n.T("channel_on_computer"), 14, t.TextMuted).Style(s.Padding(17, 0, 4, 0))
				return
			case count + 1:
				ui.Column().Style(s.Width(s.Fill), s.PaddingY(12)).Children(func() { soft(c, i18n.T("channel_add"), plusIcon, t.Accent, add) })
				return
			}
			if i > 1 {
				separator()
			}
			v.providerRow(c, i-1)
		})
	})
}

// A refreshed catalog can change a provider revision without changing
// anything visible. Only rebuild a row for a new identity or icon/badge.
func (v *View) providerRow(c *ui.Context, i int) {
	type row struct {
		id, name                          string
		models                            int
		disabled, managed, defaultChannel bool
	}
	data := ui.NewMemo(func() row {
		v.signals.providers.Get()
		if i >= len(v.providers) {
			return row{}
		}
		p := v.providers[i]
		return row{
			id: str(p, "id"), name: str(p, "name"), models: len(items(p, "models")),
			disabled: p["enabled"] == false, managed: str(p, "managed_source") != "",
			defaultChannel: p["id"] == v.DefaultProvider || v.sample != nil && i == 0,
		}
	})
	type decoration struct {
		id                                string
		disabled, managed, defaultChannel bool
	}
	ui.DynamicOn(func() decoration {
		r := data.Get()
		return decoration{r.id, r.disabled, r.managed, r.defaultChannel}
	}, func(d decoration) {
		t := &s.Palette
		title := func() string { return data.Get().name }
		open := v.apply(func() {
			if i < len(v.providers) && str(v.providers[i], "id") == d.id {
				v.provider, v.page, v.notice = v.providers[i], "channel", ""
			}
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(70), s.Align(s.Center), s.Gap(10)).Role(ui.RoleButton).Label(title).OnClick(open).Children(func() {
			switch {
			case d.disabled:
				tile(serverIcon, t.TextMuted)
			case d.managed:
				tile(modelIcon, t.Success)
			default:
				tile(globeIcon, t.Accent)
			}
			ui.Column().Style(flex, s.Gap(4)).Children(func() {
				text(c, title, 16, t.Text)
				text(c, func() string { return i18n.Count("channel_model_count", data.Get().models) }, 14, t.TextMuted)
			})
			if d.disabled {
				badge(c, i18n.T("channel_disabled"), t.TextMuted)
			} else if d.defaultChannel {
				badge(c, i18n.T("common_default"), t.Accent)
			}
			arrow()
		})
	})
}

func (v *View) channel(c *ui.Context) {
	p, t := v.provider, &s.Palette
	managed := str(p, "managed_source") != ""
	card(c, func() {
		name, _ := api(str(p, "api"))
		tint := t.Accent
		if managed {
			name, tint = i18n.T("channel_managed"), t.Success
		}
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Align(s.Center), s.Gap(10)).Children(func() {
			tile(modelIcon, tint)
			info(c, str(p, "name"), name)
			if p["enabled"] == false {
				badge(c, i18n.T("channel_disabled"), t.TextMuted)
			} else {
				badge(c, i18n.T("channel_enabled_state"), t.Success)
			}
		})
		if managed {
			ui.Text(i18n.T("channel_manage_on_computer")).Style(s.FontSize(14), s.TextColor(t.TextMuted))
		} else {
			row(c, configIcon, i18n.T("channel_settings"), "", v.apply(v.openConnection))
		}
	})
	models := items(p, "models")
	last, count := len(models), len(models)+1
	if !managed {
		last++
		count += 2
	}
	viewport.CardList(c, nil, count, func(i int) {
		if i > last {
			ui.Column().Style(s.Width(s.Fill), s.PaddingTop(viewport.CardGap)).Children(func() { soft(c, i18n.T("channel_remove"), nil, t.Danger, func() { v.showSheet("remove") }) })
			return
		}
		cardRow := viewport.CardRow(c, i == 0, i == last)
		if i == 0 {
			cardRow.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(46), s.Shrink(0), s.PaddingX(16), s.Align(s.Center)).Children(func() {
					text(c, i18n.T("common_models"), 14, t.TextMuted).Style(s.Grow(1))
					if !managed {
						title := i18n.T("channel_discover_models")
						ui.Row().Style(s.Height(44), centered, s.Gap(5)).Role(ui.RoleButton).Label(title).OnClick(v.apply(v.discover)).Children(func() {
							glyph(refreshIcon, 16, t.Accent)
							text(c, title, 14, t.Accent)
						})
					}
				})
				if len(models) == 0 {
					text(c, i18n.T("channel_no_models"), 14, t.TextMuted).Style(s.TextAlign(s.Center), s.PaddingY(12))
				}
			})
			return
		}
		cardRow.Style(s.PaddingX(16)).Children(func() {
			if i > len(models) {
				ui.Column().Style(s.Width(s.Fill), s.PaddingY(12)).Children(func() {
					soft(c, i18n.T("channel_add_model"), plusIcon, t.Accent, v.apply(func() { v.openModel(configure(obj{})) }))
				})
				return
			}
			if i > 1 {
				separator()
			}
			m := models[i-1]
			id := str(m, "id")
			name := cmp.Or(str(m, "display_name"), id)
			editable := !managed && m["locked"] != true
			r := ui.Row().Style(s.Width(s.Fill), s.Height(70), s.Gap(10), s.Align(s.Center))
			if editable {
				r.Role(ui.RoleButton).Label(name).OnClick(v.apply(func() { v.openModel(m) }))
			}
			r.Children(func() {
				glyph(modelIcon, 20, t.Text)
				detail := ""
				if n := integer(m["context"]); n > 0 {
					detail = i18n.With("channel_model_context", "size", shortNumber(n))
				}
				info(c, name, detail)
				if p["default_model"] == id {
					badge(c, i18n.T("common_default"), t.Accent)
				}
				if editable {
					arrow()
				}
			})
		})
	})
}

func (v *View) connectionForm(c *ui.Context, inputs *form.Fields) {
	e, p, b := &v.edit, v.provider, v.signals
	usesKey := p["authentication"] == "api_key"
	clear := ui.NewSignal(e.clear)
	card(c, func() {
		field(c, inputs, i18n.T("channel_name"), &e.name).Placeholder(i18n.T("channel_name_hint"))
		ui.DynamicOn(b.protocol.Get, func(id string) {
			name, _ := api(id)
			var choose func()
			if usesKey && p["preset"] == nil && name != id {
				choose = func() { v.showSheet("protocol") }
			}
			row(c, globeIcon, i18n.T("channel_protocol"), name, choose)
		})
		type endpointMode struct {
			fixed    string
			editable bool
		}
		ui.DynamicOn(func() endpointMode {
			_, fixed := api(b.protocol.Get())
			return endpointMode{fixed, b.customEndpoint.Get() && fixed == ""}
		}, func(mode endpointMode) {
			if mode.editable {
				field(c, inputs, i18n.T("channel_endpoint"), &e.endpoint).Placeholder("https://")
			} else {
				row(c, nil, i18n.T("channel_endpoint"), cmp.Or(mode.fixed, e.endpoint), nil)
			}
		})
		ui.Show(func() bool { return b.protocol.Get() == "azure_open_ai" }, func() { field(c, inputs, i18n.T("channel_api_version"), &e.version) })
		if usesKey {
			ui.Show(func() bool { return !clear.Get() }, func() {
				placeholder := i18n.T("channel_enter_key")
				if p["credential"] != nil {
					placeholder = i18n.T("channel_keep_key_hint")
				}
				field(c, inputs, i18n.T("channel_api_key"), &e.key).Password(true).Placeholder(placeholder)
			})
		}
		toggle(c, i18n.T("channel_enabled_switch"), e.enabled, func(on bool) { e.enabled = on })
	})
	if usesKey {
		card(c, func() {
			label := i18n.T("channel_request_headers")
			text(c, label, 14, s.Palette.TextMuted)
			headers := ui.NewSignal(e.headers)
			inputs.TextArea(headers).Placeholder(i18n.T("channel_headers_hint")).OnChange(func() { e.headers = headers.Peek() }).Label(label).Style(editor, s.Height(94))
			if p["credential"] != nil {
				toggle(c, i18n.T("channel_remove_stored_key"), e.clear, func(on bool) { e.clear = on; e.key = ""; clear.Set(on) })
			}
		})
	}
}

func (v *View) protocols(c *ui.Context) {
	sheetBody(c, func() {
		for i, p := range protocols {
			if i > 0 {
				separator()
			}
			selected := p.id == v.edit.api
			ui.Row().Style(s.Height(54), s.Align(s.Center)).Role(ui.RoleButton).Label(p.name).AccessSelected(selected).OnClick(v.apply(func() { v.edit.api = p.id; v.dismiss() })).Children(func() {
				text(c, p.name, 16, s.Palette.Text).Style(flex)
				if selected {
					glyph(checkIcon, 19, s.Palette.Accent)
				}
			})
		}
	})
}
func (v *View) confirmRemove(c *ui.Context) {
	t := &s.Palette
	name := str(v.provider, "name")
	if v.page == "model" {
		name = cmp.Or(str(v.model.base, "display_name"), str(v.model.base, "id"))
	}
	viewport.Scroll(c).Style(fillBody).Children(func() {
		card(c, func() {
			ui.Text(i18n.With("channel_remove_warning", "channel", name)).Style(s.FontSize(15), s.LineHeight(1.5), s.TextColor(t.TextMuted))
		})
	})
	ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Gap(10)).Children(func() {
		action(c, i18n.T("common_cancel"), nil, t.Surface, t.Text, nil, v.apply(v.dismiss))
		action(c, i18n.T("channel_confirm_remove"), nil, t.Danger.Alpha(.11), t.Danger, nil, v.apply(v.remove))
	})
}
