package settings

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
)

type modelForm struct {
	base, draft                        obj
	id, display, limit, output, budget string
	preferred                          bool
}

func choices(o obj, key string) []any { list, _ := o[key].([]any); return list }
func configure(source obj) obj {
	caps := child(source, "capabilities")
	limit, output := integer(source["context"]), integer(source["output"])
	if limit == 0 {
		limit = max(200000, output)
	}
	if output == 0 {
		output = min(16384, limit)
	}
	efforts := slices.DeleteFunc(slices.Clone(choices(caps, "efforts")), func(e any) bool { return e == "default" })
	if efforts == nil {
		efforts = []any{}
	}
	m := obj{"id": str(source, "id"), "context": limit, "output": output, "tools": caps["tools"] != false, "vision": caps["vision"] != false, "reasoning": caps["reasoning"] == true, "efforts": efforts, "default_effort": "default", "custom_efforts": false, "generates": []any{}}
	if name := str(source, "display_name"); name != "" {
		m["display_name"] = name
	}
	if caps != nil {
		m["capabilities"] = caps
	}
	if len(efforts) > 0 {
		m["default_effort"] = efforts[0]
		level := wire.EffortLabel(caps["default_effort"])
		for _, e := range efforts {
			if level != "" && wire.EffortLabel(e) == level {
				m["default_effort"] = e
				break
			}
		}
	}
	return m
}

// Replace a single model without rebuilding the remaining channel configuration.
func replace(provider obj, old string, next obj) obj {
	p := maps.Clone(provider)
	models := []obj{}
	for _, m := range items(p, "models") {
		if m["id"] != old {
			models = append(models, m)
		} else if next != nil {
			models = append(models, next)
		}
	}
	if next != nil && old == "" {
		models = append(models, next)
	}
	p["models"] = models
	if p["default_model"] == old && next != nil {
		p["default_model"] = next["id"]
	}
	if !slices.ContainsFunc(models, func(m obj) bool { return m["id"] == p["default_model"] }) {
		p["default_model"] = ""
		if len(models) > 0 {
			p["default_model"] = models[0]["id"]
		}
	}
	return p
}

func (v *View) openModel(m obj) {
	id := str(m, "id")
	v.model = modelForm{base: m, draft: maps.Clone(m), id: id, display: str(m, "display_name"), limit: fmt.Sprint(m["context"]), output: fmt.Sprint(m["output"]), preferred: id == str(v.provider, "default_model")}
	v.page, v.notice = "model", ""
}

func (v *View) saveModel() {
	f := &v.model
	id, old := strings.TrimSpace(f.id), str(f.base, "id")
	if id == "" {
		v.notice = i18n.T("model_enter_a_model_id")
		return
	}
	for _, m := range items(v.provider, "models") {
		if m["id"] == id && id != old {
			v.notice = i18n.T("model_duplicate_id")
			return
		}
	}
	limit, err := strconv.ParseUint(strings.TrimSpace(f.limit), 10, 32)
	output, outErr := strconv.ParseUint(strings.TrimSpace(f.output), 10, 31)
	if err != nil || outErr != nil || limit == 0 || output == 0 || output > limit {
		v.notice = i18n.T("model_invalid_output_limit")
		return
	}
	m := maps.Clone(f.draft)
	if id != old {
		delete(m, "display_name")
		delete(m, "capabilities")
	}
	if name := strings.TrimSpace(f.display); name == "" {
		delete(m, "display_name")
	} else if id == old || name != str(f.base, "display_name") {
		m["display_name"] = name
	}
	m["id"], m["context"], m["output"] = id, limit, output
	next := replace(v.provider, old, m)
	if f.preferred {
		next["default_model"] = id
	}
	v.save(next, "")
}

func setFlag(m obj, k string, on bool) {
	m[k], m["custom_capabilities"] = on, true
	caps := maps.Clone(child(m, "capabilities"))
	if caps == nil {
		caps = obj{}
	}
	caps[k] = on
	m["capabilities"] = caps
}

