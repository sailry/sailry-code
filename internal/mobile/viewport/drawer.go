//go:build !mygo1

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

func drawer(c *ui.Context, title string, fraction float32, flat bool, back func(), body func()) {
	g := measureDrawer(c, fraction, flat)
	w, margin, lift, height, gap := g.width, g.margin, g.lift, g.height, g.gap
	left, right, bottom := g.left, g.right, g.bottom
	t := c.Theme()
	surface, shade, opacity := drawerColors(t, flat)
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
				Snap: g.snap,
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
			backdrop.Background(shade.Alpha(opacity * g.exposure(displayed)))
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
