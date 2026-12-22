package desktop

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var testCatalog = i18n.New(Locales)

func checkTerminalBindings(t *testing.T, v *ui.Tester) {
	t.Helper()
	if len(v.Untracked())+len(v.OwnedWrites())+len(v.StaticEffects())+len(v.StoreWrites())+len(v.DisposedMemos()) != 0 {
		t.Errorf("untracked=%v owned=%v static=%v stores=%v disposed=%v", v.Untracked(), v.OwnedWrites(), v.StaticEffects(), v.StoreWrites(), v.DisposedMemos())
	}
}

// The terminal's font is chosen among the default and the system's
// monospaced families; a saved family the system does not list stays the
// choice shown.
func TestTerminalFontOptions(t *testing.T) {
	state := settings.New()
	m := state.Model
	m.Font = "No Such Mono"
	var options []string
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		ui.Dynamic(func() {
			options = nil
			for _, o := range fontOptions(c, m.Font) {
				options = append(options, o.Value)
			}
			Page().Render(c, state)
		})
	}, 900, 900, ui.TesterOptions{})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	if len(options) < 2 || options[0] != "" || options[len(options)-1] != "No Such Mono" {
		t.Fatalf("font options = %q", options)
	}
	mono := map[string]bool{}
	for _, f := range ui.FontFamilies() {
		mono[f.Name] = f.Monospaced
	}
	for _, name := range options[1 : len(options)-1] {
		if !mono[name] {
			t.Errorf("%q is offered but is not a monospaced system family", name)
		}
	}
	if !tt.HasText("No Such Mono") {
		t.Errorf("the select does not show the saved font: %q", tt.Texts())
	}
	m.Font = "Another Custom Mono"
	terminalPageState(state).publish(m)
	tt.Frame()
	if !tt.HasText(m.Font) {
		t.Fatalf("updated custom font missing: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Font"); ok {
		t.Error("the font is still typed in a text field")
	}
}

func TestTerminalVariableDraft(t *testing.T) {
	h := settings.TerminalHost{Env: []settings.EnvVar{{Key: "EDITOR", Value: "vi"}}}
	for _, c := range []struct {
		index      int
		key, val   string
		want       string
		wantLength int
	}{
		{-1, "1X", "v", "terminal_variable_invalid", 1},
		{-1, "EDITOR", "v", "terminal_variable_duplicate", 1},
		{0, " EDITOR ", "v", "", 1},
		{-1, "PATH_2", "v", "", 2},
		{-1, "NUL_VAR", "bad\x00val", "terminal_variable_invalid", 2},
		{-1, "HUGE_VAR", strings.Repeat("a", maxTerminalEnvBytes), "terminal_variable_invalid", 2},
	} {
		if got := setVariable(&h, c.index, c.key, c.val); got != c.want || len(h.Env) != c.wantLength {
			t.Errorf("%+v: %q %d", c.key, got, len(h.Env))
		}
	}
}

func TestTerminalSettingsStayOnDesktopWhenExecutorIsConnected(t *testing.T) {
	state := settings.NewLive()
	state.Shells = []settings.Shell{{}}
	page := Page()
	state.SetNativePages([]settings.NativePage{page})
	state.Open(page.Section)
	state.ProviderActions.Hosts = func() []settings.ProviderHost {
		return []settings.ProviderHost{
			{Node: "local", Local: true, Connected: true},
			{Node: "remote", Name: "Remote", Connected: true},
		}
	}
	tester := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		theme.Apply(c, "", theme.Dark)
		settings.Page(c, state, settings.Look{})
	}, 940, 700)
	t.Cleanup(tester.Close)
	defer checkTerminalBindings(t, tester)
	for _, lang := range []string{"en", "zh-CN"} {
		tester.SetLocale(lang)
		tester.Frame()
		if sites := tester.OwnedWrites(); len(sites) > 0 {
			t.Fatalf("terminal settings wrote signals while mounting: %v", sites)
		}
		if !tester.HasText(testCatalog.In(lang, "terminal_shell_default")) {
			t.Fatalf("default shell did not follow %s: %q", lang, tester.Texts())
		}
		paste, ok := tester.AccessByRole(ui.RoleSwitch, testCatalog.In(lang, "settings_paste_protection"))
		if !ok || paste.Checked != state.PasteProtection {
			t.Fatalf("%s paste protection did not reflect the initial preference: %+v", lang, paste)
		}
		_, titled := tester.AccessByRole(ui.RoleText, testCatalog.In(lang, string(page.Section)))
		_, described := tester.AccessByRole(ui.RoleText, testCatalog.In(lang, string(page.Section)+"_description"))
		_, selectable := tester.AccessByRole(ui.RoleMenuButton, testCatalog.In(lang, "project_host"))
		if !titled || !described || selectable {
			t.Fatalf("%s %s desktop settings header: %q", lang, page.Section, tester.Texts())
		}
	}
}

