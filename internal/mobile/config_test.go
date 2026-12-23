package mobile

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	sdk "github.com/sailry/sailry-harness/sdk/mobile"
)

type modeReader struct {
	wire.Client
	read func(context.Context, string) (wire.Object, error)
}

func (m modeReader) Command(ctx context.Context, cmd wire.Object) (wire.Object, error) {
	if cmd["kind"] != "read_plugin" {
		return nil, errors.New("unexpected command")
	}
	return m.read(ctx, wire.String(sdk.ObjectAt(cmd, "data"), "name"))
}

func modeConfig() *configuration {
	return &configuration{value: wire.Object{
		"provider": "0a415537-b569-4609-82aa-9bd0153b75b9", "model": "model",
		"mode": "code", "permission": "ask", "effort": "default", "options": wire.Object{},
	}}
}

func modeSummary(name string) wire.Object {
	return wire.Object{"name": name, "enabled": true, "digest": "version", "revision": 1, "settings_revision": 2}
}

func modeReply(entry wire.Object) wire.Object {
	return wire.Object{"kind": "plugin", "data": wire.Object{
		"summary": entry, "extension": wire.Object{"scope": "host", "conversation_modes": []wire.Object{{
			"id": "review", "option": "mode", "instructions": "private prompt",
			"permissions": wire.Object{"write": false}, "display": wire.Object{"label": "Review"},
		}}},
	}}
}

func TestCachedModeLabelsFollowTheDeviceLanguage(t *testing.T) {
	defer i18n.Set("en")
	pkg := modeSummary("plugin")
	ext := sdk.ObjectAt(sdk.ObjectAt(modeReply(pkg), "data"), "extension")
	display := sdk.ObjectAt(wire.Objects(ext, "conversation_modes")[0], "display")
	display["locales"] = wire.Object{"en": "Review code", "zh-CN": "Alternate review"}
	s := modeConfig()
	s.modes = declarations(pkg, modeKey(pkg), ext)
	for _, tc := range []struct{ tag, label string }{
		{"en-US", "Review code"}, {"zh-Hans-CN", "Alternate review"}, {"en", "Review code"},
	} {
		i18n.Set(tc.tag)
		if got := s.label("plugin/review"); got != tc.label {
			t.Errorf("%s: got %q, want %q", tc.tag, got, tc.label)
		}
	}
	if sdk.ObjectAt(s.modes[0], "declaration")["id"] != "review" || display["label"] != "Review" {
		t.Fatal("cached declarations must retain the host ID and fallback")
	}
}

func TestModesAreLazyAndUseOnlyCurrentHostDeclarations(t *testing.T) {
	a := newApp()
	s := modeConfig()
	active, off, incompatible := modeSummary("active"), modeSummary("disabled"), modeSummary("future")
	off["enabled"] = false
	incompatible["compatibility"] = wire.Object{"kind": "requires_newer"}
	a.overview.Plugins = []wire.Object{active, off, incompatible}
	if missing := a.projectModes(s, false); len(missing) > 0 || s.unavailable || s.mode != "code" {
		t.Fatal("opening configuration should use known settings without a round-trip")
	}
	missing := a.projectModes(s, true)
	if !slices.Equal(missing, []modePackage{modeKey(active)}) {
		t.Fatalf("unexpected plugin reads: %v", missing)
	}
	client := modeReader{read: func(context.Context, string) (wire.Object, error) { return modeReply(active), nil }}
	ext := sdk.ObjectAt(sdk.ObjectAt(modeReply(active), "data"), "extension")
	if _, _, err := sdk.ModeChoices(s.value, declarations(active, modeKey(active), ext)); err != nil {
		t.Fatal(err)
	}
	a.modeCache = readModes(t.Context(), client, s.value, missing)
	a.loadModes(s, true)
	if s.loading || s.unavailable || !slices.Equal(s.available, []string{"active/review"}) {
		t.Fatalf("offline mode choices unavailable: %v", s.available)
	}
	if sdk.ObjectAt(s.modes[0], "declaration")["instructions"] != "" {
		t.Fatal("plugin instructions retained in mobile cache")
	}
	if missing = a.projectModes(modeConfig(), true); len(missing) > 0 {
		t.Fatal("a second chat refetched the same declarations")
	}
	active["settings_revision"] = 3
	if missing = a.projectModes(s, true); len(missing) != 1 || len(s.available) != 0 || len(a.modeCache) != 0 {
		t.Fatal("stale modes survived a settings update")
	}
	a.modeCache = readModes(t.Context(), client, s.value, missing)
	a.reset()
	if a.modeCache != nil {
		t.Fatal("declarations survived a change of host")
	}
}

