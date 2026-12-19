package document

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

// Page covers the current screen without replacing its navigation owner.
// Back therefore still goes through the caller's edit and nesting guards.
func Page(c *ui.Context, title string, back, body func()) {
	top, right, bottom, left := c.SafeArea()
	ui.Overlay(c, func() {
		page := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().Role(ui.RoleDialog).Label(title).
			Background(c.Theme().Background).Padding(top+4, right+12, bottom+10, left+12).Gap(8)
		if page.OverlayShortcut(0, ui.KeyEscape) {
			back()
			return
		}
		page.Children(body)
	})
}

func (f Format) LimitMessage() string {
	return i18n.With("file_preview_limit", "limit", strconv.FormatInt(f.Limit()>>10, 10))
}

func (r *Reader) Toggle(c *ui.Context) {
	title := i18n.T("file_source")
	if r.ShowSource {
		title = i18n.T("file_preview")
	}
	ui.Box(c.Key("source-toggle")).Height(44).MinWidth(44).Shrink(0).Center().Role(ui.RoleButton).Label(title).
		OnClick(func() { r.ShowSource = !r.ShowSource }).Children(func() {
		ui.Text(c, title).FontSize(15).TextColor(c.Theme().Accent)
	})
}

// SplitSource bounds shaping cost for long lines (including minified HTML).
// Continuations have no line number. Editing and export use the original text.
func SplitSource(s string) ([]string, []int) {
	var lines []string
	var numbers []int
	n := 0
	for line := range strings.SplitSeq(s, "\n") {
		n++
		label := n
		for len(line) > 1024 {
			i := 1024
			for i > 0 && !utf8.RuneStart(line[i]) {
				i--
			}
			if i == 0 {
				i = 1024
			}
			lines = append(lines, line[:i])
			numbers = append(numbers, label)
			label = 0
			line = line[i:]
		}
		lines = append(lines, line)
		numbers = append(numbers, label)
	}
	return lines, numbers
}

func (r *Reader) sourceView(c *ui.Context, text string) {
	frame := viewport.Frame(c.Key("source"))
	lines := ui.Local(frame, "lines", func() []string {
		chunks, _ := SplitSource(text)
		return chunks
	})
	frame.Children(func() {
		viewport.List(c, &r.source, len(*lines), func(i int) {
			ui.Column(c).FillWidth().PaddingX(16).MinHeight(23).Children(func() {
				ui.Text(c, (*lines)[i]).Font("monospace").FontSize(15).FixedLineHeight(23).TextColor(c.Theme().Text).Selectable()
			})
		}).Fill().Clip().Scrollbars(true).ScrollbarInsets(14, 3)
	})
}
