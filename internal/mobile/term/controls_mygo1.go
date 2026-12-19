//go:build mygo1

package term

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

func terminalButton(c *ui.Context, icon *ui.SVG, label string, primary bool, click func()) {
	colors := func() (s.Color, s.Color) {
		t := c.Theme()
		if primary {
			return viewport.Primary(t)
		}
		return t.Surface, t.Text
	}
	ink := func() s.Color { _, color := colors(); return color }
	ui.Row().Key(label).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), centered, s.Gap(6), s.Radius(16), s.Background(func() s.Color { bg, _ := colors(); return bg })).Role(ui.RoleButton).Label(label).Focusable().KeepFocus().OnClick(click).Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(s.Size(18), s.TextColor(ink), s.Shrink(0))
		}
		ui.Text(label).Style(s.FontSize(15), s.TextColor(ink), s.Shrink(1), singleLine)
	})
}

func (v *View) toolbar(c *ui.Context, grid ui.Element, state ui.Reader[panelState]) {
	ui.Row().Style(s.Height(48), s.Shrink(0), s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Show(func() bool {
			a := state.Get()
			return !a.ended && !a.retry && !a.connected && v.client != nil && a.issue == ""
		}, func() {
			ui.Text(i18n.T("common_connecting")).Style(s.Grow(1), s.Basis(0), s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		})
		ui.Show(func() bool { return state.Get().ready }, func() {
			terminalButton(c, copyIcon, i18n.T("terminal_copy_screen"), false, func() { v.mu.Lock(); defer v.mu.Unlock(); v.copyVisible(c, grid.Bounds()) })
		})
		ui.Show(func() bool { return state.Get().retry }, func() {
			terminalButton(c, nil, i18n.T("terminal_reconnect"), true, func() {
				v.mu.Lock()
				defer v.mu.Unlock()
				if v.retry && v.ctx.Err() == nil {
					v.retry = false
					v.issue = ""
					v.changed()
					go v.watch()
				}
			})
		}, func() {
			ui.Show(func() bool { a := state.Get(); return a.connected && !a.ended }, func() {
				terminalButton(c, promptIcon, i18n.T("terminal_take_control"), true, func() {
					v.mu.Lock()
					defer v.mu.Unlock()
					if v.sample != nil {
						if v.connected && !v.ended {
							v.lease = 1
							v.focus = true
							v.changed()
						}
					} else {
						v.enqueue("claim_terminal", object{})
					}
				})
			})
		})
	})
}

func (v *View) keyboard(c *ui.Context, grid ui.Element, state ui.Reader[panelState]) {
	viewport.Strip(c).Key("keys").Style(s.Height(44), s.Shrink(0), s.Width(s.Fill)).Children(func() {
		ui.Row().Style(s.Shrink(0), s.Gap(6), s.Align(s.Center)).Children(func() {
			button := func(label string, refocus bool, click func()) {
				b := ui.Button(label).Key(label).KeepFocus().Style(s.Height(44), s.MinWidth(44), s.Shrink(0), s.PaddingX(10), s.Radius(12), s.Background(s.Palette.Surface), s.BorderWidth(0)).Disabled(func() bool { return state.Get().paste != "" })
				if label == "Ctrl+C" {
					b.Style(s.TextColor(s.Palette.Danger), s.Background(func() s.Color { return c.Theme().Danger.Alpha(.1) }))
				}
				b.OnClick(func() {
					v.mu.Lock()
					if v.controls() && v.paste == "" {
						click()
						v.changed()
					}
					focus := refocus && v.controls() && v.paste == ""
					v.mu.Unlock()
					if focus {
						grid.Focus()
					}
				})
			}
			for _, k := range keys {
				button(k.label, true, func() {
					if v.composing == "" {
						v.key(k.code)
					}
				})
			}
			button(i18n.T("terminal_copy_screen"), false, func() { v.copyVisible(c, grid.Bounds()) })
			button(i18n.T("terminal_paste"), true, func() { v.pasteClipboard(c) })
		})
	})
}

func (v *View) confirmPaste(c *ui.Context, grid ui.Element, text string) {
	title := i18n.T("terminal_paste_into_terminal")
	cancel := func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.paste == text {
			v.paste = ""
			v.changed()
		}
	}
	preview := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	height := float32(194+22*min(11, strings.Count(preview, "\n")+1)) + c.SafeArea().Peek().Bottom
	viewport.Drawer(c, title, height/max(1, c.Size().Peek().Height), cancel, func() {
		viewport.DrawerHeader(c, title, "", cancel)
		ui.Text(i18n.T("terminal_paste_warning")).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		viewport.Frame(c).Children(func() {
			viewport.Surface(c, ui.ScrollView(), nil, 0).Style(s.Size(s.Fill)).Children(func() {
				ui.Text(preview).Style(s.Font("monospace"), s.FontSize(14), s.LineHeight(1.5), s.TextColor(s.Palette.Text), s.Width(s.Fill), s.Padding(12))
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Shrink(0), s.Gap(12)).Children(func() {
			terminalButton(c, nil, i18n.T("common_cancel"), false, cancel)
			terminalButton(c, nil, i18n.T("terminal_confirm_paste"), true, func() {
				v.mu.Lock()
				ok := v.controls() && v.paste == text
				if ok {
					v.submitText("paste", text)
					v.paste = ""
					v.changed()
				}
				v.mu.Unlock()
				if ok {
					grid.Focus()
				}
			})
		})
	})
}

func (v *View) claimScreen() {
	c := ui.Current()
	tint := func() s.Color { return c.Theme().Accent.Alpha(.09) }
	ui.Column().Style(s.Size(s.Fill), centered, s.Gap(14), s.PaddingBottom(90)).Children(func() {
		ui.Box().Style(s.Size(54), s.Radius(18), s.Background(tint), centered).Children(func() { ui.Icon(consoleIcon).Style(s.Size(26), s.TextColor(s.Palette.Accent)) })
		ui.Text(i18n.T("terminal_claim_progress")).Style(s.FontSize(16), s.TextColor(s.Palette.Text))
		ui.Button(i18n.T("common_cancel")).Style(s.Height(44), s.Radius(14), s.TextColor(s.Palette.Accent), s.Background(tint), s.BorderWidth(0)).OnClick(func() { v.Back() })
	})
}
