package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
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
