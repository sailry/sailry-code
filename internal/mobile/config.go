package mobile

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/preferences"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/form"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	sdk "github.com/sailry/sailry-harness/sdk/mobile"
)

type configuration struct {
	original                       inbox.Chat
	models                         []inbox.ModelOption
	modelHeight                    int
	host                           *inbox.ModelOption
	scope                          inbox.PermissionScope
	value, model                   wire.Object
	mode, field, feature, shortcut string
	options                        []wire.Object
	modes                          []wire.Object
	available                      []string
	loading, unavailable, tray     bool
	tree                           string
}

func (s *configuration) back() bool {
	if s.field != "" {
		s.field = ""
		return true
	}
	return false
}

func (a *app) configFor(ch inbox.Chat) wire.Object {
	if a.thread.config != nil {
		return a.thread.config
	}
	if ch.Config != nil {
		return ch.Config
	}
	return a.overview.Defaults
}

func (a *app) canRunLong(ch inbox.Chat) bool {
	cfg := a.configFor(ch)
	if cfg["mode"] == "plan" && ch.BotID == "" {
		return false
	}
	return a.overview.Model(cfg)["tools"] == true
}

type taskChoice struct {
	Turn    string
	Enabled bool
}

func (a *app) longChoiceKey() string {
	return fmt.Sprintf("longTask.%x", sha256.Sum256([]byte(wire.RouteKey(a.address)+"\x00"+a.thread.chat.ID)))
}

func (a *app) restoreLongChoice() {
	var choice taskChoice
	if preferences.Get(a.longChoiceKey(), &choice) && choice.Turn != "" {
		a.thread.longChoice = &choice
	}
}

func (a *app) latestTask(ch inbox.Chat) inbox.TaskMode {
	m := ch.LastTask
	if th := a.thread; th != nil && th.chat.ID == ch.ID && th.lastTask.Turn != "" && (m.Turn == "" || th.lastTask.Sequence >= m.Sequence) {
		m = th.lastTask
	}
	return m
}

// Follow the Host across devices without changing the default for other
// chats. A manual choice overrides replays of this turn, not a new turn.
func (a *app) longEnabled(ch inbox.Chat) bool {
	mode := a.latestTask(ch)
	if a.thread != nil && a.thread.longChoice != nil && a.thread.longChoice.Turn == mode.Turn {
		return a.thread.longChoice.Enabled
	}
	if mode.Turn != "" {
		return mode.Long
	}
	return a.long
}

func (a *app) toggleLong() {
	ch := a.currentChat()
	next := !a.longEnabled(ch)
	if mode := a.latestTask(ch); mode.Turn != "" && a.demo == nil {
		choice := &taskChoice{Turn: mode.Turn, Enabled: next}
		if a.win != nil {
			if err := preferences.Set(a.longChoiceKey(), choice); err != nil {
				a.thread.issue = i18n.T("config_save_failed")
				return
			}
		}
		a.thread.longChoice = choice
		return
	}
	if a.win != nil && a.demo == nil {
		if err := preferences.Set("longTask", next); err != nil {
			a.thread.issue = i18n.T("config_save_failed")
			return
		}
	}
	a.long = next
}

func (a *app) configure() { a.openConfiguration("") }

func (a *app) permissionScope(ch inbox.Chat) inbox.PermissionScope {
	if ch.ID != "" && a.demo == nil {
		return ch.PermissionScope
	}
	// New contacts bind to a directory at Start. Historical sessions
	// above must always use their own saved association.
	if ch.BotID == "" && !ch.Group {
		return inbox.PermissionWorkspace
	}
	if ch.ProjectID == "" {
		for _, bot := range a.overview.Bots {
			if bot.ID == ch.BotID && (bot.Group && strings.HasPrefix(bot.ID, "team:") || !bot.Group && strings.HasPrefix(bot.ID, "role:")) {
				return inbox.PermissionDirectory
			}
		}
	}
	return inbox.PermissionAskOnly
}

func permissionValues(scope inbox.PermissionScope) []string {
	switch scope {
	case inbox.PermissionDirectory:
		return []string{"ask", "smart", "full"}
	case inbox.PermissionWorkspace:
		return []string{"ask", "smart", "project", "full"}
	default:
		return []string{"ask"}
	}
}

