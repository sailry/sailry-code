package term

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewUI struct {
	scroll  *ui.ScrollState
	updates *ui.Signal[struct{}]
	mount   *terminalMount
}

type terminalMount struct {
	c      *ui.Context
	queued bool
}

func newViewUI() viewUI {
	return viewUI{scroll: ui.NewScrollState(), updates: ui.NewSignal(struct{}{})}
}

// Called under mu, including from the observer. Only the posted handler
// notifies the UI, and a burst of VT deltas needs just one repaint.
func (v *View) changed() {
	m := v.mount
	if m == nil || m.queued {
		return
	}
	m.queued = true
	m.c.Post(func() {
		v.mu.Lock()
		m.queued = false
		current := v.mount == m
		v.mu.Unlock()
		if current {
			v.updates.Notify()
		}
	})
}

type panelState struct {
	active, waiting, connected, ended, retry, ready, focus bool
	issue, paste, notice                                   string
	size
	noticeSeq, generation uint64
	history               int
	disconnected          time.Time
}

func (v *View) panelState() panelState {
	v.updates.Get()
	v.mu.Lock()
	defer v.mu.Unlock()
	return panelState{
		active: v.controls(), waiting: v.awaitingClaim(), connected: v.connected,
		ended: v.ended, retry: v.retry, ready: v.screen.vt != nil, focus: v.focus,
		issue: v.issue, paste: v.paste, notice: v.notice, noticeSeq: v.noticeSeq, generation: v.generation, size: v.screen.size,
		history: v.screen.history(), disconnected: v.disconnected,
	}
}

var centered = s.Of(s.Align(s.Center), s.Justify(s.Center))
var singleLine = s.Of(s.SingleLine(true), s.Ellipsis("…"))

// A locale change can mount the same terminal before retiring the old page.
// Each grid owns only its own queued notifications and cleanup.
func (v *View) Draw(c *ui.Context) {
	m := &terminalMount{c: c}
	v.mu.Lock()
	v.mount = m
	v.mu.Unlock()
	ui.OnCleanup(func() {
		v.mu.Lock()
		if v.mount == m {
			v.mount = nil
		}
		v.mu.Unlock()
	})
	state := ui.NewMemo(v.panelState)
	ui.Show(func() bool { return state.Get().waiting }, func() { v.claimScreen() }, func() {
		ui.Show(func() bool { return state.Get().active }, func() { v.panel(c, state, true) }, func() { v.panel(c, state, false) })
	})
}

func (v *View) panel(c *ui.Context, state ui.Reader[panelState], active bool) {
	room := ui.NewMemo(func() float32 { in := c.SafeArea().Get(); return c.Size().Get().Height - in.Top - in.Bottom })
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Dynamic(func() s.Attr {
		if room.Get() < 250 {
			return s.Of(s.Padding(2, 12), s.Gap(4))
		}
		return s.Of(s.Padding(10, 12, 8), s.Gap(9))
	})).Children(func() {
		var grid ui.Element
		viewport.Frame(c).Style(s.PaddingX(20)).Children(func() {
			ui.Show(func() bool { return room.Get() >= 250 }, func() { v.statusBar(c, state) })
			grid = v.grid(c, state, active)
			ui.Show(func() bool { return room.Get() >= 290 }, func() { v.screenBar(state) })
		})
		ui.Show(func() bool { a := state.Get(); return a.issue != "" && !a.retry }, func() {
			ui.Text(func() string { return state.Get().issue }).Style(s.FontSize(14), s.TextColor(s.Palette.Danger))
		})
		if active {
			v.keyboard(c, grid, state)
			ui.Show(func() bool { return state.Get().paste != "" }, func() { v.confirmPaste(c, grid, state.Peek().paste) })
		} else {
			v.toolbar(c, grid, state)
		}
		ui.Show(func() bool { return state.Get().notice != "" }, func() {
			ui.Text(func() string { return state.Get().notice }).Style(s.FontSize(14), s.TextColor(s.Palette.Text), s.Background(s.Palette.Surface), s.Radius(10), s.Padding(8, 12), s.Position(s.Absolute), s.Top(10), s.Left(12), s.Right(12), s.TextAlign(s.Center)).IgnoreInput(true)
		})
		ui.Watch(func() uint64 { return state.Get().noticeSeq }, func(seq, _ uint64) {
			if state.Peek().notice == "" {
				return
			}
			ui.OnCleanup(c.After(2*time.Second, func() {
				v.mu.Lock()
				defer v.mu.Unlock()
				if v.noticeSeq == seq {
					v.notice = ""
					v.changed()
				}
			}))
		})
	})
}