func TestTerminalVariableDialog(t *testing.T) {
	state := settings.New()
	state.Host.Draft.Env, state.Host.Saved.Env = nil, nil
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, testCatalog)
		theme.Apply(c, "", theme.Dark)
		ui.Dynamic(func() { Page().Render(c, state) })
	}, 900, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tester.Close)
	defer checkTerminalBindings(t, tester)
	tester.SetLocale("en")
	click := func(label string) {
		t.Helper()
		tester.Frame()
		tester.Advance(time.Second)
		tester.Frame()
		button, ok := tester.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("no %q button: %q", label, tester.Texts())
		}
		tester.ClickAt(ui.Point{X: button.Bounds.X + button.Bounds.W/2, Y: button.Bounds.Y + button.Bounds.H/2})
		tester.Frame()
	}
	click(i18n.In("en", "settings_add"))
	editor := state.Model.TerminalEnvEditor()
	if !editor.Open || editor.Index != -1 {
		t.Fatalf("Add did not open a new variable draft: %+v", editor)
	}
	for _, field := range []struct{ key, value string }{{"terminal_variable", "SAILRY_TEST"}, {"terminal_value", "blocked"}} {
		if err := tester.Click(testCatalog.In("en", field.key)); err != nil {
			t.Fatal(err)
		}
		tester.Type(field.value[:2])
		tester.Frame()
		start := len(tester.Remakes())
		for range 3 {
			state.Shells = slices.Clone(state.Shells)
			terminalPageState(state).publish(state.Model)
			state.Refresh()
			tester.Frame()
		}
		for _, r := range tester.Remakes()[start:] {
			if r.Remade() {
				t.Fatalf("terminal draft rebuilt while typing: %+v", r)
			}
		}
		tester.Type(field.value[2:])
		tester.Frame()
	}
	if editor.Key != "SAILRY_TEST" || editor.Value != "blocked" {
		t.Fatalf("typed draft: %+v", editor)
	}
	click(i18n.In("en", "settings_save"))
	if !editor.Open || len(state.Host.Draft.Env) != 0 {
		t.Fatal("a reserved variable was saved or its invalid draft was discarded")
	}
	editor.Key, editor.Value = "EDITOR", "fixture-editor"
	click(i18n.In("en", "settings_save"))
	if editor.Open || len(state.Host.Saved.Env) != 1 || state.Host.Saved.Env[0].Value != "fixture-editor" {
		t.Fatalf("valid variable was not saved: editor %+v, host %+v", editor, state.Host)
	}
	click(i18n.In("en", "settings_edit"))
	editor.Value = "replacement"
	original := state.Host.Draft.Env[0]
	state.Host.Draft.Env = nil
	terminalPageState(state).publish(state.Model)
	click(i18n.In("en", "settings_save"))
	if !editor.Open || len(state.Host.Draft.Env) != 0 || editor.Value != "replacement" {
		t.Fatal("a stale editor resurrected a deleted variable or lost its draft")
	}
	other := settings.EnvVar{Key: "OTHER", Value: "keep"}
	state.Host.Draft.Env = []settings.EnvVar{other, original}
	terminalPageState(state).publish(state.Model)
	click(i18n.In("en", "settings_save"))
	if editor.Open || state.Host.Saved.Env[0] != other || state.Host.Saved.Env[1].Value != "replacement" {
		t.Fatalf("reordered draft edited the wrong row: %+v", state.Host)
	}
	state.Host.Draft.Env = state.Host.Draft.Env[1:]
	terminalPageState(state).publish(state.Model)
	click(i18n.In("en", "settings_delete"))
	if len(state.Host.Draft.Env) != 0 || len(state.Host.Saved.Env) != 0 {
		t.Fatalf("Delete did not save the removal: %+v", state.Host)
	}
}