func (a *app) permissionFor(ch inbox.Chat, scope inbox.PermissionScope) string {
	// The workspace default is not authority for a new contact.
	if scope != inbox.PermissionWorkspace && a.thread.config == nil && ch.Config == nil {
		return "ask"
	}
	value := wire.String(a.configFor(ch), "permission")
	if slices.Contains(permissionValues(scope), value) {
		return value
	}
	return "ask"
}

func (a *app) openConfiguration(field string) {
	th, ch := a.thread, a.currentChat()
	scope := a.permissionScope(ch)
	if th.locked() || th.pending != nil || field == "permission" && scope == inbox.PermissionAskOnly {
		return
	}
	cfg := maps.Clone(a.configFor(ch))
	if cfg == nil {
		cfg = wire.Object{}
	}
	for key, def := range (wire.Object{"mode": "code", "permission": "ask", "options": wire.Object{}, "effort": "default"}) {
		if cfg[key] == nil || cfg[key] == "" {
			cfg[key] = def
		}
	}
	cfg["permission"] = a.permissionFor(ch, scope)
	s := &configuration{original: ch, scope: scope, value: cfg, model: a.overview.Model(cfg), tree: th.worktree, tray: th.menu == "attach"}
	th.cfg, th.menu = s, "config"
	if ch.ID != "" {
		s.tree = ch.Worktree
	}
	if s.tree == "" {
		s.tree = wire.String(a.overview.Project(ch.ProjectID), "worktree")
	}
	s.mode = wire.String(cfg, "mode")
	if field != "" {
		th.menu, s.field, s.shortcut = "quick", field, field
		th.inputSeq++
		return
	}
	if a.demo == nil && scope == inbox.PermissionWorkspace {
		a.loadModes(s, false)
	}
}

// Declarations are specific to one host, package version and settings revision.
// An empty slice is a successful lookup for a package with no modes.
type modePackage struct {
	name, digest, revision, settings string
	enabled                          bool
}

func modeKey(summary wire.Object) modePackage {
	compat := wire.String(sdk.ObjectAt(summary, "compatibility"), "kind")
	return modePackage{
		name: wire.String(summary, "name"), digest: wire.String(summary, "digest"),
		revision: wire.Encode(summary["revision"]), settings: wire.Encode(summary["settings_revision"]),
		enabled: summary["enabled"] == true && (compat == "" || compat == "compatible"),
	}
}

// The configuration screen needs only the selected mode. Other declarations
// are fetched on demand when the user opens the mode picker. A disabled
// package can still own a historical selection that ChooseMode must clear.
func (a *app) projectModes(s *configuration, browse bool) []modePackage {
	options := sdk.ObjectAt(s.value, "options")
	cache := make(map[modePackage][]wire.Object, len(a.modeCache))
	var missing []modePackage
	var unresolved bool
	s.modes = nil
	for _, entry := range a.overview.Plugins {
		key := modeKey(entry)
		if key.name == "" {
			continue
		}
		selected := false
		for _, v := range sdk.ObjectAt(options, key.name) {
			if text, ok := v.(string); ok && text != "" {
				selected = true
				break
			}
		}
		if !key.enabled && !selected {
			continue
		}
		if modes, ok := a.modeCache[key]; ok {
			cache[key] = modes
			s.modes = append(s.modes, modes...)
		} else if selected || browse {
			missing = append(missing, key)
			unresolved = unresolved || selected
		}
	}
	a.modeCache = cache
	mode, available, err := sdk.ModeChoices(s.value, s.modes)
	s.mode, s.available, s.unavailable = mode, available, unresolved || err != nil
	return missing
}

func (a *app) loadModes(s *configuration, browse bool) {
	missing := a.projectModes(s, browse)
	if len(missing) == 0 || s.loading || !a.overview.Connected || a.client == nil {
		return
	}
	th, client, cfg := a.thread, a.client, maps.Clone(s.value)
	ctx, cancel := context.WithTimeout(th.ctx, 10*time.Second)
	s.loading, th.stopConfig = true, cancel
	go func() {
		defer cancel()
		loaded := readModes(ctx, client, cfg, missing)
		a.post(th.ctx, func() {
			if th.cfg != s {
				return
			}
			s.loading = false
			maps.Copy(a.modeCache, loaded)
			a.projectModes(s, false)
		})
	}()
}

