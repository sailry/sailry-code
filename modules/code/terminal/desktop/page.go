package desktop

import (
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func Page() settings.NativePage {
	return settings.NativePage{
		Section: settings.Terminal,
		Group:   "settings_group_tools",
		Icon:    icons.Terminal,
		Order:   100,
		Render:  render,
	}
}

// variable is terminal::validate_key's rule: a letter or underscore, then
// letters, digits and underscores.
var variable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedVariables and reservedVariable are the names the Node keeps for
// itself and rejects in saved terminal settings, whatever their case.
var reservedVariables = []string{"TERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM", "COLORFGBG", "COLOR_SCHEME", "PWD", "VTE_VERSION", "BASH_ENV", "ENV", "ZDOTDIR", "IFS", "NODE_OPTIONS", "PERL5OPT", "PYTHONSTARTUP"}

func reservedVariable(key string) bool {
	upper := strings.ToUpper(key)
	for _, prefix := range []string{"SAILRY_", "DMUX_", "LD_", "DYLD_"} {
		if strings.HasPrefix(upper, prefix) {
			return true
		}
	}
	return strings.HasSuffix(upper, "_PRELOAD") || slices.Contains(reservedVariables, upper)
}

const maxTerminalEnvBytes = 64 * 1024

func sameVariableKey(left, right string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// setVariable saves an environment variable at index (-1 adds it): the
// i18n key of the problem, or "" once saved.
func setVariable(h *settings.TerminalHost, index int, key, value string) string {
	key = strings.TrimSpace(key)
	if !variable.MatchString(key) || reservedVariable(key) || strings.ContainsRune(value, 0) {
		return "terminal_variable_invalid"
	}
	total := len(key) + 1 + len(value)
	for i, e := range h.Env {
		if i == index {
			continue
		}
		if sameVariableKey(e.Key, key) {
			return "terminal_variable_duplicate"
		}
		total += len(e.Key) + 1 + len(e.Value)
	}
	if total > maxTerminalEnvBytes {
		return "terminal_variable_invalid"
	}
	if index < 0 {
		h.Env = append(h.Env, settings.EnvVar{Key: key, Value: value})
	} else {
		h.Env[index] = settings.EnvVar{Key: key, Value: value}
	}
	return ""
}

// render shows the host's environment and shell, paste protection, and the
// terminal's font.
func render(c *ui.Context, s *settings.State) {
	m := s.Model
	foreground := theme.Foreground(c)
	terminalHostSettings(c, m)
	kit.Group(c, "input", i18n.T(c, "terminal_input"), "", nil, func() {
		kit.Card(c, func() {
			kit.SwitchRow(c, "paste", i18n.T(c, "settings_paste_protection"), i18n.T(c, "settings_paste_description"), &m.PasteProtection)
		})
	})
	kit.Group(c, "display", i18n.T(c, "settings_terminal_display"), "", nil, func() {
		kit.Card(c, func() {
			title := i18n.T(c, "settings_font_size")
			kit.WideRow(c, "size", title, "", func() {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					// Whole sizes: the arrow keys move by one, not by a
					// hundredth of the range, which the rounding below undid.
					ui.Slider(c.Key("slider"), &m.FontSize, 8, 32).Step(1).Label(title).Grow(1)
					m.FontSize = float64(int(m.FontSize + 0.5))
					ui.Textf(c, "%d", int(m.FontSize)).FontSize(kit.RowFont).FontFeatures("tnum").Width(24).TextAlign(ui.End).TextColor(foreground)
				})
			})
			title = i18n.T(c, "settings_font_family")
			kit.WideRow(c, "font", title, "", func() {
				el, _ := kit.SelectField(c, "terminal-font", &m.Font, kit.SelectProps{Label: title, Options: fontOptions(c, m.Font)})
				el.FillWidth().MinWidth(0)
			})
		})
	})
}

