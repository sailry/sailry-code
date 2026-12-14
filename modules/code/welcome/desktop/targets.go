package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var folder = ui.MustParseSVG([]byte(`<svg viewBox="0 0 40 40"><path fill="currentColor" opacity=".68" d="M3 11Q3 7 7 7H15L20 12H33Q37 12 37 16V29H3Z"/><rect x="3" y="16" width="34" height="18" rx="3" fill="currentColor"/></svg>`))

var folderLiner = ui.MustParseSVG([]byte(`<svg viewBox="0 0 40 40"><path fill="currentColor" d="M6 16Q6 14 9 14H31Q34 14 34 16Z"/></svg>`))

func projectAvatar(c *ui.Context, size float32) {
	p := theme.Of(c)
	liner := p.Background
	if p.Dark {
		liner = p.Foreground
	}
	ui.Box(c).Size(size, size).Children(func() {
		ui.Icon(c, folder).Size(size, size).TextColor(p.Primary)
		ui.Icon(c, folderLiner).Absolute().Left(0).Top(0).Size(size, size).TextColor(liner)
	})
}
