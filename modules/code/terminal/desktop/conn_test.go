package desktop

import (
	"context"
	"strings"
	"testing"
	"time"

	myterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type stubTopicStream struct {
	updates []func(context.Context) (protocol.Update, error)
	index   int
}

func (s *stubTopicStream) Next(ctx context.Context) (protocol.Update, error) {
	if s.index >= len(s.updates) {
		<-ctx.Done()
		return protocol.Update{}, ctx.Err()
	}
	fn := s.updates[s.index]
	s.index++
	return fn(ctx)
}

func (s *stubTopicStream) Close() error { return nil }

func TestTerminalConnReadResizesLocalTerminal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	nodeID := protocol.NodeID{1}
	termID := protocol.TerminalID{2}
	info := protocol.TerminalInfo{
		ID:     termID,
		Status: protocol.TerminalStatus{Kind: "running"},
	}

	releaseEmptyFrame := make(chan struct{})
	stream := &stubTopicStream{
		updates: []func(context.Context) (protocol.Update, error){
			func(context.Context) (protocol.Update, error) {
				screen := protocol.DefaultTerminalScreen()
				screen.Columns = 80
				screen.VT = &protocol.TerminalVT{
					Viewport: protocol.TerminalViewport{Columns: 80, Rows: 24},
					Bytes:    []byte("hello\r\n"),
				}
				return protocol.Update{
					Kind: "terminal_snapshot",
					Data: protocol.TerminalSnapshot{Node: nodeID, Info: info, Sequence: 0, Screen: screen},
				}, nil
			},
			func(context.Context) (protocol.Update, error) {
				screen := protocol.DefaultTerminalScreen()
				screen.Columns = 100
				screen.VT = &protocol.TerminalVT{
					Viewport: protocol.TerminalViewport{Columns: 100, Rows: 60},
					Bytes:    []byte("\x1b[0m\x1b[H\x1b[2J\x1b[3Jhello\r\n" + strings.Repeat("\r\n", 58)),
				}
				return protocol.Update{
					Kind: "terminal_frame",
					Data: protocol.TerminalFrame{
						Node:     nodeID,
						Info:     info,
						Sequence: 1,
						Screen: protocol.TerminalScreenScreenUpdate{
							Kind: "replace",
							Data: protocol.TerminalScreenScreenUpdateReplacePayload{Screen: screen},
						},
					},
				}, nil
			},
			func(ctx context.Context) (protocol.Update, error) {
				select {
				case <-releaseEmptyFrame:
				case <-ctx.Done():
					return protocol.Update{}, ctx.Err()
				}
				screen := protocol.DefaultTerminalScreen()
				screen.Columns = 112
				screen.VT = &protocol.TerminalVT{
					Viewport: protocol.TerminalViewport{Columns: 112, Rows: 44},
					Bytes:    nil,
				}
				return protocol.Update{
					Kind: "terminal_frame",
					Data: protocol.TerminalFrame{
						Node:     nodeID,
						Info:     info,
						Sequence: 2,
						Screen: protocol.TerminalScreenScreenUpdate{
							Kind: "replace",
							Data: protocol.TerminalScreenScreenUpdateReplacePayload{Screen: screen},
						},
					},
				}, nil
			},
		},
	}

	conn := &terminalConn{
		owner:  &native.TerminalNodeHost{ID: nodeID},
		ctx:    ctx,
		cancel: cancel,
		stream: stream,
		ready:  make(chan struct{}),
		info:   info,
		self:   nodeID,
	}
	options := terminalOptions(conn, native.TerminalDisplay{})
	if options.Padding != (myterminal.Padding{X: 6, Y: 8}) {
		t.Fatalf("terminal grid padding = %+v, want 6 DIP horizontally and 8 DIP vertically", options.Padding)
	}
	term, err := myterminal.New(options)
	if err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	conn.terminal = term
	close(conn.ready)
	defer func() {
		cancel()
		_ = term.Close()
	}()

	waitForSize := func(wantCols, wantRows int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			cols, rows := term.Size()
			if cols == wantCols && rows == wantRows {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		cols, rows := term.Size()
		t.Fatalf("terminal size = %dx%d, want %dx%d", cols, rows, wantCols, wantRows)
	}

	waitForSize(100, 60)
	if got := strings.TrimSpace(term.Text()); got != "hello" {
		t.Fatalf("terminal text = %q, want %q", got, "hello")
	}

	close(releaseEmptyFrame)
	waitForSize(112, 44)
}
