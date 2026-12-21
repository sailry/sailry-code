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
	if index < -1 || index >= len(h.Env) || !variable.MatchString(key) || reservedVariable(key) || strings.ContainsRune(value, 0) {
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
