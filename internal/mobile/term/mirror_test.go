//go:build (darwin && !ios) || (((linux && !android) || windows) && (amd64 || arm64))

package term

import (
	"io"
	"net"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
)

// Keep Ghostty exclusively on the host. Exercise its real output using a
// loopback connection so this test does not spawn a shell or touch a profile.
func TestDesktopMirrorToMobile(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()
	go io.Copy(io.Discard, remote)
	host, err := terminal.New(terminal.Options{Conn: local})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	host.Resize(32, 6)
	mirror, err := host.NewMirror()
	if err != nil {
		t.Fatal(err)
	}
	defer mirror.Close()
	var s screen
	defer s.close()
	view := size{32, 6}
	check := func(sequence int, input, want string, alt bool) {
		t.Helper()
		host.Feed([]byte(input))
		data, _ := mirror.Frame()
		if err := s.apply(delivery(nil, sequence, view, data)); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s.vt.String(), want) || s.vt.IsAltScreen() != alt {
			t.Fatalf("frame %d: got %q alt=%t", sequence, s.vt, s.vt.IsAltScreen())
		}
	}
	check(0, "\x1b[31mHELLO\x1b[0m 🌐🌍", "HELLO 🌐🌍", false)
	if s.vt.CellAt(0, 0).Style.Fg == nil || s.vt.CellAt(6, 0).Width != 2 || s.vt.CursorPosition().X != 10 {
		t.Fatal("color, width or cursor mismatch")
	}
	check(1, "\r\x1b[2Kprogress 10%", "progress 10%", false)
	check(2, "\rprogress 99%", "progress 99%", false)
	check(3, "\x1b[?1049h\x1b[2J\x1b[HTUI", "TUI", true)
	check(4, "\x1b[?1049l", "progress 99%", false)
	check(5, "\r\n1\r\n2\r\n3\r\n4\r\n5\r\n6\r\n7", "7", false)
	if s.history() < 2 {
		t.Fatal("missing scrollback")
	}
	view.cols = 28
	host.Resize(view.cols, view.rows)
	check(6, "", "7", false)
	mirror.Reset()
	check(0, "", "7", false)
}
