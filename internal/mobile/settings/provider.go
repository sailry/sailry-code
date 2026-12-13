package settings

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type connection struct {
	name, api, endpoint, key, headers string
	version                           string
	enabled, clear, customEndpoint    bool
}

var protocols = []struct{ id, name, fixed string }{
	{"chat_completions", "OpenAI Chat Completions", ""}, {"responses", "OpenAI Responses", ""}, {"anthropic", "Anthropic Messages", ""}, {"gemini", "Gemini", ""}, {"deepseek", "DeepSeek", ""},
	{"open_code_go", "OpenCode Go", "https://opencode.ai/zen/go/v1"}, {"open_code_zen", "OpenCode Zen", "https://opencode.ai/zen/v1"},
	{"azure_open_ai", "Azure OpenAI", ""}, {"azure_ai", "Azure AI", ""},
}

func api(id string) (name, endpoint string) {
	for _, p := range protocols {
		if p.id == id {
			return p.name, p.fixed
		}
	}
	return id, ""
}
func newChannel() obj {
	return obj{"id": protocol.NewProviderID().String(), "revision": 0, "api": "chat_completions", "authentication": "api_key", "enabled": true, "models": []obj{}, "default_model": "", "credential": nil}
}

const (
	sampleProvider = "OpenAI"
	sampleModel    = "gpt-6.3-astra"
)

// SampleChannel supplies the same offline model choices to chat and settings.
func SampleChannel() wire.Object {
	p := newChannel()
	p["name"], p["api"], p["endpoint"], p["revision"] = sampleProvider, "responses", "https://api.openai.com/v1", 1
	p["models"] = []obj{
		configure(obj{"id": sampleModel, "capabilities": obj{"tools": true, "reasoning": true, "efforts": []any{"low", "medium", "high"}, "default_effort": "medium"}}),
		configure(obj{"id": "gpt-5.4-mini"}),
	}
	p["default_model"] = sampleModel
	return p
}

func (v *View) load() {
	if v.client == nil {
		if v.providers == nil {
			v.providers = []obj{SampleChannel()}
		}
		return
	}
	v.run("list_providers", nil, v.loaded)
}

// Normalize decoded model lists once so drawing a channel or counting its
// models never copies the entire catalog on a scrolling frame.
func prepareProvider(p obj) {
	delete(p, "secret")
	if _, ok := p["models"].([]any); ok {
		p["models"] = items(p, "models")
	}
}

func (v *View) loaded(out obj) {
	if out["kind"] != "providers" {
		v.fail(nil)
		return
	}
	v.providers = items(out, "data")
	for _, p := range v.providers {
		prepareProvider(p)
	}
	v.provider = nil
	v.page = "models"
}

// UseSample keeps the in-memory settings for the current preview session.
// No credentials or provider drafts are written to disk.
func (v *View) UseSample(state wire.Object) {
	if v.client != nil || v.page != "models" || state == nil {
		return
	}
	v.sample = state
	if saved, ok := state["settings.channels"].([]obj); ok {
		v.providers = saved
		return
	}
	managed := SampleChannel()
	managed["name"], managed["managed_source"], managed["authentication"] = "ChatGPT OAuth", "managed", "oauth"
	managed["default_model"] = "gpt-6.3"
	managed["models"] = []obj{
		configure(obj{"id": "gpt-6.3", "display_name": "GPT-6.3", "context": 400000}),
		configure(obj{"id": sampleModel, "display_name": "GPT-6.3-Astra", "context": 272000}),
	}
	local := SampleChannel()
	local["name"], local["endpoint"], local["credential"] = i18n.T("demo_studio_api"), "https://api.example.com/v1", obj{}
	local["default_model"] = "gpt-6.3"
	astra := configure(obj{"id": sampleModel, "display_name": "GPT-6.3-Astra", "context": 272000, "output": 32768, "capabilities": obj{"reasoning": true, "default_effort": "medium", "efforts": []any{"low", "medium", "high", "xhigh", "max"}}})
	astra["inputs"], astra["generates"] = []any{"text", "image", "audio", "pdf"}, []any{"image_tool"}
	local["models"] = []obj{
		configure(obj{"id": "gpt-6.3", "display_name": "GPT-6.3", "context": 400000}),
		astra,
		configure(obj{"id": "gpt-5", "display_name": "GPT-5", "context": 272000}),
	}
	backup := SampleChannel()
	backup["name"], backup["enabled"], backup["endpoint"] = i18n.T("demo_backup"), false, "https://backup.example.com/v1"
	backup["models"] = items(backup, "models")[:1]
	v.providers = []obj{managed, local, backup}
	v.sample["settings.channels"] = v.providers
}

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

func shortNumber(n int64) string {
	if n >= 1000000 && n%1000000 == 0 {
		return fmt.Sprintf("%dM", n/1000000)
	}
	if n >= 1000 && n%1000 == 0 {
		return fmt.Sprintf("%dK", n/1000)
	}
	return fmt.Sprint(n)
}

