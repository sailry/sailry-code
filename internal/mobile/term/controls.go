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
	"github.com/sailry/sailry-code/internal/mobile/viewport"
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
}

// Capture what the user can see, excluding hidden input, offscreen history,
// styling escapes and preedit text. A wide character occupies two cells.
func (v *View) visible(b ui.Rect) string {
	e := v.screen.vt
	if e == nil || b.H <= 0 || b.W <= 0 {
		return ""
	}
	history := v.screen.history()
	top := min(v.scroll.Y, v.scroll.MaxY)
	left := min(v.scroll.X, v.scroll.MaxX)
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
	text := c.ReadClipboard()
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
		return
	}
	kind := "text"
	if clipboard || strings.ContainsRune(text, '\t') {
		kind = "paste"
	}
	v.submitText(kind, text)
}

func (v *View) submitText(kind, text string) {
	v.scroll.Y = math.MaxFloat32
	if v.sample != nil {
		v.sample.insert(v, text)
		return
	}
	v.enqueue("input_terminal", object{"inputs": []object{{kind: object{"text": text}}}})
}

func (v *View) toolbar(c *ui.Context, grid ui.Element) {
	if v.issue != "" && !v.retry {
		ui.Text(c, v.issue).FontSize(14).TextColor(c.Theme().Danger)
	}
	if v.controls() {
		v.keyboard(c, grid)
		if v.paste != "" {
			v.confirmPaste(c, grid)
		}
		return
	}

	ui.Row(c).Height(48).Shrink(0).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		if !v.ended && !v.retry && !v.connected && v.client != nil && v.issue == "" {
			ui.Text(c, i18n.T("common_connecting")).Grow(1).Basis(0).FontSize(14).TextColor(c.Theme().TextMuted)
		}
		if v.screen.vt != nil && terminalButton(c, copyIcon, i18n.T("terminal_copy_screen"), false) {
			v.copyVisible(c, grid.Bounds())
		}
		if v.retry {
			if terminalButton(c, nil, i18n.T("terminal_reconnect"), true) {
				v.retry = false
				v.issue = ""
				go v.watch()
			}
		} else if v.connected && !v.ended && terminalButton(c, promptIcon, i18n.T("terminal_take_control"), true) {
			if v.sample != nil {
				v.lease = 1
				v.focus = true
			} else {
				v.enqueue("claim_terminal", object{})
			}
		}
	})
}

func terminalButton(c *ui.Context, icon *ui.SVG, label string, primary bool) bool {
	t := c.Theme()
	bg, ink := t.Surface, t.Text
	if primary {
		bg, ink = viewport.Primary(t)
	}
	b := ui.Row(c.Key(label)).Grow(1).Basis(0).MinWidth(0).FillHeight().Center().Gap(6).Radius(16).Background(bg).
		Role(ui.RoleButton).Label(label).Focusable().KeepFocus()
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(18, 18).TextColor(ink).Shrink(0)
		}
		ui.Text(c, label).FontSize(15).TextColor(ink).Shrink(1).SingleLine().Ellipsis("…")
	})
	return b.Clicked()
}

func (v *View) keyboard(c *ui.Context, grid ui.Element) {
	t := c.Theme()
	viewport.Strip(c.Key("keys")).Height(44).Shrink(0).FillWidth().Children(func() {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			for _, k := range keys {
				button := ui.Button(c.Key(k.label), k.label).KeepFocus().Height(44).MinWidth(44).PaddingX(10).Radius(12).
					Background(t.Surface).Border(0, t.Surface).Disabled(v.paste != "")
				if k.label == "Ctrl+C" {
					button.TextColor(t.Danger).Background(t.Danger.Alpha(.1))
				}
				if button.Clicked() && v.composing == "" && v.controls() && v.paste == "" {
					v.key(k.code)
					if v.controls() {
						grid.Focus()
					}
				}
			}
			key := func(s string) bool {
				return ui.Button(c.Key(s), s).KeepFocus().Height(44).Radius(12).Background(t.Surface).Border(0, t.Surface).
					Disabled(v.paste != "" || !v.controls()).Clicked()
			}
			if key(i18n.T("terminal_copy_screen")) {
				v.copyVisible(c, grid.Bounds())
			}
			if key(i18n.T("terminal_paste")) {
				v.pasteClipboard(c)
				if v.paste == "" {
					grid.Focus()
				}
			}
		})
	})
}

// A paste can contain several commands. Keep the complete, scrollable
// preview and the confirmation buttons separate from terminal input.
func (v *View) confirmPaste(c *ui.Context, grid ui.Element) {
	title := i18n.T("terminal_paste_into_terminal")
	cancel := func() { v.paste = "" }
	t := c.Theme()
	_, h := c.Size()
	_, _, bottom, _ := c.SafeArea()
	preview := strings.ReplaceAll(strings.ReplaceAll(v.paste, "\r\n", "\n"), "\r", "\n")
	height := float32(194+22*min(11, strings.Count(preview, "\n")+1)) + bottom
	viewport.Drawer(c.Key("terminal-paste"), title, height/max(1, h), cancel, func() {
		viewport.DrawerHeader(c, title, "", cancel)
		ui.Text(c, i18n.T("terminal_paste_warning")).FontSize(14).TextColor(t.TextMuted)
		viewport.Frame(c).Children(func() {
			viewport.Surface(c, ui.Scroll(c), nil, 0).Fill().Children(func() {
				ui.Text(c, preview).Font("monospace").FontSize(14).LineHeight(1.5).TextColor(t.Text).FillWidth().Padding(12)
			})
		})
		ui.Row(c).FillWidth().Height(48).Shrink(0).Gap(12).Children(func() {
			if terminalButton(c, nil, i18n.T("common_cancel"), false) {
				cancel()
			}
			if terminalButton(c, nil, i18n.T("terminal_confirm_paste"), true) && v.controls() && v.paste != "" {
				v.submitText("paste", v.paste)
				v.paste = ""
				grid.Focus()
			}
		})
	})
}

func (v *View) claimScreen(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Fill().Center().Gap(14).PaddingBottom(90).Children(func() {
		ui.Box(c).Size(54, 54).Radius(18).Background(t.Accent.Alpha(.09)).Center().Children(func() {
			ui.Icon(c, consoleIcon).Size(26, 26).TextColor(t.Accent)
		})
		ui.Text(c, i18n.T("terminal_claim_progress")).FontSize(16).TextColor(t.Text)
		if ui.Button(c, i18n.T("common_cancel")).Height(44).Radius(14).TextColor(t.Accent).Background(t.Accent.Alpha(.09)).Border(0, t.Surface).Clicked() {
			v.invalidate()
		}
	})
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
	return true
}

func (v *View) awaitingClaim() bool {
	return v.connected && (v.claiming || v.lease > 0 && !v.controls())
}
