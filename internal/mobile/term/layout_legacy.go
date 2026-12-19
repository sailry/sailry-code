//go:build !mygo1

package term

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type termColor = ui.Color

var rgb = ui.RGB

type viewUI struct{ scroll *ui.ScrollState }

func newViewUI() viewUI           { return viewUI{scroll: &ui.ScrollState{}} }
func (*View) changed()            {}
func (v *View) scrollY(y float32) { v.scroll.Y = y }
func (v *View) offsets() (float32, float32) {
	return min(v.scroll.X, v.scroll.MaxX), min(v.scroll.Y, v.scroll.MaxY)
}
func readClipboard(c *ui.Context) string                 { return c.ReadClipboard() }
func drawCursor(p *ui.Painter, b ui.Rect, ink termColor) { p.Stroke(b, ink, 1, 1) }
func glyph(text, font string, ink termColor, underline, italic, strike bool) ui.Span {
	return ui.Span{Text: text, Font: font, Size: 14, Color: ink, Underline: underline, Italic: italic, Strikethrough: strike}
}
func (v *View) Draw(c *ui.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.awaitingClaim() {
		v.claimScreen(c)
		return
	}
	_, height := c.Size()
	top, _, bottom, _ := c.SafeArea()
	// In landscape the keyboard can leave barely enough room for the
	// toolbar and a few lines. Keep the same focused grid while resizing.
	room := height - top - bottom
	compact := room < 250
	panel := ui.Column(c).Fill().PaddingX(12).PaddingTop(10).PaddingBottom(8).Gap(9)
	if compact {
		panel.PaddingTop(2).PaddingBottom(2).Gap(4)
	}
	panel.Children(func() {
		var grid ui.Element
		viewport.Frame(c).PaddingX(20).Children(func() {
			if !compact {
				v.statusBar(c)
			}
			if v.scroll.Y >= v.scroll.MaxY-1 {
				v.scroll.Y = math.MaxFloat32
			}
			grid = viewport.Surface(c, ui.ScrollBoth(c.Key("terminal-grid")).FillWidth().Grow(1).Basis(0).MinHeight(0).Clip(), v.scroll, 0).Draw(v.paint).Label(i18n.T("chat_terminal"))
			v.resize(c, grid.Bounds(), c.AnimationFrame, c.After)
			history := v.screen.history()
			if v.controls() && v.screen.vt != nil {
				if v.focus {
					grid.Focus()
					v.focus = false
				}
				pos := v.screen.vt.CursorPosition()
				grid.Focusable().FocusRing(false).Capitalize(ui.CapitalizeNone).Autocorrect(false).HandleInput(v.input).TextCaret(ui.Rect{
					X: float32(pos.X*cellWidth) - v.scroll.X, Y: float32((pos.Y+history)*cellHeight) - min(v.scroll.Y, v.scroll.MaxY), W: cellWidth, H: cellHeight,
				})
			} else {
				v.composing = ""
			}
			grid.Children(func() {
				ui.Box(c).Width(float32(v.screen.cols * cellWidth)).Height(float32((history + v.screen.rows) * cellHeight)).Shrink(0)
			})
			if room >= 290 {
				v.screenBar(c)
			}
		})
		if v.command == "paste" && v.controls() && v.paste == "" {
			v.pasteClipboard(c)
		}
		if (grid.LongPressed() || v.command == "copy") && v.paste == "" {
			v.copyVisible(c, grid.Bounds())
		}
		v.command = ""
		v.toolbar(c, grid)
		if v.notice != "" && v.until.IsZero() {
			v.until = c.Now().Add(2 * time.Second)
		}
		if delay := v.until.Sub(c.Now()); delay > 0 {
			ui.Text(c, v.notice).FontSize(14).TextColor(c.Theme().Text).Background(c.Theme().Surface).Radius(10).Padding(8, 12).Absolute().Top(10).Left(12).Right(12).TextAlign(ui.Center).IgnoreInput(true)
			c.After(delay)
		}
	})
}

func (v *View) statusBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Height(46).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, consoleIcon).Size(20, 20).TextColor(t.Text)
		name := v.project
		if name == "" {
			name = i18n.T("chat_terminal")
		}
		ui.Text(c, name).SingleLine().Ellipsis("…").FontSize(15).TextColor(t.Text).Shrink(1).MinWidth(0)
		if v.sample != nil {
			ui.Text(c, "zsh").FontSize(14).TextColor(t.TextMuted)
		}
		ui.Box(c).Grow(1)
		status, ink := i18n.T("file_read_only"), t.TextMuted
		switch {
		case v.controls():
			status, ink = i18n.T("terminal_in_control"), t.Success
		case v.ended:
			status = i18n.T("terminal_ended")
		case v.retry:
			status, ink = i18n.T("terminal_disconnected"), t.Warning
		case v.claiming:
			status = i18n.T("terminal_claim_status")
		case !v.connected && v.client != nil:
			status = i18n.T("terminal_connecting")
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(4, 10).Background(ink.Alpha(.1)).Radius(11).Children(func() {
			if v.controls() || v.retry {
				ui.Box(c).Size(7, 7).Radius(4).Background(ink)
			} else if v.connected && !v.ended {
				ui.Icon(c, shieldIcon).Size(15, 15).TextColor(ink)
			}
			ui.Text(c, status).SingleLine().FontSize(14).TextColor(ink)
		})
	})
	ui.Box(c).FillWidth().Height(1).Shrink(0).Background(t.TextMuted.Alpha(.14)).MarginBottom(2)
}
func (v *View) screenBar(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Height(40).Shrink(0).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
		mark, host := hostIcon, v.computer
		if v.retry {
			mark = disconnectedIcon
			if !v.disconnected.IsZero() {
				host = i18n.With("terminal_last_connected", "time", v.disconnected.Format("15:04"))
			}
		}
		ui.Icon(c, mark).Size(17, 17).TextColor(t.TextMuted)
		ui.Text(c, host).SingleLine().Ellipsis("…").Grow(1).Basis(0).FontSize(14).TextColor(t.TextMuted)
		if v.screen.vt != nil {
			ui.Text(c, fmt.Sprintf("%d × %d", v.screen.cols, v.screen.rows)).FontSize(14).TextColor(t.TextMuted)
		}
	})
}

// HeaderAction exposes the keyboard toggle only while this page holds the
// current terminal lease. The grid consumes focus requests in Draw.
func (v *View) HeaderAction(c *ui.Context) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.controls() {
		ui.Box(c).Width(44)
		return
	}
	t := c.Theme()
	key := ui.Box(c).Size(44, 44).Radius(22).Center().Background(t.Surface.Alpha(.82)).Border(1, t.Text.Alpha(.055)).
		Focusable().FocusRing(false).Role(ui.RoleButton).Label(i18n.T("terminal_keyboard")).Disabled(v.paste != "")
	if key.KeepFocus().Clicked() {
		if c.FocusTakesText() {
			key.Focus()
		} else {
			v.focus = true
		}
	}
	key.Children(func() { ui.Icon(c, keyboardIcon).Size(21, 21).TextColor(t.Text) })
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
