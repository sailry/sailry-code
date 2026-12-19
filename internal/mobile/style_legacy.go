//go:build !mygo1

package mobile

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
)

type viewColor = ui.Color

var hexColor = ui.Hex
var rgbaColor = ui.RGBA

// The two ellipses are anchored to the window, independent of the keyboard,
// safe area and scroll position. A pinned header clips the same background.
func pageWash(c *ui.Context, x, y float32) {
	if c.Theme().Dark {
		return
	}
	w, h := c.Size()
	if w <= 0 || h <= 0 {
		return
	}
	ellipse := func(cx, cy, rx, ry float32, color ui.Color) {
		scale := h * ry / (w * rx)
		ui.Box(c).Absolute().Left(-x).Top(-y).Size(w, h/scale).IgnoreInput(true).ZIndex(-1).
			TransformOrigin(0, 0).Scale(1, scale).
			RadialGradient(ui.RadialGradient{Center: ui.Point{X: cx, Y: cy}, Radius: w * rx,
				Stops: []ui.GradientStop{{Color: color}, {Color: color.Alpha(0), At: 1}}})
	}
	left, right := sky, lavender
	if hue := c.Theme().Accent; hue != brands[0].day.Accent {
		left = skyTint.Mix(hue, .13)
		right = lavenderTint.Mix(hue, .17)
	}
	ellipse(0, .02, .4101, .4019, left)
	ellipse(.94, -.07, .4121, .4691, right)
}

func icon(c *ui.Context, svg *ui.SVG, size float32, color ui.Color) ui.Element {
	return ui.Icon(c, svg).Size(size, size).TextColor(color).Shrink(0)
}

func label(c *ui.Context, s string, size float32, color ui.Color) ui.Element {
	return ui.Text(c, s).FontSize(size).TextColor(color).MinWidth(0).SingleLine()
}

func button(e ui.Element, title string, tap func()) ui.Element {
	// Keep the keyboard geometry stable between touch-down and touch-up.
	// Otherwise iOS can move the target before the tap is dispatched.
	return e.KeepFocus().Role(ui.RoleButton).Label(title).OnClick(tap)
}

func circle(c *ui.Context, title string, s *ui.SVG, action func()) {
	t := c.Theme()
	button(ui.Box(c.Key(title)).Size(44, 44).Radius(22).Center().Background(t.Surface.Alpha(.82)).Border(1, t.Text.Alpha(.055)), title, action).Children(func() {
		i := icon(c, s, 21, t.Text)
		if s == arrow {
			i.Rotate(180)
		}
	})
}

func line(c *ui.Context, inset float32) {
	ui.Box(c).Height(1).Margin(0, min(inset, 16), 0, inset).Background(c.Theme().Border)
}

func hint(c *ui.Context, msg string) {
	ui.Text(c, msg).FontSize(14).TextColor(c.Theme().TextMuted).TextAlign(ui.Center).Padding(12, 16)
}

func primary(c *ui.Context, title string, action func()) {
	fill, ink := viewport.Primary(c.Theme())
	button(ui.Row(c.Key(title)).Height(52).Radius(16).FillWidth().Background(fill).Center(), title, action).Children(func() { label(c, title, 16, ink) })
}

func (a *app) chatAvatar(c *ui.Context, ch inbox.Chat, size float32) {
	if ch.BotID == "" && !ch.Group && ch.ProjectID == "" {
		ui.Box(c).Size(size, size).Radius(size * .34).Shrink(0).Background(c.Theme().Accent.Alpha(.1)).Center().Children(func() {
			ui.Image(c, mark).Size(size*.75, size*.75)
		})
		return
	}
	a.avatar(c, ch.BotID, ch.Group, size)
}

func (a *app) avatar(c *ui.Context, id string, group bool, size float32) {
	a.drawAvatar(c, id, group, size, false)
}

func (a *app) drawAvatar(c *ui.Context, id string, group bool, size float32, shortcut bool) {
	t := c.Theme()
	index := faceIndex(a.botIcon(id))
	tone := portraitTones[index]
	if group || id == "" {
		tone = t.Accent
	}
	box := ui.Box(c).Size(size, size).Shrink(0).Radius(size * .34).Background(tone.Alpha(.15)).Center()
	if shortcut {
		box.Radius(size/2).Background(t.Surface.Mix(tone, .17)).Shadow(0, 0, 0, 2, t.Surface.Alpha(.86))
	}
	box.Children(func() {
		switch {
		case group:
			members := a.overview.Members(inbox.Chat{BotID: id, Group: true})
			indexes := [3]int{0, 2, 1}
			for i, b := range members[:min(len(members), 3)] {
				indexes[i] = faceIndex(portrait(b))
			}
			if len(members) == 2 {
				for i, n := range indexes[:2] {
					at := size * []float32{.06, .39}[i]
					ui.Box(c.Key(i)).Absolute().Left(at).Top(at).Children(func() { ui.Image(c, faces[n]).Size(size*.55, size*.55) })
				}
				return
			}
			for i, n := range indexes {
				ui.Box(c.Key(i)).Absolute().Left(size * []float32{.04, .46, .25}[i]).Top(size * []float32{.09, .09, .45}[i]).Children(func() { ui.Image(c, faces[n]).Size(size*.5, size*.5) })
			}
		case id == "":
			icon(c, folder, size*.53, t.Accent)
		default:
			ui.Image(c, faces[index]).Size(size*.78, size*.78)
		}
	})
}

// The containing card decides the available height. Empty content
// never competes with a header action or claims the scroll gesture.
func (a *app) emptyContent(c *ui.Context, symbol *ui.SVG, title string) {
	if a.recovering() {
		return
	}
	ink := c.Theme().TextMuted
	ui.Column(c).FillWidth().Center().Gap(12).PaddingX(16).Children(func() {
		icon(c, symbol, 40, ink)
		ui.Text(c, title).FontSize(16).TextColor(ink).TextAlign(ui.Center).MaxLines(2).Ellipsis("…")
	})
}

func emptyState(c *ui.Context, g *ui.SVG, title, detail, action string, fn func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Grow(1).Basis(0).Center().PaddingX(20).Gap(15).Children(func() {
		ui.Box(c).Size(56, 56).Radius(19).Center().Background(t.Accent.Alpha(.09)).Children(func() { icon(c, g, 25, t.Accent) })
		ui.Text(c, title).TextColor(t.Text).FontSize(17).TextAlign(ui.Center).MaxLines(2).Ellipsis("…")
		if detail != "" {
			ui.Text(c, detail).FontSize(14).TextAlign(ui.Center).TextColor(t.TextMuted)
		}
		button(ui.Row(c).Height(44).PaddingX(22).Center().Radius(13).Background(t.Accent.Alpha(.1)), action, fn).Children(func() { label(c, action, 15, t.Accent) })
	})
}
