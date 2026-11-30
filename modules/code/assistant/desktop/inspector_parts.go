package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The chat inspector's parts. Text is the theme's body size (metrics.title,
// 14 DIP) at regular weight; only pills, badges and counters use the 12 DIP
// caption (metrics.caption).
// A summary block opens the pane: the avatar
// beside the name and description. Each section after it is set apart by
// space alone, opens with a muted title that folds it, and holds bordered
// groups of rows, cards or a timeline.

// inspectorSummary is the pane's head: the avatar, the name with an
// optional pill, an optional action at the end, a description, and
// whatever Extra draws under them.
type inspectorSummary struct {
	Avatar  func()
	Name    string
	Pill    string
	Tone    ui.Color // the pill's color; zero is muted
	Action  func()
	Summary string
	Extra   func()
}

func renderInspectorSummary(c *ui.Context, h inspectorSummary) {
	p := theme.Of(c)
	ui.Column(c.Key("summary")).FillWidth().MinWidth(0).Gap(12).Padding(16, 16, 8, 16).Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Start).Children(func() {
			ui.Row(c.Key("names")).Grow(1).Shrink(1).MinWidth(0).Gap(10).AlignItems(ui.Start).Children(func() {
				if h.Avatar != nil {
					ui.Box(c.Key("lead")).Shrink(0).Children(h.Avatar)
				}
				ui.Column(c.Key("text")).Grow(1).Shrink(1).MinWidth(0).Gap(kit.TitleGap).Children(func() {
					ui.Row(c.Key("title-row")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c.Key("title"), h.Name).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
						if h.Pill != "" {
							inspectorPill(c, "pill", h.Pill, h.Tone)
						}
					})
					if h.Summary != "" {
						ui.Text(c.Key("desc"), h.Summary).FontSize(kit.RowFont).TextColor(headingInk(p)).FillWidth()
					}
				})
			})
			if h.Action != nil {
				ui.Row(c.Key("action")).Shrink(0).AlignItems(ui.Center).Children(h.Action)
			}
		})
		if h.Extra != nil {
			h.Extra()
		}
	})
}

// inspectorSection is one titled part under the summary: the title, an
// optional trailing control, then the body. Clicking the title folds the
// body away; the chevron after it shows on hover, and always while folded.
func inspectorSection(c *ui.Context, key, title string, trailing, body func()) {
	p := theme.Of(c)
	col := ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(8).Padding(10, 16)
	folded := ui.Local(col, "folded", func() bool { return false })
	col.Children(func() {
		ui.Row(c.Key("head")).FillWidth().MinHeight(24).Gap(8).AlignItems(ui.Center).Children(func() {
			b := ui.ButtonBase(c.Key("fold")).Label(title).Expanded(!*folded).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
				Shrink(1).MinWidth(0).Gap(4).Padding(2, 4).Margin(0, 0, 0, -4).Radius(p.Radius).AlignItems(ui.Center).
				OnClick(func() { *folded = !*folded })
			// The sidebar's group headings' ink, so both sides' headings match.
			ink := headingInk(p)
			if b.Hovered() {
				ink = p.MutedForeground
			}
			b.Children(func() {
				ui.Text(c.Key("title"), title).FontSize(metricsOf(c).title).TextColor(ink).SingleLine().Shrink(1).MinWidth(0)
				if b.Hovered() || *folded {
					chevron := icons.ChevronDown
					if *folded {
						chevron = icons.ChevronRight
					}
					ui.Icon(c.Key("chevron"), chevron).FontSize(13).TextColor(ink).Shrink(0)
				}
			})
			ui.Box(c.Key("gap")).Grow(1)
			if trailing != nil && !*folded {
				trailing()
			}
		})
		if body != nil && !*folded {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Gap(8).Children(body)
		}
	})
}

// headingInk is a group or section title's color: the conversation
// sidebar's group headings (Bots, Squads, Projects) use the same.
func headingInk(p *theme.Palette) ui.Color { return p.MutedForeground.Alpha(.7) }

// inspectorEmpty is a section's empty state: its line centered in a
// dashed card, as the board's empty lanes.
func inspectorEmpty(c *ui.Context, text string) {
	p := theme.Of(c)
	ui.Column(c.Key("empty")).FillWidth().Padding(14, 12).Radius(10).Border(1, p.Border).BorderStyle(ui.BorderDashed).Center().Children(func() {
		ui.Text(c.Key("text"), text).FontSize(metricsOf(c).title).TextColor(headingInk(p)).TextAlign(ui.Center)
	})
}

// inspectorPill is a rounded label on its color's tint; a zero tone is a
// muted one.
func inspectorPill(c *ui.Context, key, text string, tone ui.Color) ui.Element {
	p := theme.Of(c)
	fill, ink := p.Secondary, p.MutedForeground
	if tone != (ui.Color{}) {
		fill, ink = tone.Alpha(0.14), tone
	}
	return ui.Text(c.Key(key), text).FontSize(metricsOf(c).caption).SingleLine().Padding(2, 8).Radius(999).
		Background(fill).TextColor(ink).Shrink(0)
}

// inspectorTag is a task number in the monospace tag look.
func inspectorTag(c *ui.Context, key, text string) {
	p := theme.Of(c)
	ui.Text(c.Key(key), text).FontSize(metricsOf(c).caption).Font("monospace").SingleLine().Padding(1, 6).Radius(5).
		Background(p.Secondary).TextColor(p.MutedForeground).Shrink(0)
}

