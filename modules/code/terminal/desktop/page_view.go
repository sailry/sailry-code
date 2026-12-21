package desktop

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/settings"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The model is shared with the Node runtime. Keep each window's projections
// separate so a save or a Node switch does not replace the display controls.
type terminalPage struct {
	env                         *ui.Signal[[]settings.EnvVar]
	locked, busy, editor, paste *ui.Signal[bool]
	shell                       *ui.Signal[int]
	shells                      *ui.Signal[[]settings.Shell]
	size                        *ui.Signal[float64]
	font                        *ui.Signal[string]
	preferencesChanged          func()
	original                    settings.EnvVar
}

func (p *terminalPage) notifyPreferences() {
	if p.preferencesChanged != nil {
		p.preferencesChanged()
	}
}

func sameShells(a, b []settings.Shell) bool {
	return slices.EqualFunc(a, b, func(x, y settings.Shell) bool {
		return x.Path == y.Path && slices.Equal(x.Args, y.Args)
	})
}

func terminalPageState(s *settings.State) *terminalPage {
	return s.NativePageState(settings.Terminal, func() any {
		m := s.Model
		return &terminalPage{
			env:    ui.NewSignalFunc(m.Host.Draft.Env, slices.Equal[[]settings.EnvVar]),
			locked: ui.NewSignal(m.Host.Pending || m.Live && m.SaveTerminal == nil),
			busy:   ui.NewSignal(m.Live && m.Host.Pending),
			editor: ui.NewSignal(m.TerminalEnvEditor().Open),
			shell:  ui.NewSignal(m.Host.Draft.Shell),
			shells: ui.NewSignalFunc(m.Shells, sameShells),
			paste:  ui.NewSignal(m.PasteProtection),
			size:   ui.NewSignal(float64(int(m.FontSize + 0.5))),
			font:   ui.NewSignal(m.Font),
		}
	}).(*terminalPage)
}

func (p *terminalPage) publish(m *settings.Model) {
	p.locked.Set(m.Host.Pending || m.Live && m.SaveTerminal == nil)
	p.busy.Set(m.Live && m.Host.Pending)
	p.env.Set(m.Host.Draft.Env)
	p.shell.Set(m.Host.Draft.Shell)
	p.shells.Set(m.Shells)
	p.editor.Set(m.TerminalEnvEditor().Open)
	p.paste.Set(m.PasteProtection)
	p.size.Set(float64(int(m.FontSize + 0.5)))
	p.font.Set(m.Font)
}

func render(c *ui.Context, s *settings.State) {
	p := terminalPageState(s)
	m := s.Model
	p.hostSettings(c, m)
	kit.Group(c, "input", i18n.T(c, "terminal_input"), "", nil, func() {
		kit.Card(c, func() {
			kit.SwitchRow(c, "paste", i18n.T(c, "settings_paste_protection"), i18n.T(c, "settings_paste_description"), p.paste)
			ui.Watch(p.paste.Get, func(v, _ bool) {
				if m.PasteProtection != v {
					m.PasteProtection = v
					p.notifyPreferences()
				}
			})
		})
	})
	kit.Group(c, "display", i18n.T(c, "settings_terminal_display"), "", nil, func() {
		kit.Card(c, func() {
			sizeTitle := i18n.T(c, "settings_font_size")
			kit.WideRow(c, "size", sizeTitle, "", func() {
				ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
					ui.Slider(p.size, 8, 32).Key("slider").Step(1).Label(sizeTitle).Style(style.Grow(1)).OnChange(func() {
						m.FontSize = float64(int(p.size.Peek() + 0.5))
						p.size.Set(m.FontSize)
						p.notifyPreferences()
					})
					ui.Text(func() string { return strconv.Itoa(int(p.size.Get())) }).Style(style.FontSize(kit.RowFont), style.FontFeatures("tnum"), style.Width(24), style.TextAlign(style.End), style.TextColor(func() style.Color { return theme.Foreground(c) }))
				})
			})
			fontTitle := i18n.T(c, "settings_font_family")
			kit.WideRow(c, "font", fontTitle, "", func() {
				ui.Dynamic(func() {
					kit.SelectField(c, "terminal-font", p.font, kit.SelectProps{Label: fontTitle, Options: fontOptions(c, p.font.Get())}).Style(style.Width(style.Fill), style.MinWidth(0))
				})
				ui.Watch(p.font.Get, func(v, _ string) {
					if m.Font != v {
						m.Font = v
						p.notifyPreferences()
					}
				})
			})
		})
	})
}

