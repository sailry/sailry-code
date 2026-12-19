//go:build !mygo1

package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func heading(c *ui.Context, width float32, effects bool) {
	p := theme.Of(c)
	brand := p.Primary
	mark := min(float32(len(lettering[0])*6), width*.85)
	title := min(float32(34), width/13)
	ui.Column(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(22).Children(func() {
		ui.Box(c).Size(mark, mark*float32(len(lettering))/float32(len(lettering[0]))).Label("Sailry").Draw(func(pt *ui.Painter, r ui.Rect) {
			wordmark(pt, r, p, effects)
		})
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T(c, "code_welcome_title")).FontSize(title).TextColor(p.Foreground)
			ui.Column(c).Children(func() {
				ui.Text(c, i18n.T(c, "code_welcome_accent")).FontSize(title).TextColor(brand)
				ui.Icon(c, underline).Absolute().Bottom(-3).FillWidth().Height(6).TextColor(brand)
			})
			ui.Text(c, i18n.T(c, "code_welcome_question")).FontSize(title).TextColor(p.Foreground)
		})
	})
}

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
