package settings

import (
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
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
	v.publishProviders()
}

// UseSample keeps the in-memory settings for the current preview session.
// No credentials or provider drafts are written to disk.
func (v *View) UseSample(state wire.Object) {
	if v.client != nil || v.page != "models" || state == nil {
		return
	}
	defer v.publishProviders()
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