func setItem(values []any, k string, on bool) []any {
	out := slices.DeleteFunc(append([]any{}, values...), func(s any) bool { return s == k })
	if on {
		out = append(out, k)
	}
	return out
}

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
		text(c, i18n.T("model_inputs"), 14, t.Text)
		inputs := choices(m, "inputs")
		if inputs == nil {
			inputs = setItem([]any{"text"}, "image", m["vision"] == true)
		}
		ui.Row(c).Wrap().Gap(5).Children(func() {
			for i, key := range []string{"text", "image", "audio", "video", "pdf"} {
				on := slices.Contains(inputs, any(key))
				chip(c, []string{i18n.T("model_text"), i18n.T("model_image"), i18n.T("model_audio"), i18n.T("model_video"), "PDF"}[i], on, func() {
					m["inputs"] = setItem(inputs, key, !on)
					m["custom_capabilities"] = true
					if key == "image" {
						setFlag(m, "vision", !on)
					}
				})
			}
		})
		text(c, i18n.T("model_features"), 14, t.Text)
		ui.Row(c).Wrap().Gap(5).Children(func() {
			chip(c, i18n.T("model_tools"), m["tools"] == true, func() { setFlag(m, "tools", m["tools"] != true) })
			chip(c, i18n.T("model_reasoning"), m["reasoning"] == true, func() { setFlag(m, "reasoning", m["reasoning"] != true) })
		})
		text(c, i18n.T("model_generation"), 14, t.Text)
		ui.Row(c).Wrap().Gap(5).Children(func() {
			for i, key := range []string{"image", "video", "speech"} {
				list := choices(m, "generates")
				route := key
				if key == "image" && (slices.Contains(list, any("image_tool")) || !slices.Contains(list, any("image")) && (slices.Contains(choices(f.base, "generates"), any("image_tool")) || v.provider["api"] == "responses" && (m["tools"] == true || v.provider["authentication"] != "api_key"))) {
					route = "image_tool"
				}
				on := slices.Contains(list, any(route))
				chip(c, []string{i18n.T("model_image"), i18n.T("model_video"), i18n.T("model_speech")}[i], on, func() {
					if key == "image" {
						list = setItem(setItem(list, "image", false), "image_tool", false)
					}
					m["generates"], m["custom_capabilities"] = setItem(list, route, !on), true
				})
			}
		})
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
					next := slices.Delete(slices.Clone(efforts), i, i+1)
					m["efforts"], m["custom_efforts"] = next, true
					if current {
						m["default_effort"] = "default"
						if len(next) > 0 {
							m["default_effort"] = next[0]
						}
					}
					v.sheetNotice = ""
				}).Children(func() { glyph(c, closeIcon, 16, t.TextMuted) })
			})
		}
	})
	ui.Row(c).FillWidth().Height(48).Gap(8).AlignItems(ui.Center).Children(func() {
		title := i18n.T("model_level_or_token_budget")
		inputs.Editor(c, &v.model.budget, false).Label(title).Placeholder(title).FontSize(15).Height(46).Radius(12).Grow(1).Basis(0).Border(0, t.Border).Background(t.Surface)
		button(c, i18n.T("model_add_level"), t.Accent, inputs.Guard(c, func() {
			s := strings.TrimSpace(v.model.budget)
			var value any = s
			if s == "default" || wire.EffortLabel(s) == "" {
				if s == "dynamic" {
					s = "-1"
				}
				n, err := strconv.ParseInt(s, 10, 32)
				if err != nil {
					v.sheetNotice = i18n.T("model_invalid_level")
					return
				}
				value = obj{"budget": n}
			}
			if len(efforts) >= 16 || slices.ContainsFunc(efforts, func(e any) bool { return wire.EffortLabel(e) == wire.EffortLabel(value) }) {
				v.sheetNotice = i18n.T("model_level_limit")
				return
			}
			m["efforts"], m["custom_efforts"] = append(slices.Clone(efforts), value), true
			if len(efforts) == 0 {
				m["default_effort"] = value
			}
			v.model.budget, v.sheetNotice = "", ""
		}))
	})
}

