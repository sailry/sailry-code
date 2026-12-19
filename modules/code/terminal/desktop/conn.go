package desktop

import (
	"context"
	"errors"
	"io"
	"sync"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/codecmd"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const terminalInputLimit = 4096

type terminalConn struct {
	owner          *native.TerminalNodeHost
	ctx            context.Context
	cancel         context.CancelFunc
	stream         native.TopicStream
	ready          chan struct{}
	terminal       *myterminal.Terminal
	close          sync.Once
	read           sync.Mutex
	pending        []byte
	self           protocol.NodeID
	mu             sync.Mutex
	info           protocol.TerminalInfo
	rejected       bool
	viewport       *protocol.TerminalViewport
	appearance     *protocol.TerminalAppearance
	controlChanged func()
}

func (connection *terminalConn) current() protocol.TerminalInfo {
	connection.mu.Lock()
	defer connection.mu.Unlock()
	return connection.info
}

func (connection *terminalConn) controlling() bool {
	info := connection.current()
	return info.Ssh != nil || (info.Owner != nil && *info.Owner == connection.self)
}

func (connection *terminalConn) Read(destination []byte) (int, error) {
	if len(destination) == 0 {
		return 0, nil
	}
	connection.read.Lock()
	defer connection.read.Unlock()
	select {
	case <-connection.ctx.Done():
		return 0, connection.ctx.Err()
	case <-connection.ready:
	}
	for len(connection.pending) == 0 {
		update, err := connection.stream.Next(connection.ctx)
		if err != nil {
			return 0, err
		}
		var screen protocol.TerminalScreen
		var info protocol.TerminalInfo
		switch update.Kind {
		case "terminal_snapshot":
			value, valid := protocol.DataAs[protocol.TerminalSnapshot](update.Data)
			if !valid || value.Node != connection.owner.ID {
				return 0, errors.New("unexpected terminal snapshot response")
			}
			info, screen = value.Info, value.Screen
		case "terminal_frame":
			value, valid := protocol.DataAs[protocol.TerminalFrame](update.Data)
			replacement, replace := protocol.DataAs[protocol.TerminalScreenScreenUpdateReplacePayload](value.Screen.Data)
			if !valid || value.Node != connection.owner.ID || value.Screen.Kind != "replace" || !replace {
				return 0, errors.New("unexpected terminal frame response")
			}
			info, screen = value.Info, replacement.Screen
		default:
			continue
		}
		if info.ID != connection.current().ID || screen.VT == nil {
			return 0, errors.New("terminal stream does not match its captured terminal")
		}
		connection.mu.Lock()
		old := connection.info
		connection.info = info
		connection.mu.Unlock()
		if connection.controlChanged != nil && connection.owner.Enqueue != nil &&
			(old.Status.Kind != info.Status.Kind || (old.Owner == nil) != (info.Owner == nil) ||
				info.Owner != nil && old.Owner != nil && *old.Owner != *info.Owner ||
				info.Owner == nil && old.Revision != info.Revision) {
			connection.owner.Enqueue(func(*ui.Context) { connection.controlChanged() })
		}
		resized := false
		if connection.terminal != nil && screen.VT.Viewport.Columns > 0 && screen.VT.Viewport.Rows > 0 {
			cols := min(int(screen.VT.Viewport.Columns), 500)
			rows := min(int(screen.VT.Viewport.Rows), 200)
			if curCols, curRows := connection.terminal.Size(); cols != curCols || rows != curRows {
				connection.terminal.Resize(cols, rows)
				resized = true
			}
		}
		if len(screen.VT.Bytes) == 0 {
			if info.Status.Kind != "running" {
				return 0, io.EOF
			}
			if resized && connection.owner != nil && connection.owner.Enqueue != nil {
				connection.owner.Enqueue(func(*ui.Context) {})
			}
			continue
		}
		connection.pending = append(connection.pending[:0], screen.VT.Bytes...)
	}
	count := copy(destination, connection.pending)
	connection.pending = connection.pending[count:]
	return count, nil
}

func (connection *terminalConn) Write(source []byte) (int, error) {
	if len(source) == 0 {
		return 0, nil
	}
	if err := connection.ctx.Err(); err != nil {
		return 0, err
	}
	if !connection.controlling() {
		return len(source), nil
	}
	for rest := source; len(rest) > 0; {
		chunk := rest[:min(len(rest), terminalInputLimit)]
		rest = rest[len(chunk):]
		info := connection.current()
		cmd := codecmd.MustCommand("terminal", "input_terminal", false, protocol.CommandInputTerminalPayload{
			Terminal: info.ID, Revision: info.Revision, Bytes: append(protocol.Bytes(nil), chunk...), Inputs: []protocol.TerminalInput{},
		})
		_, err := connection.owner.Do(connection.ctx, cmd)
		if err != nil {
			if closed := connection.ctx.Err(); closed != nil {
				return 0, closed
			}
			connection.mu.Lock()
			reported := connection.rejected
			connection.rejected = true
			connection.mu.Unlock()
			if !reported && connection.owner.Report != nil {
				connection.owner.Report(err)
			}
			return len(source), nil
		}
	}
	connection.mu.Lock()
	connection.rejected = false
	connection.mu.Unlock()
	return len(source), nil
}

func (connection *terminalConn) Resize(cols, rows int) error {
	return connection.ResizePixels(cols, rows, 0, 0)
}

func (connection *terminalConn) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	cols, rows = min(max(cols, 1), 500), min(max(rows, 1), 200)
	viewport := protocol.TerminalViewport{
		Columns: uint16(cols), Rows: uint16(rows),
		PixelWidth: uint32(cols * max(cellWidth, 0)), PixelHeight: uint32(rows * max(cellHeight, 0)),
	}
	connection.mu.Lock()
	connection.viewport = &viewport
	connection.mu.Unlock()
	return connection.sendViewport(viewport)
}

