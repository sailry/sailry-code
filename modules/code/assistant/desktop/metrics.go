package desktop

import (
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// metrics is the panel rhythm derived from the active MyGo theme, so the
// board, navigation and activity panel scale with the Kit controls around
// them: insets, gaps and targets are multiples of the theme's Spacing unit
// (Theme.Space) and text follows its FontSize (Theme.Rem).
type metrics struct {
	inset   float32 // panel padding
	section float32 // between panel sections
	item    float32 // between rows, and inside a row
	tight   float32 // icon to label, and between card lines
	hair    float32 // stacked name and preview lines
	edge    float32 // horizontal padding of notices and the reference strip
	// pane is the inset of a task modal's columns and the gap between the
	// passages of its main column.
	pane float32

	// control is the compact icon target (Kit IconLook keeps its full glyph
	// from this size). Card status and conversation actions hold it at every
	// card width; only text shrinks.
	control float32
	mark    float32 // status glyphs
	dot     float32

	laneInset    float32
	laneGap      float32
	laneMinWidth float32
	cardInset    float32
	// cardLine separates a card's identity, title, message and footer; one
	// tight step crowded the title between its neighbors.
	cardLine float32

	avatar    float32 // navigation and title identities
	rowHeight float32 // navigation recipient rows

	// Card people overlap by one unit inside a ring of the card's fill, so the
	// second face stays recognizable.
	cardAvatar    float32
	avatarRing    float32
	avatarOverlap float32

	heading float32 // Kit's dialog title step above body: 16 on a 14 body
	title   float32 // body text: names, card titles, lane headings
	caption float32 // Kit's caption step below body: 12 on a 14 body
}

func metricsOf(c *ui.Context) metrics {
	t := c.Theme()
	return metrics{
		inset:   t.Space(4),
		section: t.Space(4),
		item:    t.Space(2),
		tight:   t.Space(1),
		hair:    t.Space(0.5),
		edge:    t.Space(3),
		pane:    t.Space(6),

		control: t.Space(6),
		mark:    t.Rem(1),
		dot:     t.Space(2),

		laneInset:    t.Space(2),
		laneGap:      t.Space(3),
		laneMinWidth: t.Space(55),
		cardInset:    t.Space(3),
		cardLine:     t.Space(1.5),

		avatar:    t.Space(7),
		rowHeight: t.Space(12),

		cardAvatar:    t.Space(5),
		avatarRing:    t.Space(0.5),
		avatarOverlap: t.Space(1),

		heading: t.Rem(8.0 / 7),
		title:   t.Rem(1),
		caption: t.Rem(6.0 / 7),
	}
}

// cardFill lifts cards off their Muted lane. Light Surface sits within a step
// of Muted and made cards vanish, so light cards use the window background as
// paper; dark Surface is already lighter than the lane.
func cardFill(p *theme.Palette) ui.Color {
	if p.Dark {
		return p.Surface
	}
	return p.Background
}
