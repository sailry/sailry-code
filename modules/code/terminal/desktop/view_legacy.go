//go:build !mygo1

package desktop

import (
	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func terminalRGB(value ui.Color) protocol.TerminalRgb {
	return protocol.TerminalRgb{Red: value.R, Green: value.G, Blue: value.B}
}

type terminalViews map[string]bool

func (rt *terminalRuntime) frame(c *ui.Context) {
	clear(rt.views)
	rt.settingsFrame()
	rt.terminalsFrame(c)
}

// Immediate views read the current state at the next frame.
func (rt *terminalRuntime) publishTerminal(string) {}

func (rt *terminalRuntime) terminalView(c *ui.Context, id string) {
	if rt.views[id] {
		return
	}
	rt.terminalScreen(c, id)
}

func (rt *terminalRuntime) terminalPane(c *ui.Context, id string) {
	if rt.views == nil {
		rt.views = terminalViews{}
	}
	rt.views[id] = true
	rt.terminalScreen(c, id)
}

func (rt *terminalRuntime) terminalScreen(c *ui.Context, id string) {
	state := rt.ensureTerminal(id)
	if state != nil && state.reading {
		ui.Row(c.Key("attaching")).Fill().Center().Children(func() { kit.Loader(c, 20) })
		return
	}
	if state == nil || state.failed || state.terminal == nil {
		props := kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}
		if state != nil && state.failed {
			props.Extra = func() {
				kit.Secondary(c.Key("terminal-retry"), i18n.T(c, "chat_retry")).OnClick(func() { rt.retryLiveTerminal(id, state) })
			}
		}
		kit.Result(c, props).Grow(1).Justify(ui.Center)
		return
	}
	screen := myterminal.View(c, state.terminal).Grow(1).MinHeight(0).FillWidth()
	if rt.focus == id {
		screen.Focus()
		rt.focus = ""
	}
	rt.terminalControl(c, id, state)
	rt.terminalPasteDialog(c, id, state)
}

func (rt *terminalRuntime) terminalControl(c *ui.Context, id string, state *liveTerminal) {
	info := state.conn.current()
	if state.conn.controlling() || info.Status.Kind != "running" || info.Ssh != nil {
		return
	}
	if info.Owner == nil {
		if !state.claiming && state.claimed != info.Revision {
			rt.claimLiveTerminal(id, state)
		}
		return
	}
	palette := theme.Of(c)
	ui.Column(c.Key("terminal-control")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Background(palette.Background.Alpha(0.9)).Children(func() {
		kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "terminal_other_controller"), Extra: func() {
			takeLabel := i18n.T(c, "terminal_take_control")
			kit.Primary(c.Key("terminal-take-control"), takeLabel, state.claiming).OnClick(func() { rt.claimLiveTerminal(id, state) }).Children(func() {
				ui.Text(c, takeLabel).FontSize(kit.RowFont)
			})
		}})
	})
}

func (rt *terminalRuntime) terminalPasteDialog(c *ui.Context, id string, state *liveTerminal) {
	paste := rt.paste
	if paste == nil || paste.terminal != id {
		return
	}
	open := true
	if kit.AlertDialog(c.Key(paste), &open, i18n.T(c, "terminal_paste_confirm"), i18n.T(c, "terminal_paste_warning"),
		i18n.T(c, "settings_cancel"), i18n.T(c, "terminal_paste")) == 1 {
		rt.paste = nil
		state.terminal.PasteData(paste.data)
	}
	if !open {
		rt.paste = nil
	}
}

func (rt *terminalRuntime) drawEmbedded(view *ui.Context, mounted *embeddedTerminal, suspended bool, focus *string) ui.Element {
	display := rt.host.Display()
	if mounted.state.reading || mounted.state.terminal == nil {
		return ui.Row(view).Fill().Center().Children(func() { kit.Loader(view, 20) })
	}
	if display != mounted.display {
		mounted.state.terminal.SetFont(terminalFont(display))
		mounted.display = display
	}
	terminal := myterminal.View(view, mounted.state.terminal).Grow(1).MinHeight(0).FillWidth().Disabled(suspended)
	if !suspended && *focus == mounted.id.String() {
		terminal.Focus()
		*focus = ""
	}
	return terminal
}
