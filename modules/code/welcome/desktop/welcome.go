// Package desktop renders the shared project and contact draft screen for Sailry Code.
package desktop

import (
	"embed"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

//go:embed locales/*.yml
var locales embed.FS

func Register(a *desktop.Assembly) {
	a.Locales = append(a.Locales, locales)
	desktop.WithWelcome(render)(a)
}

func render(c *ui.Context, w desktop.WelcomeContext) bool {
	if w.RenderWithStarters == nil {
		return false
	}
	scroll := ui.Scroll(c.Key("welcome")).Grow(1)
	bounds := scroll.LayoutBounds()
	width := min(bounds.W, 800)
	scroll.Children(func() {
		page := ui.Column(c).FillWidth().MaxWidth(800).MinHeight(bounds.H).Margin(0, ui.Auto)
		if bounds.H <= 0 || width <= 0 {
			page.Opacity(0)
			c.Invalidate()
			width = 800
		}
		page.Padding(30, 0).Justify(ui.Center).Children(func() {
			heading(c, width, w.Effects)
			var draw func(*ui.Context)
			if !w.Compact {
				cards := w.Starters
				if w.TargetID != "" {
					cards = contactCards(c, w)
				}
				if len(cards) > 0 {
					draw = func(c *ui.Context) { fan(c, width-48, cards) }
				}
			}
			var height float32
			if draw != nil {
				height = fanHeight
			}
			w.RenderWithStarters(height, draw)
			if len(w.Targets) > 0 {
				destinations(c, width, w)
			}
		})
	})
	return true
}

func contactCards(c *ui.Context, w desktop.WelcomeContext) []desktop.WelcomeStarter {
	prefix := "code_welcome_bot"
	for _, t := range w.Targets {
		if t.ID == w.TargetID && t.Group {
			prefix = "code_welcome_team"
			break
		}
	}
	cards := make([]desktop.WelcomeStarter, 5)
	for i := range cards {
		key := prefix + strconv.Itoa(i)
		prompt := i18n.T(c, key+"_prompt")
		cards[i] = desktop.WelcomeStarter{Label: i18n.T(c, key), Run: func() { w.FillPrompt(prompt) }}
	}
	return cards
}

// Each filled cell in the wordmark normally contains four square dots.
var lettering = [...]string{
	"##### ##### ### #     ##### #   #    ##### ##### ####  #####",
	"#     #   #  #  #     #   # #   #    #     #   # #   # #    ",
	"#     #   #  #  #     #   #  # #     #     #   # #   # #    ",
	"##### #####  #  #     #####   #      #     #   # #   # #### ",
	"    # #   #  #  #     # #     #      #     #   # #   # #    ",
	"    # #   #  #  #     #  #    #      #     #   # #   # #    ",
	"##### #   # ### ##### #   #   #      ##### ##### ####  #####",
}

var underline = ui.MustParseSVG([]byte(`<svg viewBox="0 0 120 6"><path fill="currentColor" d="M2 5Q55 -2 118 2Q54 2 2 6Z"/></svg>`))

const sweepPeriod = 6 * time.Second

func wordmark(pt *ui.Painter, r ui.Rect, p *theme.Palette, effects bool) {
	// Snap the pitch once. Rounding the edges of each dot independently
	// makes adjacent rows and columns appear to have different weights.
	scale := pt.Scale()
	cell := r.W * scale / float32(len(lettering[0]))
	dots := 2
	if cell < 6 {
		// At low resolution use one solid dot per cell instead of a faint
		// pair of one-pixel dots.
		dots = 1
	}
	pitch := float32(int(cell) / dots)
	if pitch == 0 {
		pitch = cell
	}
	var gap float32
	if pitch >= 2 {
		gap = max(1, float32(math.Round(float64(pitch/6))))
	}
	size := (pitch - gap) / scale
	step := pitch / scale
	origin := func(start, span float32, cells int) float32 {
		px := (start+span/2)*scale - (float32(cells*dots)*pitch-gap)/2
		return float32(math.Round(float64(px))) / scale
	}
	left := origin(r.X, r.W, len(lettering[0]))
	top := origin(r.Y, r.H, len(lettering))
	// Move a soft diagonal band completely off the grid before wrapping.
	// Only the color of a dot changes, never its position or coverage.
	const radius = 12
	center := float32(-radius)
	if effects && !pt.Preferences().ReduceMotion {
		phase := float32(pt.Now().UnixNano()%int64(sweepPeriod)) / float32(sweepPeriod)
		center += phase * float32(len(lettering[0])+len(lettering)/2+2*radius)
		pt.AnimationFrameRate(30)
	}
	peak := p.Foreground
	if p.Dark {
		peak = p.Tokens.TextLightSolid
	}
	for y, row := range lettering {
		for x, ch := range row {
			if ch != '#' {
				continue
			}
			base := p.Foreground.Mix(p.Primary, max(0, float32(x+y*3-30)/50))
			for i := range dots * dots {
				pos := (float32(x*dots+i%dots) + .5*float32(y*dots+i/dots)) / float32(dots)
				d := (pos - center) / radius
				color := base
				if t := 1 - d*d; t > 0 {
					t *= t
					color = base.Mix(p.Primary, .76*t).Mix(peak, t*t*t)
				}
				pt.Fill(ui.Rect{X: left + float32(x*dots+i%dots)*step, Y: top + float32(y*dots+i/dots)*step, W: size, H: size}, color, 0)
			}
		}
	}
}

func heading(c *ui.Context, width float32, effects bool) {
	p := theme.Of(c)
	brand := p.Primary
	mark := min(float32(360), width*.85)
	title := min(float32(34), width/13)
	ui.Column(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(22).Children(func() {
		ui.Box(c).Size(mark, mark*14/120).Label("Sailry Code").Draw(func(pt *ui.Painter, r ui.Rect) {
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
