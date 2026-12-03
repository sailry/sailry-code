package desktop

import (
	"github.com/egoist/mygo/ui"
)

// metrics is the panel rhythm derived from the active MyGo theme, so the
// assistant panels, dialogs and activity header scale with the Kit controls
// around them: insets, gaps and targets are multiples of the theme's Spacing
// unit (Theme.Space) and text follows its FontSize (Theme.Rem).
type metrics struct {
	inset   float32 // panel padding
	section float32 // between panel sections
	item    float32 // between rows, and inside a row
	tight   float32 // icon to label, and between compact lines
	hair    float32 // stacked name and preview lines
	edge    float32 // horizontal padding of notices and the reference strip
	pane    float32 // inset of dialog/panel columns

	control float32 // compact icon target
	mark    float32 // status glyphs
	dot     float32

	heading float32 // Kit's dialog title step above body: 16 on a 14 body
	title   float32 // theme's standard body size (1rem = 14)
	caption float32 // 12 on a 14 base, for badges, pills, counters and key hints only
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

		heading: t.Rem(16.0 / 14),
		title:   t.Rem(1),
		caption: t.Rem(12.0 / 14),
	}
}
