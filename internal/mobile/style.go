package mobile

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/contacts"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
	"github.com/sailry/sailry-code/internal/mobile/viewport"
	"github.com/sailry/sailry-code/internal/mobile/wire"
	sdk "github.com/sailry/sailry-harness/sdk/mobile"
)

//go:embed mark.svg
var markData []byte
var mark = ui.MustParseSVG(markData)

var dockShadow = ui.RGBA(0, 0, 0, .13)
var composerShadow = ui.RGBA(26, 48, 82, .07)
var sky, lavender = ui.Hex("#d6edff"), ui.Hex("#ded9ff")
var outgoingText = ui.Hex("#ffffff")
var boxShade = ui.Hex("#101115")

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
		left = ui.Hex("#eaf9ff").Mix(hue, .13)
		right = ui.Hex("#fff2fb").Mix(hue, .17)
	}
	ellipse(0, .02, .4101, .4019, left)
	ellipse(.94, -.07, .4121, .4691, right)
}

func palette(dark bool, accent ui.Color) *ui.Theme {
	t := ui.LightTheme()
	t.Background = ui.Hex("#f5f7fb")
	t.Surface = ui.Hex("#ffffff")
	t.Text = ui.Hex("#1c2230")
	t.TextMuted = ui.Hex("#626c7e")
	t.SurfaceHover = ui.Hex("#f0f2f8")
	t.Success = ui.Hex("#168263")
	t.Warning = ui.Hex("#a85a09")
	t.Border = ui.Hex("#e9ecf3")
	if dark {
		t = ui.DarkTheme()
		t.Background = ui.Hex("#111111")
		t.Surface = ui.Hex("#202020")
		t.SurfaceHover = ui.Hex("#2a2a2a")
		t.Text = ui.Hex("#f1f1f1")
		t.Success = ui.Hex("#64d3a4")
		t.TextMuted = ui.Hex("#acacac")
		t.Warning = ui.Hex("#ffbd60")
		t.Border = ui.Hex("#2c2c2c")
	}
	t.Accent = accent
	t.AccentHover = accent.Mix(t.Text, .065)
	t.AccentPressed = accent.Mix(t.Text, .13)
	t.AccentText = t.Surface
	t.FontSize = 16
	return t
}

type brandColor struct {
	key        string
	name       i18n.Key
	day, night *ui.Theme
	nightFill  ui.Color
}

func brand(key string, name i18n.Key, day, night, fill string) brandColor {
	b := brandColor{key, name, palette(false, ui.Hex(day)), palette(true, ui.Hex(night)), ui.Hex(fill)}
	viewport.RegisterPrimary(b.night, b.nightFill, outgoingText)
	return b
}

var brands = []brandColor{
	brand("sail", i18n.Key("color_sail_blue"), "#435fe2", "#99b1ff", "#4056c2"),
	brand("iris", i18n.Key("color_iris"), "#794dc7", "#c1a0ff", "#7041bd"),
	brand("berry", i18n.Key("color_rose"), "#b63773", "#f793c0", "#a02c65"),
	brand("maple", i18n.Key("color_maple"), "#b14a15", "#ffac78", "#ac4518"),
	brand("lagoon", i18n.Key("color_jade"), "#087962", "#66d6b6", "#08745c"),
	brand("ocean", i18n.Key("color_lake_blue"), "#0c6ba7", "#77c9fa", "#09639c"),
}

func (a *app) color() brandColor {
	for _, b := range brands {
		if a.brand == b.key {
			return b
		}
	}
	return brands[0]
}

// Dark themes need a brighter text tint and a deeper fill behind white text.
func accentFill(t *ui.Theme) ui.Color {
	fill, _ := viewport.Primary(t)
	return fill
}

func glyph(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24' fill='none' stroke='currentColor' stroke-width='1.7' stroke-linecap='round' stroke-linejoin='round'>" + paths + "</svg>"))
}

