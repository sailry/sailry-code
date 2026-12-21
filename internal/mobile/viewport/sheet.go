package viewport

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var closeMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><path d="M6 6l12 12M6 18L18 6"/></svg>`))

// Drawer keeps the visible body, including the action row, above the keyboard
// at both stops. The parent owns dismissal so a swipe obeys the same guards
// as the back button (unsaved edits, pending writes and nested details).
func Drawer(c *ui.Context, title string, fraction float32, back func(), body func()) {
	DrawerSize(c, title, func() float32 { return fraction }, back, body)
}

// DrawerSize follows a changing resting height without replacing the form.
func DrawerSize(c *ui.Context, title string, fraction func() float32, back, body func()) {
	drawer(c, func() string { return title }, fraction, false, back, body)
}

// ActionSheet floats above the safe area. Unlike a full drawer, it keeps
// all four corners visible and uses its grab handle instead of a close icon.
func ActionSheet(c *ui.Context, title string, fraction float32, back func(), body func()) {
	LiveActionSheet(c, func() string { return title }, func() float32 { return fraction }, back, body)
}

// LiveActionSheet keeps the overlay mounted as its title and size change.
func LiveActionSheet(c *ui.Context, title func() string, fraction func() float32, back, body func()) {
	drawer(c, title, fraction, true, back, body)
}

type drawerGeometry struct {
	width, margin, lift, height, gap float32
	left, right, bottom              float32
}

func measureDrawer(c *ui.Context, fraction float32, flat bool) drawerGeometry {
	w, h := windowSize(c)
	top, right, bottom, left := safeArea(c)
	margin := max(0, (w-PageWidth)/2)
	left, right = max(0, left-margin), max(0, right-margin)
	height := max(0, h-top-6)
	gap := max(0, height-h*fraction)
	if bottom > 100 || height-bottom < 430 {
		gap = 0
	}
	var lift float32
	if flat {
		margin += 12
		lift = bottom + 10
		// Size the panel itself instead of sliding a full-height surface
		// offscreen. This keeps its bottom radius and side gutters visible.
		height = min(max(0, height-lift), max(154, h*fraction-lift))
		gap, bottom = 0, 0
	}
	return drawerGeometry{w, margin, lift, height, gap, left, right, bottom}
}

func (g drawerGeometry) snap(p ui.Point) ui.Point {
	if p.Y > g.gap+min(130, g.height*.22) {
		return ui.Point{Y: g.height + g.lift}
	}
	return ui.Nearest(ui.Point{}, ui.Point{Y: g.gap})(p)
}

func (g drawerGeometry) exposure(displayed float32) float32 {
	return min(1, max(0, (g.height-displayed)/max(1, g.height-g.gap)))
}

func drawerColors(t *ui.Theme, flat bool) (surface, shade s.Color, opacity float32) {
	// The sheet stays distinct from the dimmed page even when both
	// start with the same background in dark mode.
	surface, shade, opacity = t.Background, t.Text, .26
	if t.Dark {
		surface, shade, opacity = t.Background.Mix(t.Surface, .42), t.Background, .44
	}
	if flat {
		opacity, surface = 0, t.Surface
	}
	return
}
