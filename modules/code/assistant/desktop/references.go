package desktop

import (
	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

// renderReferences lists the conversation's work items as light chips above
// the shared transcript; full cards belong to the board. A chip, named by the
// item number, returns to its card.
func renderReferences(c *ui.Context, items []service.Item, locate func(service.Item)) {
	if len(items) == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key("references")).FillWidth().Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(m.item).Padding(m.item, m.edge).AlignItems(ui.Center).Children(func() {
			ui.Text(c, i18n.T(c, "assistant_board_preview")).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			for _, item := range items {
				referenceChip(c, item, locate)
			}
		})
		ui.Box(c.Key("rule")).FillWidth().Height(1).Background(p.Separator())
	})
}

func referenceChip(c *ui.Context, item service.Item, locate func(service.Item)) {
	p, m := theme.Of(c), metricsOf(c)
	chip := ui.ButtonBase(c.Key(item.ID)).Label(itemNumber(item.ID)).Radius(999).Border(1, p.Border).
		Padding(m.hair, m.edge).Shrink(1).MinWidth(0).FocusRingColor(p.Ring).Cursor(ui.CursorPointer).OnClick(func() { locate(item) })
	switch {
	case chip.Pressed():
		chip.Background(p.Active)
	case chip.Hovered():
		chip.Background(p.Hover)
	default:
		// The border alone vanishes on dark themes; the inset fill keeps the
		// chip readable as a control.
		chip.Background(p.Muted)
	}
	kit.Tooltip(c, chip, item.Title)
	chip.Children(func() {
		ui.Row(c).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
			statusDot(c, item.Status)
			ui.Text(c, itemNumber(item.ID)).FontSize(m.caption).TextColor(p.MutedForeground).SingleLine().Shrink(0)
			ui.Text(c, item.Title).FontSize(m.caption).TextColor(p.Foreground).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
		})
	})
}
