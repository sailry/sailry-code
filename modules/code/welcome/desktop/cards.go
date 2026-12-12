package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var artwork = buildArtwork()

// Parse the five line drawings once. Their stroke inherits the card ink.
func buildArtwork() [5]*ui.SVG {
	var art [5]*ui.SVG
	for i, n := range []int{15, 16, 15, 12, 26} {
		var b strings.Builder
		b.WriteString(`<svg viewBox="0 0 150 90" fill="none" stroke="currentColor" stroke-width="1.18">`)
		for j := range n {
			switch i {
			case 0:
				fmt.Fprintf(&b, `<ellipse cx="%d" cy="53" rx="%d" ry="%.2f" transform="rotate(-27 74 48)"/>`, 54+j*3, 24+j*2, 16+float64(j)*1.44)
			case 1:
				fmt.Fprintf(&b, `<rect x="%.2f" y="%.2f" width="60" height="60" rx="10" transform="rotate(%d 76 46)"/>`, 40+float64(j)*1.45, 13+float64(j)*1.4, j*4-38)
			case 2:
				fmt.Fprintf(&b, `<path d="M9 47Q75 %d 141 47Q75 %d 9 47Z"/>`, -33+j*5, 127-j*5)
			case 3:
				fmt.Fprintf(&b, `<path d="M15 %dl58 -36 59 31-58 35Z"/>`, 43+j*4)
			case 4:
				fmt.Fprintf(&b, `<path d="M%d 79Q%d -18 %d 21T140 51"/>`, 16+j*5, -35+j*9, 66+j*2)
			}
		}
		if i == 2 {
			b.WriteString(`<circle cx="75" cy="47" r="17" fill="currentColor"/>`)
		}
		b.WriteString("</svg>")
		art[i] = ui.MustParseSVG([]byte(b.String()))
	}
	return art
}

const fanHeight = 106

func hoverProgress(e ui.Element, duration time.Duration) float32 {
	target := float32(0)
	if e.Hovered() || e.FocusVisible() {
		target = 1
	}
	return e.AnimateTo("hover", target, ui.Animation{Duration: duration, Ease: ui.CubicBezier(.2, .7, .2, 1)})
}

func fan(c *ui.Context, width float32, cards []desktop.WelcomeStarter) {
	if width < 410 {
		ui.ScrollHorizontal(c).FillWidth().Scrollbars(false).Height(fanHeight).Children(func() {
			drawCards(c, 500, cards)
		})
		return
	}
	drawCards(c, width, cards)
}

func drawCards(c *ui.Context, width float32, cards []desktop.WelcomeStarter) {
	p := theme.Of(c)
	// Keep the cards light enough for dark lettering in either appearance.
	ink, paper := p.Foreground, p.Floating()
	if p.Dark {
		ink, paper = p.Background, p.Foreground
	}
	tint := [...]float32{.24, .31, .51, .46, .35}
	step := width * .91 / float32(len(cards))
	size := step * 1.08
	// Reserve room above the fan for the raised card. The bottom clip sits
	// flush against the input, so a hidden card never captures editor clicks.
	ui.Box(c.Key("fan")).Size(width, fanHeight).Shrink(0).Clip().Children(func() {
		for i, card := range cards {
			offset := float32(i) - float32(len(cards)-1)/2
			tile := ui.Column(c.Key(i)).Absolute().Width(size).Height(131).Radius(min(16, size*.13)).
				Left(width/2 + step*offset - size/2).Clip().AlignItems(ui.Center).
				Role(ui.RoleButton).Label(card.Label).Cursor(ui.CursorPointer).OnClick(card.Run)
			progress := hoverProgress(tile, 300*time.Millisecond)
			if tile.Hovered() || tile.FocusVisible() {
				tile.ZIndex(3)
			}
			dy, angle := float32(5), offset*4
			switch offset {
			case -2:
				dy, angle = 16, -9
				tile.TransformOrigin(1, 1)
			case 0:
				dy = 0
			case 2:
				dy, angle = 16, 9
				tile.TransformOrigin(0, 1)
			}
			tile.Top(1 + (dy+14)*(1-progress)).Rotate(angle * (1 - progress))
			// Built-in schemes share the chart series. Blend in the active
			// accent without losing the distinction between starter actions.
			wash := tint[i%len(tint)]
			if !p.Dark {
				wash = .5 + wash/2
			}
			base := p.Series(i).Mix(p.Primary, .16).Mix(paper, wash)
			tile.LinearGradient(ui.LinearGradient{Angle: 130, Stops: []ui.GradientStop{
				{At: 0, Color: base.Mix(paper, .22)}, {At: .62, Color: base}, {At: 1, Color: base},
			}}).Padding(16, 3, 0, 3).Children(func() {
				ui.Text(c, card.Label).FontSize(controls.RowFont).TextColor(ink).SingleLine().Ellipsis("…").FillWidth().TextAlign(ui.Center)
				ui.Icon(c, artwork[i%len(artwork)]).Absolute().Top(38).Left(0).Size(size, min(84, size*.6)).TextColor(ink.Alpha(.62)).PassThrough()
			})
		}
	})
}
