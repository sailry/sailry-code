//go:build mygo1

package resources

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (src *sourceRows) draw(c *ui.Context, i int, lines []string) {
	t := &s.Palette
	label := ""
	if src.number[i] > 0 {
		label = strconv.Itoa(src.number[i])
	}
	width := float32(max(2, len(strconv.Itoa(len(lines))))*8 + 4)
	row := ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.MinHeight(24), s.Align(s.Start))
	if i >= src.hitStart && i < src.hitEnd {
		row.Style(s.Background(t.Accent.Alpha(.14)))
	}
	row.Children(func() {
		text(c, label, 14, t.TextMuted).Style(s.Width(width), s.Shrink(0), s.TextAlign(s.End), s.Font("monospace"), s.FixedLineHeight(24))
		if lines[i] != "" {
			ui.RichText(func() { ui.Spans(func() []ui.Span { return src.spans(c.Theme(), i, lines) }) }).Style(s.Grow(1), s.Basis(0), s.Font("monospace"), s.FontSize(14), s.FixedLineHeight(24)).Selectable()
		}
	})
}
