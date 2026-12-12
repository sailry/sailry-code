package desktop

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

var folder = ui.MustParseSVG([]byte(`<svg viewBox="0 0 40 40"><path fill="currentColor" opacity=".68" d="M3 11Q3 7 7 7H15L20 12H33Q37 12 37 16V29H3Z"/><rect x="3" y="16" width="34" height="18" rx="3" fill="currentColor"/></svg>`))

var folderLiner = ui.MustParseSVG([]byte(`<svg viewBox="0 0 40 40"><path fill="currentColor" d="M6 16Q6 14 9 14H31Q34 14 34 16Z"/></svg>`))

func projectAvatar(c *ui.Context, size float32) {
	p := theme.Of(c)
	liner := p.Background
	if p.Dark {
		liner = p.Foreground
	}
	ui.Box(c).Size(size, size).Children(func() {
		ui.Icon(c, folder).Size(size, size).TextColor(p.Primary)
		ui.Icon(c, folderLiner).Absolute().Left(0).Top(0).Size(size, size).TextColor(liner)
	})
}

func destinations(c *ui.Context, width float32, w desktop.WelcomeContext) {
	p := theme.Of(c)
	tile, gap := float32(108), float32(8)
	if width < 710 {
		tile, gap = 82, 4
	}
	slots := min(4, len(w.Targets), max(1, int((width-tile-36-gap)/(tile+gap))))
	viewport := float32(slots)*(tile+gap) - gap
	ui.Row(c.Key("destinations")).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(gap).Margin(22, 0, 0, 0).Children(func() {
		target(c.Key("project"), desktop.WelcomeTarget{Label: i18n.T(c, "code_welcome_project"), Open: w.OpenProject,
			Avatar: projectAvatar,
		}, min(91, tile), w.TargetID == "")
		ui.Box(c).Size(1, 42).MarginX(gap).Background(p.Separator())
		scroll := ui.ScrollHorizontal(c.Key("contacts")).Size(viewport, 90).Scrollbars(false)
		pos := ui.Local(scroll, "position", func() ui.ScrollState { return ui.ScrollState{} })
		if slots < len(w.Targets) {
			fade := min(float32(.15), 22/viewport)
			scroll.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
				{At: 0}, {At: fade, Color: p.Foreground}, {At: 1 - fade, Color: p.Foreground}, {At: 1},
			}})
		}
		// Reveal a destination selected from the sidebar, without pinning it
		// in view when the user scrolls away to find another contact.
		type reveal struct {
			index int
			width float32
		}
		previous := ui.Local(scroll, "active", func() reveal { return reveal{index: -1} })
		active := -1
		for i, t := range w.Targets {
			if t.ID == w.TargetID {
				active = i
				break
			}
		}
		current := reveal{active, viewport}
		if active >= 0 && *previous != current {
			x := float32(active) * (tile + gap)
			pos.X = min(x, max(pos.X, x+tile-viewport))
		}
		*previous = current
		scroll.TrackScroll(pos).HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputScroll || ev.DX != 0 || ev.DY == 0 || pos.MaxX <= 0 {
				return false
			}
			pos.X = min(pos.MaxX, max(0, pos.X+ev.DY))
			return true
		}).Children(func() {
			ui.Row(c).Gap(gap).Children(func() {
				for _, t := range w.Targets {
					target(c.Key(t.ID), t, tile, t.ID == w.TargetID)
				}
			})
		})
	})
}

func target(c *ui.Context, t desktop.WelcomeTarget, width float32, selected bool) {
	p := theme.Of(c)
	button := ui.Column(c).Size(width, 90).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).Gap(9).Radius(15).
		Role(ui.RoleButton).Label(t.Label).Selected(selected).Cursor(ui.CursorPointer)
	if !selected {
		button.OnClick(t.Open)
	}
	color := p.MutedForeground
	if button.Hovered() || selected {
		color = p.Foreground
	}
	bg := ui.Transparent
	if selected {
		bg = p.Tokens.FillTertiary.Over(p.Background)
	} else if button.Hovered() {
		bg = p.Hover
	}
	progress := hoverProgress(button, 210*time.Millisecond)
	button.Background(bg).Children(func() {
		ui.Box(c).Size(38, 40).Translate(0, -4*progress).Rotate(-6 * progress).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			t.Avatar(c, 38)
			if selected {
				// Paint an opaque halo so the avatar cannot bleed through the check.
				ui.Box(c).Absolute().Right(-6).Bottom(-2).Size(18, 18).Radius(9).Background(bg).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Box(c).Size(14, 14).Radius(7).Background(p.Primary).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Icon(c, icons.Check).FontSize(controls.BadgeFont).TextColor(p.PrimaryForeground)
					})
				})
			}
		})
		ui.Text(c, t.Label).FontSize(controls.RowFont).TextColor(color).FillWidth().TextAlign(ui.Center).SingleLine().Ellipsis("…")
	})
}