var (
	bookIcon    = glyph("<path d='M12 6Q7 3 2 5v14q5-2 10 1 5-3 10-1V5q-5-2-10 1v14'/>")
	alertIcon   = glyph("<path d='M10.3 4a2 2 0 0 1 3.4 0l8.1 14a2 2 0 0 1-1.7 3H3.9a2 2 0 0 1-1.7-3Z M12 9v4m0 4h.01'/>")
	clockIcon   = glyph("<circle cx='12' cy='12' r='9'/><path d='M12 7v5l4 2'/>")
	checkCircle = glyph("<circle cx='12' cy='12' r='9'/><path d='m8 12 3 3 5-6'/>")
	listIcon    = glyph("<path d='m2 5 2 2 3-4M10 5h11M2 12l2 2 3-4m3 2h11m-11 7h11'/><circle cx='4' cy='19' r='1.5'/>")
	infoIcon    = glyph("<circle cx='12' cy='12' r='9'/><path d='M12 11v5m0-9v.5'/>")
	bellIcon    = glyph("<path d='M5 10a7 7 0 1 1 14 0v4l2 3H3l2-3zM10 20a2.5 2.5 0 0 0 4 0'/>")
	archiveIcon = glyph("<path d='M4 8v13h16V8M2 3h20v5H2Zm7 10h6'/>")
	messages    = glyph("<path d='M4 17A10 9 0 1 1 9 20L3 22Z M8 12h.1 M12 12h.1 M16 12h.1'/>")
	bots        = glyph("<rect x='4' y='7' width='16' height='13' rx='3'/><path d='M12 7V3H9M9 12v3m6-3v3M2 13h2m16 0h2'/>")
	folder      = glyph("<path d='M2 7V6Q2 4 4 4H9L12 7H20Q22 7 22 9V18Q22 20 20 20H4Q2 20 2 18Z'/>")
	person      = glyph("<circle cx='12' cy='8' r='5'/><path d='M3 21a9 8 0 0 1 18 0'/>")
	arrow       = glyph("<path d='M9 6l6 6-6 6'/>")
	search      = glyph("<circle cx='10.5' cy='10.5' r='7.7'/><path d='M16 16l6 6'/>")
	compose     = glyph("<path d='M12 4H6Q3 4 3 7V18Q3 21 6 21H17Q20 21 20 18V12M10 14l1-4 8-8 3 3-8 8Z'/>")
	screen      = glyph("<rect x='2' y='3' width='20' height='14' rx='2'/><path d='M12 17v4m-4 0h8'/>")
	scan        = glyph("<path d='M3 8V5Q3 3 5 3H8M16 3H19Q21 3 21 5V8M3 16v3Q3 21 5 21H8M16 21h3Q21 21 21 19V16M7 12h10'/>")
	appearance  = glyph("<circle cx='12' cy='12' r='9'/><path d='M12 3a9 9 0 0 1 0 18Z' fill='currentColor'/>")
	prompt      = glyph("<path d='M4 6l6 6-6 6m9 0h7'/>")
	send        = glyph("<path d='M12 20V4m-7 7 7-7 7 7'/>")
	stop        = glyph("<rect x='6' y='6' width='12' height='12' rx='2' fill='currentColor'/>")
	check       = glyph("<path d='M4 12l5 5L20 6'/>")
	plus        = glyph("<path d='M12 4v16M4 12h16'/>")
	tasksIcon   = glyph("<rect x='4' y='4' width='16' height='17' rx='4'/><path d='M8 4V2m8 2V2M8 12l3 3 5-6'/>")
	branchIcon  = glyph("<circle cx='6' cy='5' r='2.5'/><circle cx='18' cy='7' r='2.5'/><circle cx='6' cy='19' r='2.5'/><path d='M6 8v8m12-6c0 5-12 2-12 7'/>")
	portsIcon   = glyph("<circle cx='6' cy='12' r='3'/><circle cx='18' cy='5' r='3'/><circle cx='18' cy='19' r='3'/><path d='M9 11l6-5M9 13l6 5'/>")
	shieldIcon  = glyph("<path d='M12 3l8 3v5c0 5-3 8-8 11-5-3-8-6-8-11V6z'/><path d='m9 12 2 2 4-4'/>")
	modelsIcon  = glyph("<rect x='5' y='5' width='14' height='14' rx='3'/><rect x='9' y='9' width='6' height='6' rx='1'/><path d='M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3M19 9h3m-3 6h3'/>")
	usageIcon   = glyph("<path d='M4 3v17h17M9 15v-4m5 4V5m5 10V8'/>")
	moreIcon    = glyph("<circle cx='5' cy='12' r='1'/><circle cx='12' cy='12' r='1'/><circle cx='19' cy='12' r='1'/>")
	closeIcon   = glyph("<path d='M6 6l12 12M6 18L18 6'/>")
)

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

// Portraits are drawn at the target scale, with room for group members.
var faces = []*ui.SVG{
	face("M4 14C4 10 7 3 11 3S20 10 20 15C20 23 4 23 4 14Z", "#ec89c7"),
	face("M12 2L15.6 8L23 10L18 15L19 22L12 19L5 22L6 15L1 10L8 8Z", "#f7da7d"),
	face("M2 12Q2 2 12 2T22 12T12 22T2 12", "#69bcfa"),
	face("M12 3Q17 1 18 6Q24 7 21 13Q23 19 17 19Q12 24 8 20Q2 21 3 15Q-1 10 5 8Q6 2 12 3", "#63d9a5"),
	face("M3 12C3 0 21 0 21 12V20L17 22L13 19L9 22L6 19L3 21Z", "#bda2fa"),
}

func face(path, color string) *ui.SVG {
	return ui.MustParseSVG([]byte("<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 24 24'><path fill='" + color + "' d='" + path + "'/><g fill='#21203e'><ellipse cx='9' cy='13' rx='1.4' ry='1.7'/><ellipse cx='15' cy='13' rx='1.4' ry='1.7'/></g></svg>"))
}

func portrait(b inbox.Bot) string {
	icon := wire.String(sdk.ObjectAt(b.Profile, "appearance"), "icon")
	if contacts.IconIndex(icon) >= 0 {
		return icon
	}
	return b.ID
}

func (a *app) botIcon(id string) string {
	if id != "" {
		for _, b := range a.overview.Bots {
			if b.ID == id {
				return portrait(b)
			}
		}
	}
	return id
}

func faceIndex(id string) int {
	index := contacts.IconIndex(id)
	if index < 0 {
		index = 0
		for _, r := range id {
			index = (index*31 + int(r)) % len(faces)
		}
	}
	return index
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
	tone := []ui.Color{ui.Hex("#ef85c9"), ui.Hex("#efb837"), ui.Hex("#4daeff"), ui.Hex("#47ce9c"), ui.Hex("#ab83ff")}[index]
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
