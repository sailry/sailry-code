package desktop

import (
	"github.com/egoist/mygo/ui"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func activityNotice(c *ui.Context, icon *ui.SVG, text string) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c).FillWidth().Padding(m.item).Gap(m.item).AlignItems(ui.Center).Children(func() {
		if icon != nil {
			ui.Icon(c, icon).FontSize(m.mark).TextColor(p.Description()).Shrink(0)
		}
		ui.Text(c, text).FontSize(kit.RowFont).TextColor(p.MutedForeground).Shrink(1).MinWidth(0)
	})
}

func activityTitle(c *ui.Context, title string) string {
	if title == "" {
		return i18n.T(c, "assistant_activity_untitled")
	}
	return title
}

func activityStatus(c *ui.Context, act activityEntry) string {
	switch act.Kind {
	case "approval":
		return i18n.T(c, "assistant_activity_approval")
	case "input":
		return i18n.T(c, "assistant_activity_input")
	case "running":
		return i18n.T(c, "assistant_activity_running")
	case "queued":
		return i18n.T(c, "assistant_activity_queued")
	case "stopping":
		return i18n.T(c, "chat_stopping")
	case "background":
		return i18n.T(c, "assistant_activity_background")
	case "completed":
		return i18n.T(c, "assistant_card_turn_finished")
	case "failed":
		return i18n.T(c, "assistant_activity_failed")
	case "cancelled":
		return i18n.T(c, "assistant_activity_cancelled")
	case "interrupted":
		return i18n.T(c, "assistant_card_interrupted")
	case "follow-up":
		return statusLabel(c, act.Stage)
	}
	return ""
}
