package term

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

// The pairing preview has no transport or shell. This small line editor
// exercises the same VT grid and input controls, entirely in memory.
type sampleTerminal struct {
	dir, previous string
	transcript    []string
	line          []rune
	cursor        int
}

func (s *sampleTerminal) prompt() string {
	return "\x1b[34m~/" + s.dir + "\x1b[0m  \x1b[2mmain\x1b[0m\r\n\x1b[32m❯\x1b[0m "
}
func (s *sampleTerminal) init(v *View, output string) {
	p := s.prompt()
	s.append(v, p+"git status --short\r\n \x1b[33mM\x1b[0m README.md\r\n \x1b[33mM\x1b[0m internal/auth/login.go\r\n\x1b[32mA\x1b[0m  internal/auth/login_test.go\r\n\r\n"+p+output+"\r\n\r\n"+p+"git diff --stat\r\n README.md     | 2 \x1b[32m+\x1b[31m-\x1b[0m\r\n auth/login.go | 8 \x1b[32m++++++\x1b[31m--\x1b[0m\r\n 2 files changed, \x1b[32m7 insertions(+)\x1b[0m,\r\n \x1b[31m3 deletions(-)\x1b[0m\r\n\r\n"+p)
}

func (s *sampleTerminal) append(v *View, entry string) {
	s.transcript = append(s.transcript, entry)
	if len(s.transcript) > 32 {
		s.transcript = append([]string(nil), s.transcript[1:]...)
	}
	_, _ = v.screen.vt.Write([]byte(entry))
}

func (s *sampleTerminal) repaint(v *View) {
	_, _ = v.screen.vt.Write([]byte("\x1b[3J\x1b[2J\x1b[H" + strings.Join(s.transcript, "")))
	if !v.ended {
		s.redraw(v)
	}
}

func (s *sampleTerminal) redraw(v *View) {
	text := "\r\x1b[2K\x1b[32m❯\x1b[0m " + string(s.line)
	if n := ansi.StringWidth(string(s.line[s.cursor:])); n > 0 {
		text += ansi.CursorBackward(n)
	}
	_, _ = v.screen.vt.Write([]byte(text))
}
func (s *sampleTerminal) insert(v *View, text string) {
	text = strings.NewReplacer("\r", " ", "\n", " ", "\t", "  ").Replace(text)
	next := string(s.line[:s.cursor]) + text + string(s.line[s.cursor:])
	if len(next) > 1024 || ansi.StringWidth(next) > v.screen.cols-3 {
		v.message(i18n.T("terminal_line_is_too_long"))
		return
	}
	s.line = []rune(next)
	s.cursor += len([]rune(text))
	s.redraw(v)
}
func (s *sampleTerminal) key(v *View, key string) {
	switch key {
	case "\x1b[D":
		s.cursor = max(0, s.cursor-1)
	case "\x1b[C":
		s.cursor = min(len(s.line), s.cursor+1)
	case "\x1b[H":
		s.cursor = 0
	case "\x1b[F":
		s.cursor = len(s.line)
	case "\x1b[A":
		s.line = []rune(s.previous)
		s.cursor = len(s.line)
	case "\x1b[B", "\x1b":
		s.line = nil
		s.cursor = 0
	case "\x7f":
		if s.cursor > 0 {
			s.line = append(s.line[:s.cursor-1], s.line[s.cursor:]...)
			s.cursor--
		}
	case "\x1b[3~", "\x04":
		if key == "\x04" && len(s.line) == 0 {
			v.ended, v.connected = true, false
			v.invalidate()
			s.append(v, "\r\x1b[2K\x1b[?25l\x1b[2m[Process completed]\x1b[0m")
			return
		}
		if s.cursor < len(s.line) {
			s.line = append(s.line[:s.cursor], s.line[s.cursor+1:]...)
		}
	case "\t":
		s.insert(v, "  ")
		return
	case "\x0c":
		s.transcript = nil
		s.append(v, "\x1b[2J\x1b[H"+s.prompt())
	case "\x1b[5~":
		v.scroll.Y = 0
		return
	case "\x1b[6~":
		return
	case "\x03", "\r", "\x1a":
		out := "^C\r\n"
		if key == "\r" {
			s.previous = strings.TrimSpace(string(s.line))
			switch s.previous {
			case "":
				out = "\r\n"
			case "pwd":
				out = "\r\n~/" + s.dir + "\r\n"
			case "ls":
				out = "\r\ncmd  internal  scripts  README.md\r\n"
			case "clear":
				out = "\x1b[2J\x1b[H"
			case "git status --short":
				out = "\r\n M README.md\r\n M internal/auth/login.go\r\nA  internal/auth/login_test.go\r\n"
			default:
				out = "\r\n" + i18n.T("terminal_connect_first") + "\r\n"
			}
		}
		input := string(s.line)
		s.line = nil
		s.cursor = 0
		if key == "\r" && s.previous == "clear" {
			s.transcript = nil
			input = ""
		}
		s.append(v, "\r\x1b[2K\x1b[32m❯\x1b[0m "+input+out+s.prompt())
		return
	default:
		return
	}
	s.redraw(v)
}
