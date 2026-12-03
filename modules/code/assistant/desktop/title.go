package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func renderTitle(c *ui.Context, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("title")).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
		ui.Text(c, s.Identity.displayName(c)).FontSize(m.title).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if s.Identity.Waiting {
			dot := ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			kit.Tooltip(c, dot, i18n.T(c, "assistant_waiting_badge"))
		}
	})
}