func terminalHostSettings(c *ui.Context, m *settings.Model) {
	h := &m.Host
	e := m.TerminalEnvEditor()
	locked := h.Pending || m.Live && m.SaveTerminal == nil
	kit.Group(c, "environment", i18n.T(c, "terminal_environment"), "", func() {
		label := i18n.T(c, "settings_add")
		kit.PrimaryBusy(c.Key("add"), label, locked, m.Live && h.Pending).OnClick(func() {
			*e = settings.TerminalEnvEditor{Open: true, Index: -1}
		})
	}, func() {
		if len(h.Draft.Env) == 0 {
			kit.Result(c, kit.ResultProps{Icon: icons.Inbox, Title: i18n.T(c, "settings_empty"), Card: true})
			return
		}
		kit.Card(c, func() {
			for i, v := range h.Draft.Env {
				kit.Entry(c, v.Key, func() { kit.Record(c, v.Key, v.Value) }, nil, func() {
					kit.Action(c.Key("edit"), icons.Settings2, i18n.T(c, "settings_edit"), locked).OnClick(func() {
						*e = settings.TerminalEnvEditor{Open: true, Index: i, Key: v.Key, Value: v.Value}
					})
					kit.Action(c.Key("delete"), icons.CircleX, i18n.T(c, "settings_delete"), locked).OnClick(func() {
						h.Draft.Env = slices.Delete(slices.Clone(h.Draft.Env), i, i+1)
						saveTerminal(c, m)
					})
				})
			}
		})
	})
	kit.Group(c, "shell", i18n.T(c, "terminal_shell_group"), "", nil, func() {
		kit.Card(c, func() {
			names := shellTitles(c, m.Shells)
			title := i18n.T(c, "terminal_shell")
			kit.WideRow(c, "shell", title, "", func() {
				if settings.Pick(c, "select", title, &h.Draft.Shell, names, locked) {
					saveTerminal(c, m)
				}
			})
		})
	})
	titleKey := "terminal_environment_add"
	if e.Index >= 0 {
		titleKey = "settings_edit"
	}
	settings.DraftDialog(c, "env", &e.Open, titleKey, []settings.DraftField{
		{Label: "terminal_variable", Hint: "form_variable_hint", Value: &e.Key},
		{Label: "terminal_value", Hint: "form_value_hint", Value: &e.Value},
	}, func() string {
		draft := h.Draft
		draft.Env = slices.Clone(draft.Env)
		if problem := setVariable(&draft, e.Index, e.Key, e.Value); problem != "" {
			return problem
		}
		h.Draft = draft
		saveTerminal(c, m)
		return ""
	})
}

// saveTerminal saves the host's draft: the Node's command when live, the
// preview's commit otherwise.
func saveTerminal(c *ui.Context, m *settings.Model) {
	if !m.Live {
		settings.ReportTerminal(c, m.Host.Commit())
	} else if m.SaveTerminal != nil {
		m.SaveTerminal()
	}
}

// shellTitles names the shells of the select, which tells its options
// apart by name: a program whose name another shares shows its whole
// command.
func shellTitles(c *ui.Context, shells []settings.Shell) []string {
	names := make([]string, len(shells))
	seen := map[string]int{}
	for i, s := range shells {
		names[i] = shellTitle(c, s)
		seen[names[i]]++
	}
	for i, s := range shells {
		if seen[names[i]] > 1 {
			names[i] = strings.Join(append([]string{s.Path}, s.Args...), " ")
		}
	}
	return names
}

// shellTitle names a shell: the host's default, or the program's name.
func shellTitle(c *ui.Context, s settings.Shell) string {
	if s.Path == "" {
		return i18n.T(c, "terminal_shell_default")
	}
	return filepath.Base(s.Path)
}

var cachedMonoFonts = sync.OnceValue(func() []string {
	var mono []string
	for _, family := range ui.FontFamilies() {
		if family.Monospaced {
			mono = append(mono, family.Name)
		}
	}
	return mono
})

// fontOptions are the terminal's fonts: the default, then the system's
// monospaced families, and a saved family the system does not list, so
// that the choice still shows.
func fontOptions(c *ui.Context, saved string) []kit.SelectOption {
	options := []kit.SelectOption{{Value: "", Label: i18n.T(c, "settings_font_default")}}
	listed := saved == ""
	for _, name := range cachedMonoFonts() {
		options = append(options, kit.SelectOption{Value: name, Label: name})
		listed = listed || name == saved
	}
	if !listed {
		options = append(options, kit.SelectOption{Value: saved, Label: saved})
	}
	return options
}