// Bound simultaneous reads and isolate failures. A missing or stale package
// cannot block the built-ins or disable other verified declarations.
func readModes(ctx context.Context, client wire.Client, cfg wire.Object, missing []modePackage) map[modePackage][]wire.Object {
	jobs := make(chan modePackage, len(missing))
	for _, key := range missing {
		jobs <- key
	}
	close(jobs)
	loaded := make(map[modePackage][]wire.Object)
	var workers sync.WaitGroup
	var mu sync.Mutex
	for range min(3, len(missing)) {
		workers.Go(func() {
			for key := range jobs {
				if ctx.Err() != nil {
					return
				}
				read, cancel := context.WithTimeout(ctx, 4*time.Second)
				result, err := client.Command(read, wire.Object{"kind": "read_plugin", "data": wire.Object{"name": key.name}})
				cancel()
				info := sdk.ObjectAt(result, "data")
				summary := sdk.ObjectAt(info, "summary")
				if err != nil || modeKey(summary) != key {
					continue
				}
				modes := declarations(summary, key, sdk.ObjectAt(info, "extension"))
				if len(modes) > 0 {
					if _, _, err := sdk.ModeChoices(cfg, modes); err != nil {
						continue
					}
				}
				mu.Lock()
				loaded[key] = modes
				mu.Unlock()
			}
		})
	}
	workers.Wait()
	return loaded
}

func declarations(summary wire.Object, key modePackage, ext wire.Object) []wire.Object {
	if ext["scope"] == "desktop" {
		return nil
	}
	ref := wire.Object{"name": key.name, "digest": key.digest, "settings_revision": summary["settings_revision"]}
	var modes []wire.Object
	for _, decl := range wire.Objects(ext, "conversation_modes") {
		// The SDK only needs the option binding, label and write policy.
		// Never cache the plugin prompt or the full package response.
		display := maps.Clone(sdk.ObjectAt(decl, "display"))
		delete(display, "icon")
		choice := wire.Object{
			"id": decl["id"], "option": decl["option"], "permissions": decl["permissions"], "instructions": "",
			"display": display,
		}
		modes = append(modes, wire.Object{"package": ref, "enabled": key.enabled, "declaration": choice})
	}
	return modes
}

func modeName(mode string) string {
	switch mode {
	case "plan":
		return i18n.T("config_plan")
	case "code":
		return i18n.T("config_execute")
	case "flagship":
		return i18n.T("config_flagship")
	}
	return mode
}
func (s *configuration) label(key string) string {
	for _, d := range s.modes {
		decl := sdk.ObjectAt(d, "declaration")
		if wire.String(sdk.ObjectAt(d, "package"), "name")+"/"+wire.String(decl, "id") != key {
			continue
		}
		if name := i18n.Label(sdk.ObjectAt(decl, "display")); name != "" {
			return name
		}
	}
	return modeName(key)
}

func permissionName(value string) string {
	switch value {
	case "ask":
		return i18n.T("config_ask_first")
	case "full":
		return i18n.T("common_full_access")
	case "project":
		return i18n.T("config_project_access")
	case "smart":
		return i18n.T("config_smart_approval")
	}
	return value
}

var (
	shieldWarning = glyph("<path d='M12 3 4 6v6q0 5 8 9 8-4 8-9V6Z'/><path d='M12 8v5m0 2.6v.1'/>")
	askIcon       = glyph("<path d='M12 3 4 6v6q0 5 8 9 8-4 8-9V6Z'/><path d='M9.8 9a2.2 2.2 0 1 1 3.1 2L12 12v.7m0 2.8v.1'/>")
	modeIcon      = glyph("<path d='m3 7 9-4 9 4-9 4Zm0 5 9 4 9-4M3 17l9 4 9-4'/>")
	effortIcon    = glyph("<path d='M2 12h5l3-9 4 18 3-9h5'/>")
)

