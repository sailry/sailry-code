//go:build !mygo1

package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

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
