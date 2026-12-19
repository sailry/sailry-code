package term

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type tools struct {
	command string
	paste   string
	notice  string
	until   time.Time
}

func (v *View) message(s string) {
	v.notice = s
	v.until = time.Time{}
	v.changed()
}

// Capture what the user can see, excluding hidden input, offscreen history,
// styling escapes and preedit text. A wide character occupies two cells.
func (v *View) visible(b ui.Rect) string {
	e := v.screen.vt
	if e == nil || b.H <= 0 || b.W <= 0 {
		return ""
	}
	history := v.screen.history()
	left, top := v.offsets()
	end := min(history+v.screen.rows, int(math.Ceil(float64(top+b.H)/cellHeight)))
	right := min(v.screen.cols, int(math.Ceil(float64(left+b.W)/cellWidth)))
	var lines []string
	for y := max(0, int(top/cellHeight)); y < end; y++ {
		var line strings.Builder
		for x := max(0, int(left/cellWidth)); x < right; x++ {
			var cell *uv.Cell
			if y < history {
				cell = e.ScrollbackCellAt(x, y)
			} else {
				cell = e.CellAt(x, y-history)
			}
			if cell == nil || cell.Content == "" || cell.Style.Attrs&uv.AttrConceal != 0 {
				line.WriteByte(' ')
				continue
			}
			line.WriteString(cell.Content)
			x += max(0, int(cell.Width)-1)
		}
		lines = append(lines, strings.TrimRight(line.String(), " "))
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func (v *View) copyVisible(c *ui.Context, b ui.Rect) {
	text := v.visible(b)
	if text == "" {
		v.message(i18n.T("terminal_no_text_to_copy"))
		return
	}
	c.WriteClipboardThen(text, func(err error) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.ctx.Err() != nil {
			return
		}
		if err != nil {
			v.message(i18n.T("common_copy_failed"))
			return
		}
		v.message(i18n.T("terminal_screen_copied"))
	})
}

func (v *View) pasteClipboard(c *ui.Context) {
	// A clipboard request may block on the system permission prompt. Keep
	// receiving snapshots and discard the result if control changed.
	generation := v.generation
	v.mu.Unlock()
	text := readClipboard(c)
	v.mu.Lock()
	if generation == v.generation {
		v.enter(text, true)
	}
}

func (v *View) enter(text string, clipboard bool) {
	if !v.controls() || v.paste != "" {
		return
	}
	if text == "" {
		v.message(i18n.T("terminal_clipboard_is_empty"))
		return
	}
	if len(text) > 64<<10 || !utf8.ValidString(text) || strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) >= 0 {
		v.message(i18n.T("terminal_invalid_input"))
		return
	}
	if strings.ContainsAny(text, "\r\n") {
		v.paste = text
		v.changed()
		return
	}
	kind := "text"
	if clipboard || strings.ContainsRune(text, '\t') {
		kind = "paste"
	}
	v.submitText(kind, text)
}

func (v *View) submitText(kind, text string) {
	v.scrollY(math.MaxFloat32)
	if v.sample != nil {
		v.sample.insert(v, text)
		return
	}
	v.enqueue("input_terminal", object{"inputs": []object{{kind: object{"text": text}}}})
}

// Back dismisses a transient operation before the app closes the terminal.
// Revoking a local claim also ignores a late receipt for that generation.
func (v *View) Back() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.paste != "":
		v.paste = ""
	case v.awaitingClaim():
		v.invalidate()
	default:
		return false
	}
	v.changed()
	return true
}

func (v *View) awaitingClaim() bool {
	return v.connected && (v.claiming || v.lease > 0 && !v.controls())
}