func (v *View) statusBar(c *ui.Context, state ui.Reader[panelState]) {
	ui.Row().Style(s.Width(s.Fill), s.Height(46), s.Shrink(0), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Icon(consoleIcon).Style(s.Size(20), s.TextColor(s.Palette.Text))
		name := v.project
		if name == "" {
			name = i18n.T("chat_terminal")
		}
		ui.Text(name).Style(singleLine, s.FontSize(15), s.TextColor(s.Palette.Text), s.Shrink(1), s.MinWidth(0))
		if v.sample != nil {
			ui.Text("zsh").Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		}
		ui.Box().Style(s.Grow(1))
		ink := func() s.Color {
			a, t := state.Get(), c.Theme()
			if a.active {
				return t.Success
			}
			if a.retry {
				return t.Warning
			}
			return t.TextMuted
		}
		ui.Row().Style(s.Gap(4), s.Align(s.Center), s.Padding(4, 10), s.Background(func() s.Color { return ink().Alpha(.1) }), s.Radius(11)).Children(func() {
			ui.Show(func() bool { a := state.Get(); return a.active || a.retry }, func() { ui.Box().Style(s.Size(7), s.Radius(4), s.Background(ink)) }, func() {
				ui.Show(func() bool { a := state.Get(); return a.connected && !a.ended }, func() { ui.Icon(shieldIcon).Style(s.Size(15), s.TextColor(ink)) })
			})
			ui.Text(func() string {
				a := state.Get()
				switch {
				case a.active:
					return i18n.T("terminal_in_control")
				case a.ended:
					return i18n.T("terminal_ended")
				case a.retry:
					return i18n.T("terminal_disconnected")
				case !a.connected && v.client != nil:
					return i18n.T("terminal_connecting")
				}
				return i18n.T("file_read_only")
			}).Style(s.SingleLine(true), s.FontSize(14), s.TextColor(ink))
		})
	})
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Shrink(0), s.Background(func() s.Color { return c.Theme().TextMuted.Alpha(.14) }), s.MarginBottom(2))
}
func (v *View) screenBar(state ui.Reader[panelState]) {
	ui.Row().Style(s.Height(40), s.Shrink(0), s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
		icon := func(mark *ui.SVG) { ui.Icon(mark).Style(s.Size(17), s.TextColor(s.Palette.TextMuted)) }
		ui.Show(func() bool { return state.Get().retry }, func() { icon(disconnectedIcon) }, func() { icon(hostIcon) })
		ui.Text(func() string {
			a := state.Get()
			if a.retry && !a.disconnected.IsZero() {
				return i18n.With("terminal_last_connected", "time", a.disconnected.Format("15:04"))
			}
			return v.computer
		}).Style(singleLine, s.Grow(1), s.Basis(0), s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		ui.Show(func() bool { return state.Get().ready }, func() {
			ui.Text(func() string { a := state.Get(); return fmt.Sprintf("%d × %d", a.cols, a.rows) }).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
		})
	})
}

func (v *View) HeaderAction(c *ui.Context) {
	state := ui.NewMemo(v.panelState)
	ui.Show(func() bool { return state.Get().active }, func() {
		key := ui.Box().Style(s.Size(44), s.Radius(22), centered, s.Background(func() s.Color { return c.Theme().Surface.Alpha(.82) }), s.BorderWidth(1), s.BorderColor(func() s.Color { return c.Theme().Text.Alpha(.055) })).Focusable().FocusRing(false).Role(ui.RoleButton).Label(i18n.T("terminal_keyboard")).Disabled(func() bool { return state.Get().paste != "" }).KeepFocus()
		key.OnClick(func() {
			if c.FocusTakesText() {
				key.Focus()
				return
			}
			v.mu.Lock()
			defer v.mu.Unlock()
			if v.controls() && v.paste == "" {
				v.focus = true
				v.changed()
			}
		}).Children(func() { ui.Icon(keyboardIcon).Style(s.Size(21), s.TextColor(s.Palette.Text)) })
	}, func() { ui.Box().Style(s.Width(44)) })
}
