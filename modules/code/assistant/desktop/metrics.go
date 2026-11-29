package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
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

	modalTitle float32 // task detail modal hero title: 18 on a 14 base
	heading    float32 // Kit's dialog title step above body: 16 on a 14 body
	title      float32 // theme's standard body size (1rem = 14): cards, prose, inspector, timeline titles
	caption    float32 // smallest secondary text (12 on a 14 base): eyebrows, section labels, timestamps, badges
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

		laneInset:    t.Space(2.5),
		laneGap:      t.Space(3),
		laneMinWidth: t.Space(68),
		cardInset:    t.Space(3),
		cardLine:     t.Space(2),

		avatar:    t.Space(7),
		rowHeight: t.Space(12),

		cardAvatar:    t.Space(4.5),
		avatarRing:    t.Space(0.5),
		avatarOverlap: t.Space(1),

		modalTitle: t.Rem(18.0 / 14),
		heading:    t.Rem(16.0 / 14),
		title:      t.Rem(1),
		caption:    t.Rem(12.0 / 14),
	}
}

// Board colors come from the theme's palette tokens only, so a theme package
// restyles the board with the rest of the desktop. Lanes take the settings
// cards' tone over the page, and cards a translucent veil over the lanes: a
// backdrop blur per card would cost frames on a scrolling board, as Kit's
// transcript bubbles avoid it.

// laneFill is the lane's flat tone: the settings cards' surface over the
// page, and in dark mode halfway back to the page, so the lanes sit a step
// darker than the cards on them. It is what the glass shows with no window
// art behind it, the base of the drop tint, and what a card's avatar ring
// approximates.
func laneFill(p *theme.Palette) ui.Color {
	fill := p.Surface.Over(p.Background)
	if p.Dark {
		fill = fill.Mix(p.Background, 0.5)
	}
	return fill
}

// laneGlass gives a lane the settings cards' tone (Kit's Card): the surface
// at CardTint over the page in dark mode, and the card's near-opaque paper in
// light mode. It is a flat fill, not the cards' backdrop blur: the board sits
// beside panes that open and close (the conversation on the right), and the
// blur sampled them differently, so the lanes changed tone as they did.
// laneBorder is the same cards' border.
func laneGlass(c *ui.Context, lane ui.Element) ui.Element {
	p := theme.Of(c)
	if !p.Dark {
		return lane.Background(laneFill(p))
	}
	return lane.Background(kit.Veil(c, laneFill(p)))
}

func laneBorder(p *theme.Palette) ui.Color { return p.Border }

// cardFill is a dark card's veil, the hover surface over the muted fill a
// step above the lane glass, and the page's own opaque paper in light mode.
func cardFill(c *ui.Context, hovered bool) ui.Color {
	p := theme.Of(c)
	if !p.Dark {
		return p.Background
	}
	tone := p.Hover
	if hovered {
		tone = p.Active
	}
	return kit.Veil(c, tone.Over(p.Muted))
}

// cardRing is the opaque tone a card shows over its lane, for the cutout
// ring between overlapping avatars.
func cardRing(p *theme.Palette, fill ui.Color) ui.Color { return fill.Over(laneFill(p)) }

// cardBorder is the theme's border, a hairline a step lighter than the card
// in dark mode and darker than the paper in light mode, as the lanes' and
// the settings cards'. Selection shows the primary ring at the same width.
func cardBorder(p *theme.Palette, selected bool) ui.Color {
	if selected {
		return p.Primary
	}
	return p.Border
}

// cardDivider is the dashed rule above a card's footer and the edge of an
// empty lane's drop zone: the theme's input border, a step stronger than the
// separator since dashes thin the ink.
func cardDivider(p *theme.Palette) ui.Color { return p.Input }

// modalSideFill gives the task modal's right inspector a quieter recessed tone
// than the main reading pane in both dark and light appearances.
func modalSideFill(p *theme.Palette) ui.Color {
	if p.Dark {
		return p.Muted
	}
	return p.Secondary.Over(p.Background)
}

// subtleSurfaceFill frames quiet read-only wells (acceptance criteria, routine
// status cards) with the theme's secondary fill, without input-like borders.
func subtleSurfaceFill(p *theme.Palette) ui.Color { return p.Secondary }