func permissionIcon(t *ui.Theme, value string) (*ui.SVG, ui.Color) {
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
				_, ink := permissionIcon(t, key)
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

func (s *configuration) worktrees(o inbox.Overview) []wire.Object {
	if s.original.ProjectID == "" || s.original.ID != "" {
		return nil
	}
	var trees []wire.Object
	for _, tree := range o.Worktrees {
		if tree["project"] == s.original.ProjectID && wire.String(tree, "id") != "" {
			trees = append(trees, tree)
		}
	}
	return trees
}

func treeTitle(tree wire.Object) (string, string) {
	name, branch := wire.String(tree, "name"), wire.String(tree, "branch")
	if name == "" {
		name = wire.String(tree, "path")
	}
	if tree["main"] == true {
		name = i18n.T("config_main_worktree")
	}
	if branch == "" {
		branch, name = name, ""
	}
	if branch == "" {
		branch = i18n.T("common_worktree")
	}
	return branch, name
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
				name := wire.String(cfg, "model")
				if name == "" {
					name = i18n.T("config_host_default")
				}
				row(c, i18n.T("common_model"), name, modelsIcon, func() { s.field = "model" })
				if len(wire.Efforts(s.model)) > 0 {
					value := wire.EffortLabel(cfg["effort"])
					if value == "default" || value == "" {
						value = i18n.T("common_default")
					}
					line(c, 16)
					row(c, i18n.T("config_reasoning_level"), value, effortIcon, func() { s.field = "effort" })
				}
				for i, f := range wire.Objects(sdk.ObjectAt(s.model, "capabilities"), "features") {
					id := wire.String(f, "id")
					options := wire.Objects(f, "options")
					if id == "" || len(options) == 0 {
						continue
					}
					title := wire.String(f, "name")
					if title == "" {
						title = id
					}
					value := wire.String(sdk.ObjectAt(cfg, "features"), id)
					if value == "" {
						value = i18n.T("common_default")
					}
					line(c, 16)
					ui.Box(c.Key(i)).Children(func() {
						row(c, title, value, appearance, func() { s.field = "feature"; s.feature = id; s.options = options })
					})
				}
				if s.scope != inbox.PermissionWorkspace {
					if s.scope == inbox.PermissionDirectory {
						line(c, 16)
						row(c, i18n.T("common_permissions"), permissionName(wire.String(cfg, "permission")), shieldIcon, func() { s.field = "permission" })
					}
					return
				}
				value := s.label(s.mode)
				if s.loading && s.unavailable {
					value = i18n.T("common_loading")
				} else if s.unavailable {
					value = i18n.T("config_unavailable")
				}
				line(c, 16)
				row(c, i18n.T("config_mode"), value, modeIcon, func() {
					if a.demo == nil {
						a.loadModes(s, true)
					}
					if !s.unavailable {
						s.field = "mode"
					}
				})
			})
			if s.scope != inbox.PermissionWorkspace {
				return
			}
			viewport.Card(c).Padding(16, 0, 4, 0).Children(func() {
				label(c, i18n.T("config_workspace"), 14, t.TextMuted).PaddingX(16).MarginBottom(4)
				row(c, i18n.T("common_permissions"), permissionName(wire.String(cfg, "permission")), shieldIcon, func() { s.field = "permission" })
				if trees := s.worktrees(a.overview); len(trees) > 0 {
					current := i18n.T("common_choose")
					for _, tree := range trees {
						if tree["id"] == s.tree {
							current, _ = treeTitle(tree)
							break
						}
					}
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

func (a *app) pickModel(s *configuration, p, m wire.Object) {
	cfg := s.value
	chosen := cfg["provider"] == p["id"] && cfg["model"] == m["id"]
	if !chosen {
		cfg["provider"], cfg["model"], cfg["credential"] = p["id"], m["id"], p["credential"]
		delete(cfg, "features")
		cfg["effort"] = m["default_effort"]
		if cfg["effort"] == nil {
			cfg["effort"] = "default"
		}
		s.model = m
		if a.demo == nil && a.thread != nil && a.thread.cfg == s && a.client != nil && a.overview.Connected && p["api"] != "plugin" {
			client, owner := a.client, a.thread.ctx
			hint := wire.Object{"provider": p["id"], "model": m["id"]}
			go func() {
				ctx, cancel := context.WithTimeout(owner, 3*time.Second)
				defer cancel()
				_, _ = client.Command(ctx, wire.Object{"kind": "preconnect_model", "data": hint})
			}()
		}
		if s.shortcut == "" && a.demo == nil && s.scope == inbox.PermissionWorkspace {
			a.projectModes(s, false)
		}
	}
	a.pickedConfiguration(s, chosen)
}

// A host default changes only the model. Keep the chat's own mode,
// permissions, and unrelated options intact.
func (s *configuration) loadModels(o inbox.Overview) {
	s.models, s.host = inbox.EnabledModels(o.Providers), nil
	// The sheet sizes to its visible rows, with one heading per channel.
	s.modelHeight = 0
	for i, m := range s.models {
		if m.Matches(o.Defaults) {
			s.host = &s.models[i]
		}
		if i == 0 || s.models[i-1].Provider["id"] != m.Provider["id"] {
			s.modelHeight += 44
		} else {
			s.modelHeight++
		}
		s.modelHeight += 58
	}
	if s.host != nil {
		s.modelHeight += 58
	} else {
		s.modelHeight = max(58, s.modelHeight-18)
	}
}

func (a *app) modelChoices(c *ui.Context, s *configuration) {
	if len(s.models) == 0 {
		hint(c, i18n.T("config_add_channel_hint"))
		return
	}
	var initial func(*ui.Context)
	if s.host != nil {
		m := *s.host
		initial = func(c *ui.Context) {
			card(c, func() {
				choice(c, "host-default", i18n.T("config_host_default"), "", s.value["model"] == "", func() { a.pickModel(s, m.Provider, m.Model) }, modelsIcon)
			})
		}
	}
	form.ModelList(c.Key("model"), s.models, initial, func(c *ui.Context, m inbox.ModelOption) {
		id := wire.String(m.Model, "id")
		choice(c, wire.String(m.Provider, "id")+"/"+id, id, "", m.Matches(s.value), func() { a.pickModel(s, m.Provider, m.Model) }, modelsIcon)
	})
}

func (a *app) chooseValue(c *ui.Context, s *configuration) {
	cfg := s.value
	card(c, func() {
		switch s.field {
		case "mode":
			for i, key := range append([]string{"code", "plan", "flagship"}, s.available...) {
				if i > 0 {
					line(c, 16)
				}
				var description string
				switch key {
				case "code":
					description = i18n.T("config_execute_hint")
				case "plan":
					description = i18n.T("config_plan_hint")
				case "flagship":
					description = i18n.T("config_flagship_hint")
				}
				choice(c, key, s.label(key), description, s.mode == key, func() {
					if a.demo != nil {
						cfg["mode"] = key
					} else {
						a.projectModes(s, false)
						if s.unavailable {
							a.thread.issue = i18n.T("config_mode_unavailable")
							return
						}
						updated, err := sdk.ChooseMode(cfg, s.modes, key)
						if err != nil {
							a.thread.issue = i18n.T("config_mode_unavailable")
							return
						}
						s.value = updated
					}
					s.mode, s.field = key, ""
				})
			}
		case "permission":
			description := map[string]string{
				"ask":     i18n.T("config_ask_hint"),
				"smart":   i18n.T("config_smart_hint"),
				"project": i18n.T("config_project_hint"),
				"full":    i18n.T("config_unrestricted_hint"),
			}
			for i, key := range permissionValues(s.scope) {
				if i > 0 {
					line(c, 16)
				}
				var symbols []*ui.SVG
				if s.shortcut != "" {
					symbol, _ := permissionIcon(c.Theme(), key)
					symbols = append(symbols, symbol)
				}
				choice(c, key, permissionName(key), description[key], cfg["permission"] == key, func() {
					unchanged := cfg["permission"] == key
					if !unchanged && key == "full" {
						s.field = "confirm"
						return
					}
					cfg["permission"] = key
					a.pickedConfiguration(s, unchanged)
				}, symbols...)
			}
		case "effort":
			choice(c, "default", i18n.T("common_default"), i18n.T("config_model_default_hint"), cfg["effort"] == "default", func() { cfg["effort"] = "default"; s.field = "" })
			level := wire.EffortLabel(cfg["effort"])
			for _, e := range wire.Efforts(s.model) {
				line(c, 16)
				choice(c, e.Label, e.Label, "", level == e.Label, func() { cfg["effort"] = e.Value; s.field = "" })
			}
		case "worktree":
			for i, tree := range s.worktrees(a.overview) {
				if i > 0 {
					line(c, 16)
				}
				id := wire.String(tree, "id")
				name, sub := treeTitle(tree)
				choice(c, id, name, sub, s.tree == id, func() { s.tree = id; s.field = "" })
			}
		case "feature":
			for _, option := range append([]wire.Object{{"id": "", "name": i18n.T("common_default")}}, s.options...) {
				value, name := wire.String(option, "id"), wire.String(option, "name")
				if name == "" {
					name = value
				}
				choice(c, "feature:"+value, name, "", wire.String(sdk.ObjectAt(cfg, "features"), s.feature) == value, func() {
					features := maps.Clone(sdk.ObjectAt(cfg, "features"))
					if features == nil {
						features = wire.Object{}
					}
					if value == "" {
						delete(features, s.feature)
					} else {
						features[s.feature] = value
					}
					cfg["features"] = features
					s.field = ""
				})
			}
		}
	})
}

// Commit quick choices once, from the tap event. Rendering the sheet again
// (e.g. while animating or handling a failed write) must never submit a change.
func (a *app) pickedConfiguration(s *configuration, unchanged bool) {
	s.field = ""
	if s.shortcut == "" || a.thread.cfg != s {
		return
	}
	if unchanged {
		a.thread.leaveMenu()
		return
	}
	a.saveConfiguration(s)
}

func (a *app) saveConfiguration(s *configuration) {
	th := a.thread
	if th.cfg != s || th.locked() || s.field != "" {
		return
	}
	if s.scope != a.permissionScope(a.currentChat()) || !slices.Contains(permissionValues(s.scope), wire.String(s.value, "permission")) {
		th.issue = i18n.T("config_permissions_changed")
		return
	}
	if s.original.ID == "" || a.demo != nil {
		th.config, th.worktree = s.value, s.tree
		if a.demo != nil {
			for i, v := range a.overview.Chats {
				if v.ID == s.original.ID {
					a.overview.Chats[i].Config = s.value
				}
			}
		}
		th.leaveMenu()
		return
	}
	ch := s.original
	a.chatAction("set_session_config", wire.Object{"session": ch.ID, "expected_revision": ch.Revision(), "config": maps.Clone(s.value)}, func(_ wire.Object) {
		if th.cfg == s {
			th.leaveMenu()
		}
	})
}

func (a *app) valueSheet(c *ui.Context, s *configuration) {
	th, t := a.thread, c.Theme()
	if s.field == "confirm" {
		a.chatDrawer(c.Key("confirm"), i18n.T("config_enable_full_access"), 126, func() {
			accessNotice(c)
			drawerActions(c, i18n.T("config_enable_confirm"), true, a.back, func() {
				if th.cfg != s || th.locked() || s.field != "confirm" {
					return
				}
				s.value["permission"] = "full"
				a.pickedConfiguration(s, false)
			})
		})
		return
	}
	field := s.field
	if field == "" {
		field = s.shortcut
	}
	title, height := s.feature, len(s.options)*56+62
	switch field {
	case "model":
		title = i18n.T("common_model")
		if s.shortcut != "" {
			title = i18n.T("config_switch_model")
		}
		if s.models == nil {
			s.loadModels(a.overview)
		}
		height = s.modelHeight + 6
		if len(s.models) > 0 {
			height += 54
		}
	case "permission":
		title, height = i18n.T("common_permissions"), len(permissionValues(s.scope))*71+6
	case "mode":
		title, height = i18n.T("config_mode"), 3*71+len(s.available)*56+6
	case "worktree":
		title, height = i18n.T("common_worktree"), len(s.worktrees(a.overview))*71+6
	case "effort":
		title, height = i18n.T("config_reasoning_level"), len(wire.Efforts(s.model))*56+77
	}
	if s.shortcut != "" {
		height += 50
	}
	if s.field == "" {
		height = 134
	}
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
				s.field, s.shortcut, th.menu = "", "", "config"
				if a.demo == nil && s.scope == inbox.PermissionWorkspace {
					a.loadModes(s, false)
				}
			}).Children(func() { label(c, link, 15, t.Accent); icon(c, arrow, 16, t.Accent) })
		}
	})
}
