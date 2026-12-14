package desktop

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/reportblock"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func renderLeadReportBlock(c *ui.Context, raw string) bool {
	report, ok := reportblock.Parse(raw)
	if !ok {
		return false
	}
	pal := theme.Of(c)
	ui.Column(c.Key("lead-report")).FillWidth().Gap(10).Padding(12, 14).Radius(pal.RadiusLg).
		Background(pal.Foreground.Alpha(0.03)).Border(1, pal.Border).Children(func() {
		for i, project := range report.Projects {
			if i > 0 {
				ui.Box(c.Key(fmt.Sprintf("divider-%d", i))).FillWidth().Height(1).Background(pal.Border)
			}
			ui.Column(c.Key(fmt.Sprintf("project-%d", i))).FillWidth().Gap(6).Children(func() {
				ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					name := strings.TrimSpace(project.Name)
					if name == "" {
						name = strings.TrimSpace(project.Project)
					}
					ui.Text(c.Key("name"), name).FontSize(kit.RowFont).TextColor(pal.HeadingInk()).Grow(1).MinWidth(0)
					if project.Health != "" {
						ui.Text(c.Key("health"), i18n.T(c, healthLocaleKey(project.Health))).FontSize(kit.BadgeFont).
							TextColor(reportHealthColor(pal, project.Health)).SingleLine()
					}
				})
				if summary := strings.TrimSpace(project.Summary); summary != "" {
					ui.Text(c.Key("summary"), summary).FontSize(kit.RowFont).LineHeight(1.5).
						TextColor(pal.Foreground.Alpha(0.9)).FillWidth()
				}
				renderLeadReportList(c, "done", i18n.T(c, "tasks_report_done"), project.Done)
				renderLeadReportList(c, "doing", i18n.T(c, "tasks_report_doing"), project.Doing)
				renderLeadReportList(c, "risks", i18n.T(c, "tasks_report_risks"), project.Risks)
				renderLeadReportList(c, "next", i18n.T(c, "tasks_report_next"), project.Next)
			})
		}
	})
	return true
}

func renderLeadReportList(c *ui.Context, key, label string, items []string) {
	items = cleanReportItems(items)
	if len(items) == 0 {
		return
	}
	ui.Column(c.Key(key)).FillWidth().Gap(3).Children(func() {
		ui.Text(c.Key("label"), label).FontSize(kit.RowFont).TextColor(theme.Of(c).SecondaryInk())
		for i, item := range items {
			ui.Text(c.Key(fmt.Sprintf("item-%d", i)), "• "+item).FontSize(kit.RowFont).LineHeight(1.4).FillWidth()
		}
	})
}

func cleanReportItems(items []string) []string {
	clean := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			clean = append(clean, item)
		}
	}
	return clean
}

func healthLocaleKey(health string) string {
	switch health {
	case "on_track":
		return "tasks_health_on_track"
	case "at_risk":
		return "tasks_health_at_risk"
	case "off_track":
		return "tasks_health_off_track"
	default:
		return "tasks_health_unknown"
	}
}

func reportHealthColor(pal *theme.Palette, health string) ui.Color {
	switch health {
	case "on_track":
		return pal.Success
	case "at_risk":
		return pal.Warning
	case "off_track":
		return pal.Danger
	default:
		return pal.MutedForeground
	}
}
