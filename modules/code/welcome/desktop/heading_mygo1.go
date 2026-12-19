//go:build mygo1

package desktop

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func heading(c *ui.Context, width float32, effects bool) {
	mark := min(float32(len(lettering[0])*6), width*.85)
	title := min(float32(34), width/13)
	brand := func() style.Color { return theme.Of(c).Primary }
	ink := func() style.Color { return theme.Of(c).Foreground }
	ui.Column().Key("heading").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(22)).Children(func() {
		logo := ui.Box().Style(style.Width(mark), style.Height(mark*float32(len(lettering))/float32(len(lettering[0])))).Label("Sailry")
		ui.Effect(func() {
			p := theme.Of(c)
			logo.Draw(func(pt *ui.Painter, r ui.Rect) { wordmark(pt, r, p, effects) })
		})
		ui.Row().Style(style.Align(style.Center)).Children(func() {
			ui.Text(func() string { return i18n.T(c, "code_welcome_title") }).Style(style.FontSize(title), style.TextColor(ink))
			ui.Column().Children(func() {
				ui.Text(func() string { return i18n.T(c, "code_welcome_accent") }).Style(style.FontSize(title), style.TextColor(brand))
				ui.Icon(underline).Style(style.Position(style.Absolute), style.Bottom(-3), style.Width(style.Fill), style.Height(6), style.TextColor(brand))
			})
			ui.Text(func() string { return i18n.T(c, "code_welcome_question") }).Style(style.FontSize(title), style.TextColor(ink))
		})
	})
}

func projectAvatar(c *ui.Context, size float32) {
	ui.Box().Style(style.Size(size)).Children(func() {
		ui.Icon(folder).Style(style.Size(size), style.TextColor(func() style.Color { return theme.Of(c).Primary }))
		ui.Icon(folderLiner).Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Size(size), style.TextColor(func() style.Color {
			p := theme.Of(c)
			if p.Dark {
				return p.Foreground
			}
			return p.Background
		}))
	})
}