func (p *terminalPage) hostSettings(c *ui.Context, m *settings.Model) {
	h, e := &m.Host, m.TerminalEnvEditor()
	save := func() {
		saveTerminal(c, m)
		p.publish(m)
	}
	edit := func(index int, key, value string) {
		p.original = settings.EnvVar{Key: key, Value: value}
		*e = settings.TerminalEnvEditor{Open: true, Index: index, Key: key, Value: value}
		p.editor.Set(true)
	}
	kit.Group(c, "environment", i18n.T(c, "terminal_environment"), "", func() {
		ui.Dynamic(func() {
			kit.PrimaryBusy(c, i18n.T(c, "settings_add"), p.locked.Get(), p.busy.Get()).Key("add").OnClick(func() { edit(-1, "", "") })
		})
	}, func() {
		ui.Dynamic(func() {
			env := p.env.Get()
			if len(env) == 0 {
				kit.Result(c, kit.ResultProps{Icon: icons.Inbox, Title: i18n.T(c, "settings_empty"), Card: true})
				return
			}
			kit.Card(c, func() {
				for i, v := range env {
					kit.Entry(c, v.Key, func() { kit.Record(c, v.Key, v.Value) }, nil, func() {
						kit.Action(c, icons.Settings2, i18n.T(c, "settings_edit"), false).Key("edit").Disabled(p.locked.Get).OnClick(func() { edit(i, v.Key, v.Value) })
						kit.Action(c, icons.CircleX, i18n.T(c, "settings_delete"), false).Key("delete").Disabled(p.locked.Get).OnClick(func() {
							index := slices.Index(h.Draft.Env, v)
							if index < 0 || p.locked.Peek() {
								kit.Toast(c, kit.Conflict, i18n.T(c, "workspace_changed"))
								return
							}
							h.Draft.Env = slices.Delete(slices.Clone(h.Draft.Env), index, index+1)
							save()
						})
					})
				}
			})
		})
	})
	kit.Group(c, "shell", i18n.T(c, "terminal_shell_group"), "", nil, func() {
		kit.Card(c, func() {
			title := i18n.T(c, "terminal_shell")
			kit.WideRow(c, "shell", title, "", func() {
				ui.Dynamic(func() {
					p.shell.Get()
					settings.Pick(c, "select", title, &h.Draft.Shell, shellTitles(c, p.shells.Get()), p.locked.Get()).OnChange(save)
				})
			})
		})
	})
	ui.Watch(p.editor.Get, func(open, _ bool) { e.Open = open })
	// Resolve labels in the settings page's tracked scope, before the modal mounts.
	addTitle, editTitle := i18n.T(c, "terminal_environment_add"), i18n.T(c, "settings_edit")
	cancelLabel, saveLabel := i18n.T(c, "settings_cancel"), i18n.T(c, "settings_save")
	fields := []struct {
		key, label, hint string
		value            *string
	}{
		{"terminal_variable", i18n.T(c, "terminal_variable"), i18n.T(c, "form_variable_hint"), &e.Key},
		{"terminal_value", i18n.T(c, "terminal_value"), i18n.T(c, "form_value_hint"), &e.Value},
	}
	kit.Dialog(c, p.editor, func(panel ui.Element) {
		title := addTitle
		if e.Index >= 0 {
			title = editTitle
		}
		panel.Key("env").Style(style.Width(func() float32 { return min(560, c.Size().Get().Width-48) })).Label(title)
		kit.DialogHeader(c, title)
		ui.ScrollView().Key("body").Style(style.Margin(-4), style.Padding(4), style.Grow(1), style.Shrink(1), style.Gap(16)).Children(func() {
			for _, f := range fields {
				kit.Field(c, f.key, f.label, "", func() {
					v := ui.NewSignal(*f.value)
					ui.TextInput(v).Key("input").Label(f.label).Placeholder(f.hint).Style(style.Width(style.Fill)).OnChange(func() { *f.value = v.Peek() })
				})
			}
		})
		kit.DialogFooter(c, func() {
			kit.Secondary(c, cancelLabel).Key("cancel").OnClick(func() { p.editor.Set(false) })
			kit.PrimaryBusy(c, saveLabel, false, false).Key("ok").OnClick(func() {
				draft := h.Draft
				draft.Env = slices.Clone(draft.Env)
				index := e.Index
				if index >= 0 {
					// The node may have reordered or replaced the rows while editing.
					index = slices.Index(draft.Env, p.original)
				}
				if p.locked.Peek() || (e.Index >= 0 && index < 0) {
					kit.Toast(c, kit.Conflict, i18n.T(c, "workspace_changed"))
					return
				}
				if problem := setVariable(&draft, index, e.Key, e.Value); problem != "" {
					kit.Toast(c, kit.Failed, i18n.T(c, problem))
					return
				}
				h.Draft = draft
				e.Open = false
				save()
			})
		})
	})
}