func TestModeReadsAreBoundedAndFailuresAreIsolated(t *testing.T) {
	a, s := newApp(), modeConfig()
	for _, name := range []string{"first", "slow", "stale", "second", "desktop", "third"} {
		a.overview.Plugins = append(a.overview.Plugins, modeSummary(name))
	}
	var active, peak atomic.Int32
	release := make(chan struct{})
	started := make(chan struct{}, 6)
	client := modeReader{read: func(ctx context.Context, name string) (wire.Object, error) {
		n := active.Add(1)
		defer active.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		entry := modeSummary(name)
		switch name {
		case "slow":
			return nil, context.DeadlineExceeded
		case "stale":
			entry["revision"] = 5
		case "desktop":
			return wire.Object{"data": wire.Object{"summary": entry, "extension": wire.Object{"scope": "desktop"}}}, nil
		}
		return modeReply(entry), nil
	}}
	missing := a.projectModes(s, true)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan map[modePackage][]wire.Object, 1)
	go func() { done <- readModes(ctx, client, s.value, missing) }()
	for range 3 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("independent plugin requests ran serially")
		}
	}
	close(release)
	a.modeCache = <-done
	missing = a.projectModes(s, true)
	if peak.Load() != 3 || len(missing) != 2 || s.unavailable || !slices.Equal(s.available, []string{"first/review", "second/review", "third/review"}) {
		t.Fatalf("unexpected concurrency %d, choices %v, missing %v", peak.Load(), s.available, missing)
	}
}

func TestModeChangeClearsHistoricalSelectionWithoutChangingPermission(t *testing.T) {
	a, s := newApp(), modeConfig()
	plugin := modeSummary("past")
	plugin["enabled"] = false
	a.overview.Plugins = []wire.Object{plugin, modeSummary("unrelated")}
	s.value["mode"] = "plan"
	s.value["options"] = wire.Object{"past": wire.Object{"mode": "review", "other": "keep"}}
	missing := a.projectModes(s, false)
	if !s.unavailable || !slices.Equal(missing, []modePackage{modeKey(plugin)}) {
		t.Fatal("must identify an existing selection before replacing it")
	}
	client := modeReader{read: func(context.Context, string) (wire.Object, error) { return modeReply(plugin), nil }}
	maps.Copy(a.modeCache, readModes(t.Context(), client, s.value, missing))
	a.projectModes(s, false)
	if s.unavailable || s.mode != "past/review" {
		t.Fatalf("missing historical selection: %s", s.mode)
	}
	if _, err := sdk.ChooseMode(s.value, s.modes, "past/review"); err == nil {
		t.Fatal("disabled package was selectable")
	}
	cfg, err := sdk.ChooseMode(s.value, s.modes, "code")
	options := sdk.ObjectAt(sdk.ObjectAt(cfg, "options"), "past")
	if err != nil || options["mode"] != "" || options["other"] != "keep" || cfg["permission"] != "ask" {
		t.Fatal("switching back to built-in mode kept the plugin or changed unrelated settings")
	}
}

type preconnectClient struct {
	wire.Client
	commands chan wire.Object
}

func (c preconnectClient) Command(_ context.Context, cmd wire.Object) (wire.Object, error) {
	c.commands <- cmd
	return nil, errors.New("optional hint unsupported")
}

