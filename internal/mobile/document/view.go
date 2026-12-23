package document

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// Reader belongs to a single document. Returning from a nested link
// restores the reading position without reapplying the initial anchor.
type Reader struct {
	Anchor     string
	ShowSource bool
	readerState
}

// View keeps the scroll region between the fixed title and any action bar.
func (r *Reader) View(c *ui.Context, window *mygo.Window, body Content, links Links) {
	r.ViewWithSource(c, window, body, links, func() { r.sourceView(c, body.Text) })
}

func readerTheme(theme *markdown.Theme) {
	theme.FontSize = 15
	theme.Text = s.Palette.TextMuted
	theme.Code, theme.Link = s.Palette.Text, s.Palette.Accent
	theme.CodeSize = .93
	theme.LineHeight = 1.55
	theme.BlockSpacing = .9
	theme.CodeBlockRadius = 14
	theme.CodeBlockBackground = s.Palette.TextMuted.Alpha(.08)
	for i := range theme.Headings {
		theme.Headings[i].Color = s.Palette.Text
		theme.Headings[i].Size = []float32{1.65, 1.23, 1.12, 1.06, 1, 1}[i]
		theme.Headings[i].Rule = false
	}
}
