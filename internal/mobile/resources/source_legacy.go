//go:build !mygo1

package resources

import (
	"strconv"

	"github.com/egoist/mygo/ui"
)

func (s *sourceRows) draw(c *ui.Context, i int, lines []string) {
	t := c.Theme()
	label := ""
	if s.number[i] > 0 {
		label = strconv.Itoa(s.number[i])
	}
	width := float32(max(2, len(strconv.Itoa(len(lines))))*8 + 4)
	row := ui.Row(c).FillWidth().Gap(10).MinHeight(24).AlignItems(ui.Start)
	if i >= s.hitStart && i < s.hitEnd {
		row.Background(t.Accent.Alpha(.14))
	}
	row.Children(func() {
		text(c, label, 14, t.TextMuted).Width(width).Shrink(0).TextAlign(ui.End).Font("monospace").FixedLineHeight(24)
		if lines[i] != "" {
			ui.RichText(c, s.spans(t, i, lines)...).Grow(1).Basis(0).Font("monospace").FontSize(14).FixedLineHeight(24).Selectable()
		}
	})
}