func (connection *terminalConn) sendViewport(viewport protocol.TerminalViewport) error {
	if !connection.controlling() {
		return nil
	}
	info := connection.current()
	cmd := codecmd.MustCommand("terminal", "resize_terminal", false, protocol.CommandResizeTerminalPayload{
		Terminal: info.ID, Revision: info.Revision, Viewport: viewport,
	})
	_, err := connection.owner.Do(connection.ctx, cmd)
	if err != nil && connection.ctx.Err() == nil && connection.owner.Report != nil {
		connection.owner.Report(err)
	}
	return err
}

func (connection *terminalConn) UseTheme(palette *myterminal.Theme) error {
	appearance := terminalThemeAppearance(palette)
	connection.mu.Lock()
	connection.appearance = &appearance
	connection.mu.Unlock()
	return connection.sendAppearance(appearance)
}

func (connection *terminalConn) sendAppearance(appearance protocol.TerminalAppearance) error {
	if !connection.controlling() {
		return nil
	}
	info := connection.current()
	cmd := codecmd.MustCommand("terminal", "set_terminal_appearance", false, protocol.CommandSetTerminalAppearancePayload{
		Terminal: info.ID, Revision: info.Revision, Appearance: appearance,
	})
	_, err := connection.owner.Do(connection.ctx, cmd)
	if err != nil && connection.ctx.Err() == nil && connection.owner.Report != nil {
		connection.owner.Report(err)
	}
	return err
}

func (connection *terminalConn) claimed(info protocol.TerminalInfo) {
	connection.mu.Lock()
	if info.Revision > connection.info.Revision {
		connection.info = info
	}
	viewport, appearance := connection.viewport, connection.appearance
	connection.rejected = false
	connection.mu.Unlock()
	if viewport != nil {
		_ = connection.sendViewport(*viewport)
	}
	if appearance != nil {
		_ = connection.sendAppearance(*appearance)
	}
}

func (connection *terminalConn) clearScreen() {
	if !connection.controlling() {
		return
	}
	info := connection.current()
	connection.owner.Async(func() {
		cmd := codecmd.MustCommand("terminal", "input_terminal", false, protocol.CommandInputTerminalPayload{
			Terminal: info.ID, Revision: info.Revision, Inputs: []protocol.TerminalInput{}, Clear: true,
		})
		_, err := connection.owner.Do(connection.ctx, cmd)
		if err != nil && connection.ctx.Err() == nil && connection.owner.Report != nil {
			connection.owner.Report(err)
		}
	})
}

func (connection *terminalConn) Close() error {
	var err error
	connection.close.Do(func() {
		connection.cancel()
		err = connection.stream.Close()
	})
	return err
}

func terminalThemeAppearance(palette *myterminal.Theme) protocol.TerminalAppearance {
	appearance := protocol.TerminalAppearance{
		Foreground:  terminalRGB(palette.Foreground),
		Background:  terminalRGB(palette.Background),
		ColorScheme: protocol.TerminalColorSchemeLight,
	}
	if 299*int(palette.Background.R)+587*int(palette.Background.G)+114*int(palette.Background.B) < 128000 {
		appearance.ColorScheme = protocol.TerminalColorSchemeDark
	}
	for index, entry := range palette.Palette {
		appearance.Palette[index] = terminalRGB(entry)
	}
	return appearance
}

func uiTerminalAppearance(p *theme.Palette) protocol.TerminalAppearance {
	appearance := protocol.TerminalAppearance{
		Foreground:  terminalRGB(p.Foreground),
		Background:  terminalRGB(p.Background),
		ColorScheme: protocol.TerminalColorSchemeLight,
	}
	if 299*int(p.Background.R)+587*int(p.Background.G)+114*int(p.Background.B) < 128000 {
		appearance.ColorScheme = protocol.TerminalColorSchemeDark
	}
	return appearance
}

// Let the terminal account for both insets when sizing the PTY and mapping input.
func terminalOptions(conn io.ReadWriteCloser, display native.TerminalDisplay) myterminal.Options {
	return myterminal.Options{
		Conn: conn, ResizeByConn: true, ClipboardRead: myterminal.ClipboardAsk, Transparent: true,
		Font: terminalFont(display), Padding: myterminal.Padding{X: 6, Y: 8},
	}
}

func terminalFont(display native.TerminalDisplay) myterminal.Font {
	return myterminal.Font{Family: display.FontFamily, Size: float32(display.FontSize)}
}
