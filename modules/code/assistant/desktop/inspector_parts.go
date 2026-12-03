package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// The contact card's parts. Text is the theme's body size (metrics.title,
// 14 DIP) at regular weight; only pills, badges and counters use the 12 DIP
// caption (metrics.caption).
// Each group opens with a muted title (no rule between groups) and lays its
// rows on the card itself, filled only while hovered. Rows and headings pad
// by inspectorInset, so their text lines up.

// inspectorSection is one titled group of the contact card: the title, an
// optional trailing control, then the body.
func inspectorSection(c *ui.Context, key, title string, trailing, body func()) {
	inspectorSectionCount(c, key, title, "", trailing, body)
}

// inspectorSectionCount is an inspectorSection whose title carries a count
// after it; an empty count is none.
func inspectorSectionCount(c *ui.Context, key, title, count string, trailing, body func()) {
	ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(2).Children(func() {
		cardGroupHead(c, "head", ui.Color{}, title, count, trailing)
		if body != nil {
			ui.Column(c.Key("body")).FillWidth().MinWidth(0).Gap(2).Children(body)
		}
	})
}

// cardGroupHead is a contact card group's heading: an optional status dot,
// the muted title, its fainter count, and a trailing control at the end.
func cardGroupHead(c *ui.Context, key string, dot ui.Color, title, count string, trailing func()) {
	p := theme.Of(c)
	ui.Row(c.Key(key)).FillWidth().MinHeight(28).Gap(8).Padding(6, inspectorInset, 2, inspectorInset).AlignItems(ui.Center).Children(func() {
		if dot != (ui.Color{}) {
			inspectorDot(c, "dot", 7, dot)
		}
		ui.Text(c.Key("title"), title).FontSize(metricsOf(c).title).TextColor(p.HeadingInk()).SingleLine().Shrink(1).MinWidth(0)
		if count != "" {
			ui.Text(c.Key("count"), count).FontSize(metricsOf(c).title).TextColor(p.HeadingInk()).SingleLine().Shrink(0)
		}
		ui.Box(c.Key("gap")).Grow(1)
		if trailing != nil {
			trailing()
		}
	})
}

// inspectorInset is a row's inner padding, and how far the section's
// edge sits outside its title.
const inspectorInset = 8

// inspectorEmpty is a section's empty state: a dashed empty card matching
// Settings' ModalList empty state.
func inspectorEmpty(c *ui.Context, text string) {
	p := theme.Of(c)
	ui.Column(c.Key("empty")).FillWidth().Padding(4, inspectorInset, 4, inspectorInset).Children(func() {
		ui.Text(c, text).FontSize(14).TextAlign(ui.Center).Padding(16).FillWidth().
			Border(1, p.Border).BorderStyle(ui.BorderDashed).Radius(p.RadiusLg).TextColor(p.MutedForeground)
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

// inspectorDot is a status dot.
func inspectorDot(c *ui.Context, key string, size float32, tone ui.Color) {
	ui.Box(c.Key(key)).Size(size, size).Radius(size / 2).Background(tone).Shrink(0)
}

// inspectorGroup holds a section's rows, set apart by a hair of space.
func inspectorGroup(c *ui.Context, key string, rows func()) {
	ui.Column(c.Key(key)).FillWidth().MinWidth(0).Gap(2).Children(rows)
}

// inspectorRow is a row of an inspectorGroup: leading, a title over a
// muted line, trailing facts. A nil open draws it inert.
type inspectorRow struct {
	Leading     func()
	TitlePrefix func()
	Title       string
	Detail      string
	// Meta is the line under the title: each part its own icon and text,
	// the parts spaced apart.
	Meta     []inspectorMeta
	Trailing func()
	Open     func()
}

func renderInspectorRow(c *ui.Context, key any, r inspectorRow) {
	p := theme.Of(c)
	row := inspectorRowBase(c, key, r.Title, r.Open)
	vPad := float32(8)
	if len(r.Meta) == 0 && r.Detail == "" {
		vPad = 3
	}
	row.FillWidth().MinWidth(0).Padding(vPad, inspectorInset).Radius(8).Gap(10).AlignItems(ui.Center).Children(func() {
		if r.Leading != nil {
			ui.Box(c.Key("lead")).Shrink(0).Children(r.Leading)
		}
		ui.Column(c.Key("texts")).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
			if r.TitlePrefix != nil {
				ui.Row(c.Key("head")).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					r.TitlePrefix()
					ui.Text(c.Key("title"), r.Title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").Grow(1).Shrink(1).MinWidth(0)
				})
			} else {
				ui.Text(c.Key("title"), r.Title).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").FillWidth()
			}
			if len(r.Meta) > 0 {
				renderInspectorMeta(c, r.Meta)
			} else if r.Detail != "" {
				ui.Text(c.Key("desc"), r.Detail).FontSize(kit.CaptionFont).TextColor(p.HeadingInk()).SingleLine().Ellipsis("…").FillWidth()
			}
		})
		if r.Trailing != nil {
			ui.Row(c.Key("trail")).Shrink(0).Gap(8).AlignItems(ui.Center).Children(r.Trailing)
		}
	})
}

// inspectorMeta is a part of a row's meta line: its icon, drawn at size
// in the line's color, and its text.
type inspectorMeta struct {
	Icon func(c *ui.Context, size float32, ink ui.Color)
	Text string
}

// renderInspectorMeta lays a row's meta parts on one line, each its icon
// then its text, the parts kept apart by a wider gap than inside one.
func renderInspectorMeta(c *ui.Context, parts []inspectorMeta) {
	ink := theme.Of(c).MutedForeground
	ui.Row(c.Key("meta")).FillWidth().MinWidth(0).Gap(12).AlignItems(ui.Center).Children(func() {
		for i, m := range parts {
			ui.Row(c.Key(i)).Shrink(1).MinWidth(0).Gap(5).AlignItems(ui.Center).Children(func() {
				if m.Icon != nil {
					ui.Box(c.Key("icon")).Size(14, 14).Shrink(0).Center().Children(func() { m.Icon(c, 14, ink) })
				}
				ui.Text(c.Key("text"), m.Text).FontSize(kit.RowFont).TextColor(ink).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			})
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

// inspectorLink is a section's trailing action: an arrow named by label.
func inspectorLink(c *ui.Context, key, label string, run func()) {
	p := theme.Of(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Cursor(ui.CursorPointer).FocusRingColor(p.Ring).
		Size(22, 22).Radius(p.Radius).AlignItems(ui.Center).Justify(ui.Center).OnClick(run)
	ink := p.HeadingInk()
	if b.Hovered() {
		ink = p.Foreground
		b.Background(p.Hover)
	}
	b.Children(func() { ui.Icon(c.Key("icon"), icons.ChevronRight).FontSize(16).TextColor(ink) })
}
