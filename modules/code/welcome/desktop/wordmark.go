package desktop

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// Each filled cell in the wordmark normally contains four square dots.
var lettering = [...]string{
	"##### ##### ### #     ##### #   #",
	"#     #   #  #  #     #   # #   #",
	"#     #   #  #  #     #   #  # # ",
	"##### #####  #  #     #####   #  ",
	"    # #   #  #  #     # #     #  ",
	"    # #   #  #  #     #  #    #  ",
	"##### #   # ### ##### #   #   #  ",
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