func (v *View) discover() {
	show := func(values []obj) {
		seen := map[string]bool{"": true}
		for _, m := range items(v.provider, "models") {
			seen[str(m, "id")] = true
		}
		v.catalog = nil
		for _, m := range values {
			if id := str(m, "id"); !seen[id] {
				v.catalog = append(v.catalog, m)
				seen[id] = true
			}
		}
		v.chosen = map[string]bool{}
		v.page, v.filter = "discover", ""
	}
	if v.client == nil {
		models := []obj{
			{"id": "gpt-4.1", "capabilities": obj{"vision": true, "tools": true}},
			{"id": "gpt-5.4", "capabilities": obj{"tools": true, "reasoning": true}},
		}
		if v.sample != nil {
			models = append(models,
				obj{"id": "gpt-5-mini", "capabilities": obj{"tools": true, "reasoning": true}},
				obj{"id": "gpt-5-nano", "capabilities": obj{"tools": true}},
				obj{"id": "gpt-4.1-mini", "capabilities": obj{"vision": true, "tools": true}})
		}
		show(models)
		return
	}
	v.run("discover_models", obj{"kind": "saved", "data": obj{"provider": v.provider["id"], "expected_revision": v.provider["revision"]}}, func(out obj) {
		if out["kind"] != "discovered_models" {
			v.fail(nil)
			return
		}
		show(items(child(out, "data"), "models"))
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
					details := str(m, "display_name")
					if cap := child(m, "capabilities"); cap != nil {
						var tags []string
						if cap["vision"] == true {
							tags = append(tags, i18n.T("model_image"))
						}
						if cap["tools"] == true {
							tags = append(tags, i18n.T("model_tools"))
						}
						if cap["reasoning"] == true {
							tags = append(tags, i18n.T("model_reasoning"))
						}
						details = first(strings.Join(tags, i18n.T("common_list_separator")), details)
					}
					info(c, id, details)
				})
			})
		}).Fill()
	})
	primary(c, i18n.T("model_add_selected"), len(v.chosen) == 0 || v.busy, v.addSelected)
}

func (v *View) addSelected() {
	p := maps.Clone(v.provider)
	var ids []string
	var discoveries []obj
	for _, d := range v.catalog {
		if id := str(d, "id"); v.chosen[id] {
			discoveries = append(discoveries, d)
			if d["context"] == nil || d["output"] == nil {
				ids = append(ids, id)
			}
		}
	}
	add := func(refs obj) {
		models := slices.Clone(items(p, "models"))
		for _, d := range discoveries {
			id := str(d, "id")
			ref := child(refs, id)
			source := maps.Clone(d)
			for _, key := range []string{"context", "output"} {
				if d[key] == nil {
					source[key] = ref[key]
				}
			}
			if len(models) == 0 {
				p["default_model"] = id
			}
			models = append(models, configure(source))
		}
		p["models"] = models
		v.save(p, "")
	}
	if v.client == nil || len(ids) == 0 {
		add(nil)
		return
	}
	v.request(false, func(ctx context.Context) (obj, error) {
		return references(ctx, v.client, p, ids), nil
	}, add)
}

// The host completes capabilities on save but preserves the supplied limits.
// Prefer live limits, then the channel catalog and finally the local defaults.
func references(ctx context.Context, client wire.Client, p obj, ids []string) obj {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	refs := obj{}
	channel := obj{"endpoint": p["endpoint"], "authentication": p["authentication"]}
	for chunk := range slices.Chunk(ids, 100) {
		query := obj{"ids": chunk, "channel": channel, "limit": 100}
		for range len(chunk) {
			out, err := client.Command(ctx, obj{"kind": "read_model_catalog", "data": query})
			if err != nil || out["kind"] != "model_catalog" {
				return refs
			}
			page := child(out, "data")
			for _, model := range items(page, "models") {
				refs[str(model, "id")] = model
			}
			if page["next"] == nil || page["next"] == query["after"] {
				break
			}
			query["after"], query["revision"] = page["next"], page["revision"]
		}
	}
	return refs
}
