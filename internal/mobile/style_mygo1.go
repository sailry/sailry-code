//go:build mygo1

package mobile

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewColor = s.Color

var hexColor = s.Hex
var rgbaColor = s.RGBA
var centerContent = s.Of(s.Align(s.Center), s.Justify(s.Center))

// The two ellipses stay anchored to the window as keyboard insets change.
func pageWash(c *ui.Context) {
	ellipse := func(cx, cy, rx, ry float32, base, blend s.Color, amount float32) {
		ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Origin(0, 0), s.ZIndex(-1), s.Dynamic(func() s.Attr {
			t := c.Theme()
			size, in := c.Size().Get(), c.SafeArea().Get()
			w, h := size.Width, size.Height
			if t.Dark || w <= 0 || h <= 0 {
				return s.Size(0)
			}
			color := base
			if t.Accent != brands[0].day.Accent {
				color = blend.Mix(t.Accent, amount)
			}
			scale := h * ry / (w * rx)
			return s.Of(s.Left(-in.Left), s.Top(-in.Top), s.Width(w), s.Height(h/scale), s.ScaleY(scale), ui.GradientFill(ui.RadialGradient{Center: ui.Point{X: cx, Y: cy}, Radius: w * rx, Stops: []ui.GradientStop{{Color: color}, {Color: color.Alpha(0), At: 1}}}))
		}))
	}
	ellipse(0, .02, .4101, .4019, sky, skyTint, .13)
	ellipse(.94, -.07, .4121, .4691, lavender, lavenderTint, .17)
}
func icon(_ *ui.Context, svg *ui.SVG, size float32, color s.Color) ui.Element {
	return ui.Icon(svg).Style(s.Size(size), s.TextColor(color), s.Shrink(0))
}
func label(_ *ui.Context, text string, size float32, color s.Color) ui.Element {
	return ui.Text(text).Style(s.FontSize(size), s.TextColor(color), s.MinWidth(0), s.SingleLine(true))
}
func button(e ui.Element, title string, tap func()) ui.Element {
	return e.KeepFocus().Role(ui.RoleButton).Label(title).OnClick(tap)
}
func circle(c *ui.Context, title string, svg *ui.SVG, action func()) {
	button(ui.Box().Style(s.Size(44), s.Radius(22), centerContent, s.Background(s.Palette.Surface.Alpha(.82)), s.BorderWidth(1), s.BorderColor(s.Palette.Text.Alpha(.055))), title, action).Children(func() {
		i := icon(c, svg, 21, s.Palette.Text)
		if svg == arrow {
			i.Style(s.Rotate(180))
		}
	})
}
func line(_ *ui.Context, inset float32) {
	ui.Box().Style(s.Height(1), s.Margin(0, min(inset, 16), 0, inset), s.Background(s.Palette.Border))
}
func hint(_ *ui.Context, msg string) {
	ui.Text(msg).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center), s.Padding(12, 16))
}
func primary(c *ui.Context, title string, action func()) {
	button(ui.Row().Style(s.Height(52), s.Radius(16), s.Width(s.Fill), s.Background(func() s.Color { fill, _ := viewport.Primary(c.Theme()); return fill }), centerContent), title, action).Children(func() {
		ui.Text(title).Style(s.FontSize(16), s.SingleLine(true), s.MinWidth(0), s.TextColor(func() s.Color { _, ink := viewport.Primary(c.Theme()); return ink }))
	})
}
func (a *app) chatAvatar(c *ui.Context, ch inbox.Chat, size float32) {
	if ch.BotID == "" && !ch.Group && ch.ProjectID == "" {
		ui.Box().Style(s.Size(size), s.Radius(size*.34), s.Shrink(0), s.Background(s.Palette.Accent.Alpha(.1)), centerContent).Children(func() { ui.Image(mark).Style(s.Size(size * .75)) })
		return
	}
	a.avatar(c, ch.BotID, ch.Group, size)
}
func (a *app) avatar(c *ui.Context, id string, group bool, size float32) {
	a.drawAvatar(c, id, group, size, false)
}

func (a *app) drawAvatar(c *ui.Context, id string, group bool, size float32, shortcut bool) {
	type portraitKey struct {
		index, count int
		members      [3]int
	}
	ui.DynamicOn(func() portraitKey {
		a.observe()
		k := portraitKey{index: faceIndex(a.botIcon(id)), members: [3]int{0, 2, 1}}
		if group {
			members := a.overview.Members(inbox.Chat{BotID: id, Group: true})
			k.count = min(3, len(members))
			for i, b := range members[:k.count] {
				k.members[i] = faceIndex(portrait(b))
			}
		}
		return k
	}, func(k portraitKey) {
		tone := portraitTones[k.index]
		if group || id == "" {
			tone = s.Palette.Accent
		}
		box := ui.Box().Style(s.Size(size), s.Shrink(0), s.Radius(size*.34), s.Background(tone.Alpha(.15)), centerContent)
		if shortcut {
			box.Style(s.Radius(size/2), s.Background(func() s.Color { t := c.Theme(); return t.Surface.Mix(t.Resolve(tone), .17) }), s.Shadow(s.BoxShadow{Spread: 2, Color: s.Palette.Surface.Alpha(.86)}))
		}
		box.Children(func() {
			switch {
			case group:
				for i, n := range k.members {
					x, y, ratio := []float32{.04, .46, .25}[i], []float32{.09, .09, .45}[i], float32(.5)
					if k.count == 2 {
						if i == 2 {
							break
						}
						x = []float32{.06, .39}[i]
						y = x
						ratio = .55
					}
					ui.Image(faces[n]).Style(s.Position(s.Absolute), s.Left(size*x), s.Top(size*y), s.Size(size*ratio))
				}
			case id == "":
				icon(c, folder, size*.53, s.Palette.Accent)
			default:
				ui.Image(faces[k.index]).Style(s.Size(size * .78))
			}
		})
	})
}
func (a *app) emptyContent(c *ui.Context, symbol *ui.SVG, title string) {
	ui.Show(func() bool { a.observe(); return !a.recovering() }, func() {
		ui.Column().Style(s.Width(s.Fill), centerContent, s.Gap(12), s.PaddingX(16)).Children(func() {
			icon(c, symbol, 40, s.Palette.TextMuted)
			ui.Text(title).Style(s.FontSize(16), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center), s.MaxLines(2), s.Ellipsis("…"))
		})
	})
}
func emptyState(c *ui.Context, g *ui.SVG, title, detail, action string, fn func()) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), centerContent, s.PaddingX(20), s.Gap(15)).Children(func() {
		ui.Box().Style(s.Size(56), s.Radius(19), centerContent, s.Background(s.Palette.Accent.Alpha(.09))).Children(func() { icon(c, g, 25, s.Palette.Accent) })
		ui.Text(title).Style(s.TextColor(s.Palette.Text), s.FontSize(17), s.TextAlign(s.Center), s.MaxLines(2), s.Ellipsis("…"))
		if detail != "" {
			hint(c, detail)
		}
		button(ui.Row().Style(s.Height(44), s.PaddingX(22), centerContent, s.Radius(13), s.Background(s.Palette.Accent.Alpha(.1))), action, fn).Children(func() { label(c, action, 15, s.Palette.Accent) })
	})
}
