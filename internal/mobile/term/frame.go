package term

import (
	"fmt"
	"github.com/sailry/sailry-code/internal/mobile/viewport"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

var consoleIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linejoin='round' stroke-linecap='round'><rect x='2' y='3' width='20' height='18' rx='4'/><path d='m6 8 3 3-3 3m6 2h5'/></svg>"))
var hostIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.75' stroke-linecap='round'><rect x='2' y='3' width='20' height='14' rx='3'/><path d='M12 17v4m-4 0h8'/></svg>"))
var keyboardIcon = ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round'><rect x='2' y='5' width='20' height='14' rx='3'/><path d='M6 9h.1M10 9h.1M14 9h.1M18 9h.1M6 12h.1M10 12h.1M14 12h.1M18 12h.1M9 15h6'/></svg>"))

func terminalIcon(d string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.8' stroke-linecap='round' stroke-linejoin='round'><path d='" + d + "'/></svg>"))
}

var (
	copyIcon         = viewport.CopyIcon
	promptIcon       = terminalIcon("M4 5l7 7-7 7m9 0h7")
	shieldIcon       = terminalIcon("M12 3l8 3v6c0 4-3 7-8 9-5-2-8-5-8-9V6L12 3ZM9 12l2 2 4-4")
	disconnectedIcon = terminalIcon("M3 3l18 18M2 8l3-2m4-1c5-1 9 0 13 3M5 12q2-2 4-2m4 0q4 .5 6 2M8 16q4-3 8 0m-4 4h.2")
)

func (v *View) statusBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(46).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, consoleIcon).Size(20, 20).TextColor(t.Text)
		name := v.project
		if name == "" {
			name = i18n.T("chat_terminal")
		}
		ui.Text(c, name).SingleLine().Ellipsis("…").FontSize(15).TextColor(t.Text).Shrink(1).MinWidth(0)
		if v.sample != nil {
			ui.Text(c, "zsh").FontSize(14).TextColor(t.TextMuted)
		}
		ui.Box(c).Grow(1)
		status, ink := i18n.T("file_read_only"), t.TextMuted
		switch {
		case v.controls():
			status, ink = i18n.T("terminal_in_control"), t.Success
		case v.ended:
			status = i18n.T("terminal_ended")
		case v.retry:
			status, ink = i18n.T("terminal_disconnected"), t.Warning
		case v.claiming:
			status = i18n.T("terminal_claim_status")
		case !v.connected && v.client != nil:
			status = i18n.T("terminal_connecting")
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(4, 10).Background(ink.Alpha(.1)).Radius(11).Children(func() {
			if v.controls() || v.retry {
				ui.Box(c).Size(7, 7).Radius(4).Background(ink)
			} else if v.connected && !v.ended {
				ui.Icon(c, shieldIcon).Size(15, 15).TextColor(ink)
			}
			ui.Text(c, status).SingleLine().FontSize(14).TextColor(ink)
		})
	})
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(t.TextMuted.Alpha(.14)).MarginBottom(2)
}
func (v *View) screenBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Height(40).Shrink(0).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
		mark, host := hostIcon, v.computer
		if v.retry {
			mark = disconnectedIcon
			if !v.disconnected.IsZero() {
				host = i18n.With("terminal_last_connected", "time", v.disconnected.Format("15:04"))
			}
		}
		ui.Icon(c, mark).Size(17, 17).TextColor(t.TextMuted)
		ui.Text(c, host).SingleLine().Ellipsis("…").Grow(1).Basis(0).FontSize(14).TextColor(t.TextMuted)
		if v.screen.vt != nil {
			ui.Text(c, fmt.Sprintf("%d × %d", v.screen.cols, v.screen.rows)).FontSize(14).TextColor(t.TextMuted)
		}
	})
}

// HeaderAction exposes the keyboard toggle only while this page holds the
// current terminal lease. The grid consumes focus requests in Draw.
func (v *View) HeaderAction(c *ui.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.controls() {
		ui.Box(c).Width(44)
		return
	}
	t := c.Theme()
	key := ui.Box(c).Size(44, 44).Radius(22).Center().Background(t.Surface.Alpha(.82)).Border(1, t.Text.Alpha(.055)).
		Focusable().FocusRing(false).Role(ui.RoleButton).Label(i18n.T("terminal_keyboard")).Disabled(v.paste != "")
	if key.KeepFocus().Clicked() {
		if c.FocusTakesText() {
			key.Focus()
		} else {
			v.focus = true
		}
	}
	key.Children(func() { ui.Icon(c, keyboardIcon).Size(21, 21).TextColor(t.Text) })
}
