package viewport

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

type drawerState struct {
	offset   ui.Point
	rest     float32
	expanded bool
}

// Drawer keeps the visible body, including the action row, above the keyboard
// at both stops. The parent owns dismissal so a swipe obeys the same guards
// as the back button (unsaved edits, pending writes and nested details).
func Drawer(c *ui.Context, title string, fraction float32, back func(), body func()) {
	drawer(c, title, fraction, false, back, body)
}

// ActionSheet floats above the safe area. Unlike a full drawer, it keeps
// all four corners visible and uses its grab handle instead of a close icon.
func ActionSheet(c *ui.Context, title string, fraction float32, back func(), body func()) {
	drawer(c, title, fraction, true, back, body)
}

func drawer(c *ui.Context, title string, fraction float32, flat bool, back func(), body func()) {
	w, h := c.Size()
	top, right, bottom, left := c.SafeArea()
	margin := max(0, (w-PageWidth)/2)
	left, right = max(0, left-margin), max(0, right-margin)
	height := max(0, h-top-6)
	gap := max(0, height-h*fraction)
	if bottom > 100 || height-bottom < 430 {
		gap = 0
	}
	t := c.Theme()
	// The sheet stays distinct from the dimmed page even when both
	// start with the same background in dark mode.
	surface, shade, opacity := t.Background, t.Text, float32(.26)
	if t.Dark {
		surface, shade, opacity = t.Background.Mix(t.Surface, .42), t.Background, .44
	}
	var lift float32
	if flat {
		opacity, surface = 0, t.Surface
		margin += 12
		lift = bottom + 10
		// Size the panel itself instead of sliding a full-height surface
		// offscreen. This keeps its bottom radius and side gutters visible.
		height = min(max(0, height-lift), max(154, h*fraction-lift))
		gap, bottom = 0, 0
	}
	ui.Overlay(c, func() {
		backdrop := ui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(0).Modal()
		dismiss := backdrop.Clicked() || backdrop.OverlayShortcut(0, ui.KeyEscape)
		if !c.Preferences().ReduceMotion {
			backdrop.Transition(ui.ElementTransition{Duration: 200 * time.Millisecond, Enter: &ui.Motion{}, Exit: &ui.Motion{}})
		}
		backdrop.Children(func() {
			sheet := ui.Column(c).Absolute().Left(margin).Right(margin).Bottom(lift).Height(height).
				Radius(26, 26, 0, 0).Background(surface).Border(1, t.Text.Alpha(.08)).
				Role(ui.RoleDialog).Label(title)
			if flat {
				sheet.Radius(22)
			} else {
				sheet.Shadow(0, -4, 20, 0, shade.Alpha(.13))
			}
			if !c.Preferences().ReduceMotion {
				slide := ui.Motion{YPercent: 100 + 100*lift/max(1, height), Opacity: 1}
				sheet.Transition(ui.ElementTransition{Duration: 240 * time.Millisecond, Ease: ui.CubicBezier(.24, .72, .26, 1), Enter: &slide, Exit: &slide})
			}
			sheet.Clicked()
			s := ui.Local(sheet, "position", func() drawerState { return drawerState{offset: ui.Point{Y: gap}, rest: gap} })
			if s.rest != gap {
				if !s.expanded {
					s.offset.Y = gap
				}
				s.rest = gap
			}
			sheet.Draggable(&s.offset, ui.DraggableOptions{
				Axis: ui.Vertical, Bounds: &ui.Rect{H: height + lift}, Rigid: true,
				Snap: func(p ui.Point) ui.Point {
					if p.Y > gap+min(130, height*.22) {
						return ui.Point{Y: height + lift}
					}
					return ui.Nearest(ui.Point{}, ui.Point{Y: gap})(p)
				},
			})
			if !sheet.Dragging() {
				if s.offset.Y >= height && height > 0 {
					dismiss = true
					s.offset.Y = gap
				}
				if gap > 0 {
					s.expanded = s.offset.Y < gap/2
				}
			}
			displayed := max(0, sheet.DragOffset().Y)
			backdrop.Background(shade.Alpha(opacity * min(1, max(0, (height-displayed)/max(1, height-gap)))))
			sheet.Children(func() {
				// Extend the handle hit target into the noninteractive title area
				// without moving the title or the Close button.
				grab := ui.Box(c).AlignSelf(ui.Center).Width(min(120, w)).Height(44).MarginBottom(-20).PaddingBottom(20).Shrink(0).Center().KeepFocus()
				if flat {
					if grab.Role(ui.RoleButton).Label(i18n.T("common_close")).Clicked() {
						dismiss = true
					}
				} else if gap > 0 {
					label := i18n.T("common_expand")
					if s.expanded {
						label = i18n.T("common_collapse")
					}
					if grab.Role(ui.RoleButton).Label(label).Clicked() {
						s.expanded = !s.expanded
						s.offset.Y = gap
						if s.expanded {
							s.offset.Y = 0
						}
					}
				}
				grab.Children(func() { ui.Box(c).Size(38, 5).Radius(3).Background(t.TextMuted.Alpha(.36)) })
				if flat {
					ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(0, right+18, 12, left+18).Gap(8).Children(func() {
						ui.Text(c, title).FontSize(16).TextColor(t.Text).SingleLine().Ellipsis("…").AlignSelf(ui.Center).Shrink(0)
						body()
					})
				} else {
					ui.Column(c).FillWidth().Grow(1).Basis(0).MinHeight(0).Padding(0, right+14, bottom+10+min(gap, displayed), left+14).Gap(10).Children(body)
				}
			})
		})
		if dismiss {
			back()
		}
	})
}

var closeMark = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round"><path d="M6 6l12 12M6 18L18 6"/></svg>`))

// DrawerHeader pairs the full drawer title with an explicit close button.
func DrawerHeader(c *ui.Context, title, subtitle string, dismiss func()) {
	t := c.Theme()
	ui.Row(c.Key("drawer-header")).Height(44).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, title).FontSize(17).TextColor(t.Text).SingleLine().Ellipsis("…")
			if subtitle != "" {
				ui.Text(c, subtitle).FontSize(14).TextColor(t.TextMuted).SingleLine().Ellipsis("…")
			}
		})
		DrawerClose(c, i18n.T("common_close"), false, dismiss)
	})
}

func DrawerClose(c *ui.Context, title string, disabled bool, dismiss func()) {
	t := c.Theme()
	ui.Box(c.Key("drawer-close")).Size(44, 44).Shrink(0).Center().Role(ui.RoleButton).Label(title).
		Disabled(disabled).Focusable().OnClick(dismiss).Children(func() {
		ui.Box(c).Size(36, 36).Center().Radius(18).Background(t.Surface).Children(func() {
			ui.Icon(c, closeMark).Size(21, 21).TextColor(t.Text)
		})
	})
}