func (v *View) openConnection() {
	p := v.provider
	e := connection{name: str(p, "name"), api: str(p, "api"), endpoint: str(p, "endpoint"), enabled: p["enabled"] != false}
	e.version = str(child(p, "options"), "api_version")
	headers := child(p, "headers")
	lines := []string{}
	for _, key := range slices.Sorted(maps.Keys(headers)) {
		lines = append(lines, key+": "+str(headers, key))
	}
	e.headers = strings.Join(lines, "\n")
	source := str(child(child(p, "preset"), "source"), "kind")
	e.customEndpoint = p["preset"] == nil || source == "partner" || source == "package"
	v.page, v.edit, v.notice = "connection", e, ""
	if source == "builtin" && v.client != nil {
		v.run("list_channel_presets", obj{"refresh_partners": false}, func(out obj) {
			v.edit.customEndpoint = customRoute(p, items(child(out, "data"), "entries"))
		})
	}
}

func customRoute(provider obj, entries []obj) bool {
	ref := child(provider, "preset")
	selected := child(ref, "route")
	for _, entry := range entries {
		p := child(entry, "preset")
		if str(child(entry, "source"), "kind") != "builtin" || p["id"] != ref["id"] {
			continue
		}
		for _, route := range items(p, "routes") {
			id := str(route, "protocol")
			if alt := map[string]string{"openai-chat-completions": "chat_completions", "openai-responses": "responses", "opencode-go": "open_code_go", "opencode-zen": "open_code_zen", "azure-openai": "azure_open_ai", "azure-ai": "azure_ai"}[id]; alt != "" {
				id = alt
			}
			if id != str(provider, "api") {
				continue
			}
			if selected != nil && (selected["protocol"] != route["protocol"] || selected["region"] != route["region"] || selected["product"] != route["product"]) {
				continue
			}
			return str(route, "endpoint") == ""
		}
	}
	return false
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
func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (v *View) saveConnection() {
	e := v.edit
	name := strings.TrimSpace(e.name)
	if name == "" {
		v.notice = i18n.T("channel_name_required")
		return
	}
	for _, other := range v.providers {
		if other["id"] != v.provider["id"] && str(other, "name") == name {
			v.notice = i18n.T("channel_duplicate_name")
			return
		}
	}
	p := maps.Clone(v.provider)
	p["name"], p["enabled"] = name, e.enabled
	if e.customEndpoint {
		_, fixed := api(e.api)
		addr := first(fixed, strings.TrimSpace(e.endpoint))
		if addr != str(v.provider, "endpoint") || integer(p["revision"]) == 0 {
			u, err := url.Parse(addr)
			if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
				v.notice = i18n.T("channel_enter_a_valid_endpoint")
				return
			}
		}
		if p["api"] != e.api {
			delete(p, "options")
		}
		p["api"], p["endpoint"] = e.api, addr
	}
	if p["api"] == "azure_open_ai" {
		version := strings.TrimSpace(e.version)
		if version == "" {
			v.notice = i18n.T("channel_enter_an_azure_api_version")
			return
		}
		p["options"] = obj{"kind": "azure_open_ai", "api_version": version}
	}
	if p["authentication"] == "api_key" {
		headers := obj{}
		for _, line := range strings.Split(e.headers, "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			k, val, ok := strings.Cut(line, ":")
			k = strings.TrimSpace(k)
			if !ok || k == "" {
				v.notice = i18n.T("channel_invalid_headers")
				return
			}
			headers[k] = strings.TrimSpace(val)
		}
		delete(p, "headers")
		if len(headers) > 0 {
			p["headers"] = headers
		}
		if e.clear {
			p["credential"] = nil
		}
	}
	v.save(p, strings.TrimSpace(e.key))
}

func (v *View) save(p obj, key string) {
	rev := integer(p["revision"])
	accept := func(saved obj) {
		if saved["id"] != p["id"] || integer(saved["revision"]) <= rev {
			v.unconfirmed()
			return
		}
		prepareProvider(saved)
		replaced := false
		for i, current := range v.providers {
			if current["id"] == saved["id"] {
				v.providers[i] = saved
				replaced = true
				break
			}
		}
		if !replaced {
			v.providers = append(v.providers, saved)
		}
		if v.sample != nil {
			v.sample["settings.channels"] = v.providers
		}
		v.edit, v.model = connection{}, modelForm{}
		v.catalog, v.chosen = nil, nil
		v.provider, v.page, v.notice = saved, "channel", ""
	}
	if v.client == nil {
		p["revision"] = rev + 1
		if key != "" {
			p["credential"] = obj{}
		}
		accept(p)
		return
	}
	req := obj{"provider": p, "expected_revision": rev, "secret": nil}
	if key != "" {
		req["secret"] = key
	}
	v.run("save_provider", req, func(out obj) {
		if out["kind"] != "provider" {
			v.unconfirmed()
			return
		}
		accept(child(out, "data"))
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

func (v *View) remove() {
	v.dismiss()
	if v.busy || str(v.provider, "managed_source") != "" {
		return
	}
	if v.page == "model" {
		id := str(v.model.base, "id")
		if id != "" && v.model.base["locked"] != true {
			v.save(replace(v.provider, id, nil), "")
		}
		return
	}
	if v.client == nil {
		v.providers = slices.DeleteFunc(v.providers, func(p obj) bool { return p["id"] == v.provider["id"] })
		if v.sample != nil {
			v.sample["settings.channels"] = v.providers
		}
		v.provider, v.page = nil, "models"
		return
	}
	id := v.provider["id"]
	v.run("remove_provider", obj{"provider": id, "expected_revision": v.provider["revision"]}, func(out obj) {
		if out["kind"] != "providers" || out["data"] == nil || slices.ContainsFunc(items(out, "data"), func(p obj) bool { return p["id"] == id }) {
			v.unconfirmed()
			return
		}
		v.loaded(out)
	})
}
