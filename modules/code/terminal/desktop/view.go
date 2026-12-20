package desktop

import (
	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func terminalRGB(value style.Color) protocol.TerminalRgb {
	return protocol.TerminalRgb{Red: value.R, Green: value.G, Blue: value.B}
}

type terminalViews struct {
	byID    map[string]*terminalViewState
	display *ui.Signal[native.TerminalDisplay]
}

type terminalScreen struct {
	state           *liveTerminal
	terminal        *myterminal.Terminal
	reading, failed bool
}

type terminalControl struct {
	blocked, claiming, claim bool
}

// A terminal can be moved between the workspace and details. Only the active
// placement owns a grid; control and paste changes must not replace that grid.
type terminalViewState struct {
	refs    int
	panes   *ui.Signal[int]
	screen  *ui.Signal[terminalScreen]
	control *ui.Signal[terminalControl]
	focus   *ui.Signal[bool]
	paste   *ui.Signal[*terminalPaste]
}

func (rt *terminalRuntime) frame(c *ui.Context) {
	rt.settingsFrame()
	rt.terminalsFrame(c)
	if c != nil && rt.settingsVisible {
		s := rt.host.App.Settings
		page := terminalPageState(s)
		page.preferencesChanged = rt.host.App.Notify
		page.publish(s.Model)
	}
	if rt.views.display != nil {
		rt.views.display.Set(rt.display)
	}
	for id := range rt.views.byID {
		// A restored tab may have mounted before the Node's first snapshot.
		if _, known := rt.nodes[id]; known && rt.live[id] == nil {
			rt.ensureTerminal(id)
		}
		rt.publishTerminal(id)
	}
}

func (rt *terminalRuntime) terminalProjection(id string) (terminalScreen, terminalControl, *terminalPaste) {
	state := rt.live[id]
	screen := terminalScreen{state: state}
	var control terminalControl
	if state != nil {
		screen.terminal, screen.reading, screen.failed = state.terminal, state.reading, state.failed
		if conn := state.conn; conn != nil {
			info := conn.current()
			if info.Status.Kind == "running" && info.Ssh == nil {
				control.claiming = state.claiming
				if info.Owner == nil {
					control.claim = !state.claiming && state.claimed != info.Revision
				} else {
					control.blocked = *info.Owner != conn.self
				}
			}
		}
	}
	var paste *terminalPaste
	if rt.paste != nil && rt.paste.terminal == id {
		paste = rt.paste
	}
	return screen, control, paste
}

func (rt *terminalRuntime) publishTerminal(id string) {
	v := rt.views.byID[id]
	if v == nil {
		return
	}
	screen, control, paste := rt.terminalProjection(id)
	v.screen.Set(screen)
	v.control.Set(control)
	v.paste.Set(paste)
	v.focus.Set(rt.focus == id)
}

func (rt *terminalRuntime) terminalView(c *ui.Context, id string) {
	rt.mountScreen(c, id, false)
}

func (rt *terminalRuntime) terminalPane(c *ui.Context, id string) {
	rt.mountScreen(c, id, true)
}

func (rt *terminalRuntime) mountScreen(c *ui.Context, id string, pane bool) {
	if rt.views.byID == nil {
		rt.views.byID = make(map[string]*terminalViewState)
	}
	v := rt.views.byID[id]
	if v == nil {
		rt.ensureTerminal(id)
		screen, control, paste := rt.terminalProjection(id)
		panes := 0
		if pane {
			panes = 1
		}
		v = &terminalViewState{
			// Only this count belongs to the mount/cleanup graph, not the runtime.
			panes:  ui.NewSignal(panes).OwnedWrite(),
			screen: ui.NewSignal(screen), control: ui.NewSignal(control),
			paste: ui.NewSignal(paste), focus: ui.NewSignal(rt.focus == id),
		}
		rt.views.byID[id] = v
	} else if pane {
		v.panes.Set(v.panes.Peek() + 1)
	}
	v.refs++
	ui.OnCleanup(func() {
		if pane {
			v.panes.Set(v.panes.Peek() - 1)
		}
		v.refs--
		if v.refs == 0 {
			delete(rt.views.byID, id)
		}
	})
	ui.Dynamic(func() {
		if !pane && v.panes.Get() > 0 {
			return
		}
		screen := v.screen.Get()
		if screen.reading {
			attaching(c)
			return
		}
		if screen.terminal == nil || screen.failed {
			props := kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}
			if screen.failed {
				props.Extra = func() {
					kit.Secondary(c, i18n.T(c, "chat_retry")).Key("terminal-retry").OnClick(func() { rt.retryLiveTerminal(id, screen.state) })
				}
			}
			kit.Result(c, props).Style(style.Grow(1), style.Justify(style.Center))
			return
		}
		grid := myterminal.View(screen.terminal).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
		ui.Watch(v.focus.Get, func(requested, _ bool) {
			if requested && rt.focus == id {
				grid.Focus()
				rt.focus = ""
				v.focus.Set(false)
			}
		})
		ui.Watch(v.control.Get, func(control, _ terminalControl) {
			if control.claim && rt.live[id] == screen.state {
				rt.claimLiveTerminal(id, screen.state)
			}
		})
		ui.Dynamic(func() {
			if control := v.control.Get(); control.blocked {
				rt.terminalControl(c, id, screen.state, control.claiming)
			}
		})
		ui.Dynamic(func() {
			if paste := v.paste.Get(); paste != nil {
				kit.AlertDialog(c, ui.NewSignal(true), i18n.T(c, "terminal_paste_confirm"), i18n.T(c, "terminal_paste_warning"), func(answer int) {
					if rt.live[id] != screen.state || rt.paste != paste {
						return
					}
					rt.paste = nil
					v.paste.Set(nil)
					if answer == 1 {
						screen.terminal.PasteData(paste.data)
					}
				}, i18n.T(c, "settings_cancel"), i18n.T(c, "terminal_paste"))
			}
		})
	})
}

