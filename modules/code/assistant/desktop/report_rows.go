package desktop

import (
	"fmt"
	"github.com/sailry/sailry-harness/sdk/native/protocol"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

type projectReportsUIState struct {
	expanded map[string]bool // toggled reports; absent follows the default
}

type projectReportsUIKey struct{}

// reportKey tells reports apart across projects in the global view.
func reportKey(r service.Report) string { return fmt.Sprintf("%s-%d", r.Project, r.ID) }

// renderProjectReportRow is one report: the health-toned mark, the summary
// with its kind (and project, across projects), and when open the done,
// doing, risks and next sections with the tasks it names.
func renderProjectReportRow(c *ui.Context, s screen, a screenActions, report service.Report, expanded bool, onToggle func()) {
	p, m := theme.Of(c), metricsOf(c)
	kindLabel := i18n.T(c, "assistant_report_kind_update")
	if report.Kind == service.ReportKindBrief {
		kindLabel = i18n.T(c, "assistant_report_kind_brief")
	}
	tags := []string{kindLabel}
	if report.Health != service.HealthUnknown {
		tags = append([]string{healthLabel(c, report.Health)}, tags...)
	}
	if s.GlobalList {
		if name := screenProjectName(s, report.Project); name != "" {
			tags = append([]string{name}, tags...)
		}
	}
	tone := p.MutedForeground
	if report.Health != service.HealthUnknown {
		tone = healthTone(p, report.Health)
	}
	props := kit.ListRowProps{
		Title: report.Summary, Tags: tags, Open: onToggle, Selected: false,
		Leading: func() { kindMark(c, iconFileText, tone) },
	}
	if report.At > 0 {
		props.Meta = clockStamp(report.At)
	}
	hasDetails := len(report.Done) > 0 || len(report.Doing) > 0 || len(report.Risks) > 0 || len(report.Next) > 0 || len(report.Items) > 0
	if expanded && hasDetails {
		props.Below = func() {
			ui.Column(c.Key("body")).FillWidth().Gap(m.cardInset).PaddingY(m.tight).Children(func() {
				renderReportBulletSection(c, "done", i18n.T(c, "assistant_report_done"), report.Done)
				renderReportBulletSection(c, "doing", i18n.T(c, "assistant_report_doing"), report.Doing)
				renderReportBulletSection(c, "risks", i18n.T(c, "assistant_report_risks"), report.Risks)
				renderReportBulletSection(c, "next", i18n.T(c, "assistant_report_next"), report.Next)
				if len(report.Items) > 0 {
					ui.Row(c.Key("items")).FillWidth().Wrap().Gap(m.tight).AlignItems(ui.Center).Children(func() {
						for _, id := range report.Items {
							id := id
							kit.Secondary(c.Key(id), itemNumber(id)).OnClick(func() {
								if a.OpenTaskByID != nil {
									a.OpenTaskByID(id)
								}
							})
						}
					})
				}
			})
		}
	}
	kit.ListRow(c, reportKey(report), props)
}

// screenProjectName is a chartered project's name.
func screenProjectName(s screen, id protocol.ProjectID) string {
	for _, row := range s.CharterProjects {
		if row.ProjectID == id {
			return row.Name
		}
	}
	return ""
}

func renderReportBulletSection(c *ui.Context, key, heading string, lines []string) {
	if len(lines) == 0 {
		return
	}
	p, m := theme.Of(c), metricsOf(c)
	ui.Column(c.Key(key)).FillWidth().Gap(kit.TitleGap).Children(func() {
		ui.Text(c.Key("heading"), heading).FontSize(kit.RowFont).TextColor(p.MutedForeground).SingleLine()
		for i, line := range lines {
			ui.Row(c.Key(i)).FillWidth().Gap(m.item).AlignItems(ui.Start).Children(func() {
				ui.Text(c.Key("dot"), "•").FontSize(kit.RowFont).TextColor(p.Description()).Shrink(0)
				ui.Text(c.Key("line"), line).FontSize(kit.RowFont).LineHeight(1.45).TextColor(p.Foreground).Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}
