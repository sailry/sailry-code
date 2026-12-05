package desktop

import (
	"context"
	"sync"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type embeddedTerminal struct {
	id      protocol.TerminalID
	state   *liveTerminal
	display native.TerminalDisplay
	cancel  context.CancelFunc
	mu      sync.Mutex
	view    *myterminal.Terminal
	closed  bool
}

type embeddedTerminalConn struct {
	*terminalConn
	execute func(context.Context, protocol.Command) (protocol.Output, error)
}

func (mounted *embeddedTerminal) retain(view *myterminal.Terminal) bool {
	mounted.mu.Lock()
	defer mounted.mu.Unlock()
	if mounted.closed {
		_ = view.Close()
		return false
	}
	mounted.view = view
	return true
}

func (mounted *embeddedTerminal) release() {
	mounted.mu.Lock()
	if mounted.closed {
		mounted.mu.Unlock()
		return
	}
	mounted.closed = true
	view := mounted.view
	mounted.view = nil
	mounted.mu.Unlock()
	mounted.cancel()
	if view != nil {
		_ = view.Close()
	}
}

func (mounted *embeddedTerminal) draw(view *ui.Context, display native.TerminalDisplay, suspended bool, focus *string) ui.Element {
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

func (rt *terminalRuntime) mountEmbedded(
	parent context.Context,
	ownerID protocol.NodeID,
	id protocol.TerminalID,
	execute func(context.Context, protocol.Command) (protocol.Output, error),
	allows func(protocol.TerminalInfo) bool,
) (render func(*ui.Context, bool, *string), cancel func(), release func(), failed func() bool) {
	owner := rt.host.Owner(ownerID)
	if owner == nil {
		return nil, func() {}, func() {}, func() bool { return true }
	}
	ctx, cancelFn := context.WithCancel(parent)
	display := rt.host.Display()
	mounted := &embeddedTerminal{
		id:      id,
		cancel:  cancelFn,
		display: display,
		state:   &liveTerminal{owner: owner, reading: true},
	}
	if !owner.Async(func() {
		cmd := codecmd.MustCommand("terminal", "inspect_terminal", true, protocol.CommandInspectTerminalPayload{Terminal: id})
		output, err := execute(ctx, cmd)
		snapshot, valid := codecmd.Decode[protocol.TerminalSnapshot](output)
		if err == nil && (!valid || snapshot.Node != owner.ID || snapshot.Info.ID != id ||
			snapshot.Info.Status.Kind == "closed" || !allows(snapshot.Info)) {
			err = &protocol.Fault{Code: protocol.ErrorCodePermissionDenied, Message: "terminal does not match its captured scope"}
		}
		var connection *terminalConn
		var terminal *myterminal.Terminal
		if err == nil {
			stream, streamErr := owner.SubscribeTopic(ctx, protocol.Topic{Kind: "terminal", Data: id})
			err = streamErr
			if err == nil {
				connection = &terminalConn{
					owner: owner, ctx: ctx, cancel: cancelFn, stream: stream,
					ready: make(chan struct{}), info: snapshot.Info, self: owner.ControllerID(),
				}
				scoped := &embeddedTerminalConn{terminalConn: connection, execute: execute}
				terminal, err = myterminal.New(myterminal.Options{
					Conn: scoped, ResizeByConn: true, ClipboardRead: myterminal.ClipboardAsk, Transparent: true,
					Font:    terminalFont(display),
					OnClear: func(myterminal.Clear) bool { connection.clearScreen(); return true },
				})
				if err == nil {
					connection.terminal = terminal
					close(connection.ready)
					context.AfterFunc(ctx, func() { _ = connection.Close() })
					mounted.retain(terminal)
				} else {
					_ = connection.Close()
				}
			}
		}
		if err != nil {
			cancelFn()
		}
		owner.Enqueue(func(view *ui.Context) {
			mounted.mu.Lock()
			closed := mounted.closed
			mounted.mu.Unlock()
			if parent.Err() != nil || closed {
				return
			}
			mounted.state.reading = false
			if err != nil {
				mounted.state.failed = true
				if owner.PackageReport != nil {
					owner.PackageReport(view, err)
				}
				return
			}
			mounted.state.conn, mounted.state.terminal = connection, terminal
			if current := rt.host.Display(); current != display {
				terminal.SetFont(terminalFont(current))
				mounted.display = current
			}
		})
	}) {
		mounted.state.reading, mounted.state.failed = false, true
		cancelFn()
	}
	return func(c *ui.Context, suspended bool, focus *string) {
			mounted.draw(c, rt.host.Display(), suspended, focus)
		},
		cancelFn,
		mounted.release,
		func() bool { return mounted.state.failed }
}

func (connection *embeddedTerminalConn) Resize(columns, rows int) error {
	return connection.ResizePixels(columns, rows, 0, 0)
}

func (connection *embeddedTerminalConn) ResizePixels(columns, rows, cellWidth, cellHeight int) error {
	info := connection.current()
	columns, rows = min(max(columns, 1), 500), min(max(rows, 1), 200)
	viewport := protocol.TerminalViewport{
		Columns: uint16(columns), Rows: uint16(rows),
		PixelWidth: uint32(columns * max(cellWidth, 0)), PixelHeight: uint32(rows * max(cellHeight, 0)),
	}
	cmd := codecmd.MustCommand("terminal", "resize_terminal", false, protocol.CommandResizeTerminalPayload{
		Terminal: info.ID, Revision: info.Revision, Viewport: viewport,
	})
	_, err := connection.execute(connection.ctx, cmd)
	return err
}

func (connection *embeddedTerminalConn) UseTheme(palette *myterminal.Theme) error {
	appearance := terminalThemeAppearance(palette)
	info := connection.current()
	cmd := codecmd.MustCommand("terminal", "set_terminal_appearance", false, protocol.CommandSetTerminalAppearancePayload{
		Terminal: info.ID, Revision: info.Revision, Appearance: appearance,
	})
	_, err := connection.execute(connection.ctx, cmd)
	return err
}