// inspectorDot is a status dot.
func inspectorDot(c *ui.Context, key string, size float32, tone ui.Color) {
	ui.Box(c.Key(key)).Size(size, size).Radius(size / 2).Background(tone).Shrink(0)
}

// inspectorGroup is a bordered card whose rows are apart by rules.
func inspectorGroup(c *ui.Context, key string, rows func()) {
	p := theme.Of(c)
	inspectorMaterial(c, ui.Column(c.Key(key)).FillWidth().MinWidth(0).Radius(10).Border(1, p.Border).Clip()).Children(rows)
}

// inspectorWell is the fill of small controls in the inspector, such as
// filter chips, a step off the pane.
func inspectorWell(p *theme.Palette) ui.Color { return p.Muted }

// inspectorMaterial gives a group or card the settings cards' material
// (Kit's Card): the surface frosted at CardTint, quieter than the muted
// well in dark mode.
func inspectorMaterial(c *ui.Context, el ui.Element) ui.Element {
	return kit.Frost(c, el, theme.Of(c).Surface, kit.CardTint)
}

// inspectorMaterialTone is the material's opaque look over the pane, for
// rings that cut out overlapping avatars.
func inspectorMaterialTone(p *theme.Palette) ui.Color { return p.Surface.Over(p.Background) }

// inspectorRow is a row of an inspectorGroup: leading, a title over a
// muted line, trailing facts. first omits the rule above it. A nil open
// draws it inert.
type inspectorRow struct {
	Leading     func()
	TitlePrefix func()
	Title       string
	Detail      string
	Tags        []string
	InlineTags  bool
	Trailing    func()
	Open        func()
}

func renderInspectorRow(c *ui.Context, key any, first bool, r inspectorRow) {
	p := theme.Of(c)
	row := inspectorRowBase(c, key, r.Title, r.Open)
	if !first {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	row.FillWidth().MinWidth(0).Padding(10, 12).Gap(10).AlignItems(ui.Center).Children(func() {
		if r.Leading != nil {
			ui.Box(c.Key("lead")).Shrink(0).Children(r.Leading)
		}
		if r.InlineTags {
			ui.Row(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				if r.TitlePrefix != nil {
					r.TitlePrefix()
				}
				ui.Text(c.Key("title"), r.Title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
				if len(r.Tags) > 0 {
					kit.Tags(c.Key("tags"), r.Tags...)
				}
			})
		} else {
			ui.Column(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
				if r.TitlePrefix != nil {
					ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
						r.TitlePrefix()
						ui.Text(c.Key("title"), r.Title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
					})
				} else {
					ui.Text(c.Key("title"), r.Title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").FillWidth()
				}
				if len(r.Tags) > 0 {
					kit.Tags(c.Key("tags"), r.Tags...)
				} else if r.Detail != "" {
					ui.Text(c.Key("desc"), r.Detail).FontSize(kit.RowFont).TextColor(headingInk(p)).SingleLine().Ellipsis("…").FillWidth()
				}
			})
		}
		if r.Trailing != nil {
			ui.Row(c.Key("trail")).Shrink(0).Gap(8).AlignItems(ui.Center).Children(r.Trailing)
		}
	})
}

// inspectorRowBase is a row's surface: a button filled on hover when it
// opens something, a plain row otherwise.
func inspectorRowBase(c *ui.Context, key any, label string, open func()) ui.Element {
	p := theme.Of(c)
	if open == nil {
		return ui.Row(c.Key(key))
	}
	b := ui.ButtonBase(c.Key(key)).Label(label).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).OnClick(open)
	if b.Hovered() {
		b.Background(p.Hover)
	}
	return b
}

// inspectorFactRow is a label/value row of an inspectorGroup.
func inspectorFactRow(c *ui.Context, key string, first bool, label, value string, dot *ui.Color) {
	p := theme.Of(c)
	row := ui.Row(c.Key(key)).FillWidth().MinWidth(0).Padding(10, 12).Gap(12).AlignItems(ui.Center)
	if !first {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.Border)
	}
	row.Children(func() {
		ui.Text(c.Key("label"), label).Width(96).Shrink(0).FontSize(metricsOf(c).title).TextColor(p.MutedForeground).SingleLine().Ellipsis("…")
		ui.Row(c.Key("value")).Grow(1).Shrink(1).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
			if dot != nil {
				inspectorDot(c, "dot", 8, *dot)
			}
			ui.Text(c.Key("text"), value).FontSize(metricsOf(c).title).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
	})
}

// inspectorLink is a section's trailing action: an arrow named by label.
func inspectorLink(c *ui.Context, key, label string, run func()) {
	p := theme.Of(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
		Size(22, 22).Radius(p.Radius).AlignItems(ui.Center).Justify(ui.Center).OnClick(run)
	ink := headingInk(p)
	if b.Hovered() {
		ink = p.Foreground
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c.Key("icon"), icons.ChevronRight).FontSize(16).TextColor(ink) })
}

// inspectorProse is read-only text in a quiet well.
func inspectorProse(c *ui.Context, key, text string, lines int) {
	p := theme.Of(c)
	inspectorMaterial(c, ui.Box(c.Key(key)).FillWidth().Radius(10).Border(1, p.Border).Padding(10, 12)).Children(func() {
		ui.Text(c.Key("text"), text).FillWidth().FontSize(metricsOf(c).title).LineHeight(1.55).TextColor(p.Foreground).MaxLines(lines).Ellipsis("…")
	})
}