func attaching(c *ui.Context) {
	ui.Row().Key("attaching").Style(style.Size(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() { kit.Loader(c, 20) })
}

func (rt *terminalRuntime) terminalControl(c *ui.Context, id string, state *liveTerminal, claiming bool) {
	ui.Column().Key("terminal-control").Style(style.Position(style.Absolute), style.Insets(0), style.Align(style.Center), style.Justify(style.Center), style.Background(func() style.Color { return theme.Of(c).Background.Alpha(.9) })).Children(func() {
		kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "terminal_other_controller"), Extra: func() {
			label := i18n.T(c, "terminal_take_control")
			kit.Primary(c, label, claiming).Key("terminal-take-control").OnClick(func() { rt.claimLiveTerminal(id, state) }).Children(func() {
				ui.Text(label).Style(style.FontSize(kit.RowFont))
			})
		}})
	})
}

func (rt *terminalRuntime) drawEmbedded(c *ui.Context, mounted *embeddedTerminal, suspended bool, focus *string) {
	if rt.views.display == nil {
		rt.views.display = ui.NewSignal(rt.host.Display())
	}
	reading := ui.NewSignal(mounted.state.reading)
	mounted.changed = func() { reading.Set(mounted.state.reading) }
	ui.OnCleanup(func() { mounted.changed = nil })
	ui.Dynamic(func() {
		if reading.Get() {
			attaching(c)
			return
		}
		terminal := mounted.state.terminal
		if terminal == nil || mounted.state.failed {
			kit.Result(c, kit.ResultProps{Icon: icons.Terminal, Title: i18n.T(c, "unavailable")}).Style(style.Grow(1), style.Justify(style.Center))
			return
		}
		ui.Effect(func() {
			if display := rt.views.display.Get(); display != mounted.display {
				terminal.SetFont(terminalFont(display))
				mounted.display = display
			}
		})
		grid := myterminal.View(terminal).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Disabled(suspended)
		if !suspended {
			// Focus requests wake the host, but must not detach the terminal grid.
			ui.Effect(func() {
				if rt.host.App != nil {
					rt.host.App.Observe()
				}
				if *focus == mounted.id.String() {
					grid.Focus()
					*focus = ""
				}
			})
		}
	})
}
