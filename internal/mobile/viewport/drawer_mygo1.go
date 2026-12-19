//go:build mygo1

package viewport

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
)

func drawer(c *ui.Context, title string, fraction float32, flat bool, back func(), body func()) {
	ui.Overlay(func() {
		layout := ui.NewMemo(func() drawerGeometry { return measureDrawer(c, fraction, flat) })
		position := ui.NewSignal(ui.Point{Y: layout.Peek().gap})
		shown := ui.NewSignal(position.Peek())
		expanded := ui.NewSignal(false)
		bounds := &ui.Rect{}
		// Keyboard and rotation change the resting stops, not the mounted form.
		ui.Watch(layout.Get, func(g, prev drawerGeometry) {
			bounds.H = g.height + g.lift
			if g.gap != prev.gap && !expanded.Peek() {
				position.Set(ui.Point{Y: g.gap})
			}
		})
		type palette struct {
			surface, shade s.Color
			opacity        float32
		}
		colors := ui.NewMemo(func() palette {
			surface, shade, opacity := drawerColors(c.Theme(), flat)
			return palette{surface, shade, opacity}
		})
		motion := func() bool { return !c.Preferences().ReduceMotion }
		// An overlay animates its direct children on exit. Keep the fading
		// scrim separate from the modal so the sheet can slide independently.
		cover := s.Of(s.Position(s.Absolute), s.Insets(0))
		ui.Box().PassThrough(true).Style(cover, s.Background(func() s.Color {
			p := colors.Get()
			return p.shade.Alpha(p.opacity * layout.Get().exposure(shown.Get().Y))
		}), s.When(motion, ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond}, Opacity: true}),
			s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0))))
		slide := ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 240 * time.Millisecond, Ease: ui.CubicBezier(.24, .72, .26, 1)}, Pose: true, Opacity: true})
		modal := ui.Box().Style(cover, s.Dynamic(func() s.Attr {
			if !motion() {
				return s.Attr{}
			}
			g := layout.Get()
			offscreen := s.Y(g.height + g.lift)
			// A full drawer's action row must be reachable on its first frame.
			enter := s.Opacity(0)
			if flat {
				enter = offscreen
			}
			return s.Of(slide, s.Enter(enter), s.Exit(offscreen))
		})).Modal().OnClick(back).OverlayShortcut(0, ui.KeyEscape, back)
		modal.Children(func() {
			margin := func() float32 { return layout.Get().margin }
			sheet := ui.Column().Style(s.Position(s.Absolute), s.Left(margin), s.Right(margin),
				s.Bottom(func() float32 { return layout.Get().lift }), s.Height(func() float32 { return layout.Get().height }),
				s.Background(func() s.Color { return colors.Get().surface }),
				s.BorderWidth(1), s.BorderColor(s.Palette.Text.Alpha(.08))).Role(ui.RoleDialog).Label(title)
			if flat {
				sheet.Style(s.Radius(22))
			} else {
				sheet.Style(s.Radius(26, 26, 0, 0), s.Shadow(func() s.BoxShadow {
					return s.BoxShadow{Y: -4, Blur: 20, Color: colors.Get().shade.Alpha(.13)}
				}))
			}
			sheet.Draggable(position, ui.DraggableOptions{
				Axis: s.Vertical, Bounds: bounds, Rigid: true, Shown: shown,
				Snap: func(p ui.Point) ui.Point { return layout.Peek().snap(p) },
				OnDragEnd: func(ui.Point) {
					g := layout.Peek()
					if position.Peek().Y >= g.height && g.height > 0 {
						position.Set(ui.Point{Y: g.gap})
						back()
					}
					if g.gap > 0 {
						expanded.Set(position.Peek().Y < g.gap/2)
					}
				},
			}).Children(func() {
				grab := ui.Box().Style(s.AlignSelf(s.Center), s.Width(func() float32 { return min(120, layout.Get().width) }),
					s.Height(44), s.MarginBottom(-20), s.PaddingBottom(20), s.Shrink(0), centered).KeepFocus().PassThrough(true)
				activate := back
				if flat {
					grab.Role(ui.RoleButton).Label(i18n.T("common_close"))
				} else {
					grab.Role(ui.RoleButton).AccessHidden(func() bool { return layout.Get().gap == 0 }).Label(func() string {
						if expanded.Get() {
							return i18n.T("common_collapse")
						}
						return i18n.T("common_expand")
					})
					activate = func() {
						if layout.Peek().gap == 0 {
							return
						}
						expanded.Set(!expanded.Peek())
						if expanded.Peek() {
							position.Set(ui.Point{})
						} else {
							position.Set(ui.Point{Y: layout.Peek().gap})
						}
					}
				}
				// The sheet captures pointer presses so a drag on the handle moves
				// the whole panel. Keep the same action on the accessible button.
				grab.OnClick(activate)
				var onHandle bool
				sheet.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress {
						onHandle = grab.Bounds().Contains(ev.Window)
					}
				}).OnClick(func() {
					if onHandle {
						activate()
					}
				})
				grab.Children(func() { ui.Box().Style(s.Size(38, 5), s.Radius(3), s.Background(s.Palette.TextMuted.Alpha(.36))) })
				panel := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Basis(0), s.MinHeight(0), s.Padding(func() s.Edges {
					g := layout.Get()
					if flat {
						return s.Pad(0, g.right+18, 12, g.left+18)
					}
					return s.Pad(0, g.right+14, g.bottom+10+min(g.gap, max(0, shown.Get().Y)), g.left+14)
				}))
				if flat {
					panel.Style(s.Gap(8)).Children(func() {
						ui.Text(title).Style(s.FontSize(16), s.TextColor(s.Palette.Text), singleLine, s.AlignSelf(s.Center), s.Shrink(0))
						body()
					})
				} else {
					panel.Style(s.Gap(10)).Children(body)
				}
			})
		})
	})
}

func DrawerHeader(c *ui.Context, title, subtitle string, dismiss func()) {
	ui.Row().Key("drawer-header").Style(s.Height(44), s.Width(s.Fill), s.Shrink(0), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.Column().Style(flexColumn, s.Gap(1)).Children(func() {
			ui.Text(title).Style(s.FontSize(17), s.TextColor(s.Palette.Text), singleLine)
			if subtitle != "" {
				ui.Text(subtitle).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted), singleLine)
			}
		})
		DrawerClose(c, i18n.T("common_close"), false, dismiss)
	})
}

func DrawerClose(_ *ui.Context, title string, disabled bool, dismiss func()) {
	ui.Box().Key("drawer-close").Style(s.Size(44), s.Shrink(0), centered).Role(ui.RoleButton).Label(title).
		Disabled(disabled).Focusable().OnClick(dismiss).Children(func() {
		ui.Box().Style(s.Size(36), centered, s.Radius(18), s.Background(s.Palette.Surface)).Children(func() {
			ui.Icon(closeMark).Style(s.Size(21), s.TextColor(s.Palette.Text))
		})
	})
}