func TestPickModelPreconnect(t *testing.T) {
	client := preconnectClient{commands: make(chan wire.Object, 3)}
	s := modeConfig()
	a := &app{client: client, thread: &thread{ctx: t.Context(), cfg: s}}
	a.overview.Connected = true
	provider := wire.Object{"id": s.value["provider"], "credential": "private"}
	a.pickModel(s, provider, wire.Object{"id": "next"})
	select {
	case cmd := <-client.commands:
		data := sdk.ObjectAt(cmd, "data")
		if cmd["kind"] != "preconnect_model" || len(data) != 2 || data["provider"] != provider["id"] || data["model"] != "next" {
			t.Fatal(cmd)
		}
	case <-time.After(time.Second):
		t.Fatal("no preconnect after changing model")
	}
	if s.value["model"] != "next" {
		t.Fatal("optional hint changed the selection")
	}
}

func TestModelSearchSurvivesChannelMetadata(t *testing.T) {
	for _, quick := range []bool{true, false} {
		a, v := threadTester(t, -1)
		if quick {
			a.openConfiguration("model")
			a.changed()
		} else {
			a.configure()
			a.changed()
			v.Frame()
			tap(t, v, "Model")
		}
		v.Frame()
		v.Advance(time.Second)
		tap(t, v, "Search models")
		v.Type("mi")
		v.Compose("ni", 2)
		v.Advance(time.Second)
		before := len(v.Remakes())
		for i := range 5 {
			next := a.overview
			p := maps.Clone(next.Providers[0])
			p["revision"], p["credential"] = i+2, i
			models := slices.Clone(wire.Objects(p, "models"))
			models[1] = maps.Clone(models[1])
			models[1]["default_effort"] = "high"
			p["models"] = append(models, wire.Object{"id": "disabled", "enabled": false, "revision": i})
			next.Providers = []wire.Object{p}
			a.applyOverview(next)
			a.changed()
			v.Frame()
		}
		if !v.Focused("Search models") || v.HasText("Host default") || !v.HasText("gpt-5.4-mini") {
			t.Fatalf("metadata reset the active search (quick=%v): %v", quick, v.Texts())
		}
		for _, change := range v.Remakes()[before:] {
			if change.Remade() {
				t.Errorf("channel metadata replaced %d nodes at %s", change.Made, change.At)
			}
		}
		v.Type("ni")
		if input, ok := v.AccessNamed("Search models"); !ok || input.Value != "mini" {
			t.Fatalf("lost search composition: %q", input.Value)
		}
		tap(t, v, "gpt-5.4-mini")
		if !quick {
			tap(t, v, "Save")
		}
		cfg := a.configFor(a.currentChat())
		if cfg["model"] != "gpt-5.4-mini" || cfg["credential"] != 4 || cfg["effort"] != "high" {
			t.Fatal("selection did not use the latest credential and model settings")
		}
	}
}

func TestModelPickerRetainsDefaultAndTracksVisibleRows(t *testing.T) {
	a, v := threadTester(t, -1)
	// The composer displays the chat's own selection even when the host default moves.
	a.thread.config = maps.Clone(a.overview.Defaults)
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	before := len(v.Remakes())
	next := a.overview
	next.Defaults = maps.Clone(next.Defaults)
	next.Defaults["model"] = "gpt-5.4-mini"
	a.applyOverview(next)
	a.changed()
	v.Frame()
	for _, change := range v.Remakes()[before:] {
		if change.Remade() {
			t.Fatalf("default target replaced %d nodes at %s", change.Made, change.At)
		}
	}
	tap(t, v, "Host default")
	if a.configFor(a.currentChat())["model"] != "gpt-5.4-mini" {
		t.Fatal("default row applied a stale target")
	}
	a.openConfiguration("model")
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	p := maps.Clone(next.Providers[0])
	p["name"] = "New channel"
	p["models"] = []wire.Object{{"id": "replacement", "display_name": "Alias"}}
	next.Providers = []wire.Object{p}
	a.applyOverview(next)
	a.changed()
	v.Frame()
	v.Advance(time.Second)
	if v.HasText("Host default") || !v.HasText("New channel") || !v.HasText("replacement") {
		t.Fatal("catalog did not refresh", v.Texts())
	}
	tap(t, v, "Search models")
	v.Type("Alias")
	if !v.HasText("replacement") {
		t.Fatal("search retained the old labels")
	}
}
