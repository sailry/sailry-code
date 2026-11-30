package desktop

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// leadReportRows bounds each section and the task rows of a project's card,
// so a long brief stays a glanceable daily report.
const (
	leadReportSectionRows = 4
	leadReportTaskRows    = 5
)

// renderLeadReport draws a lead's combined report as one card per project:
// its health, summary, what was done, is underway, at risk and next, and
// its tasks with their live state.
func renderLeadReport(c *ui.Context, router *assistantLinkRouter, node protocol.NodeID, code string) bool {
	var report service.LeadReport
	if json.Unmarshal([]byte(code), &report) != nil || len(report.Projects) == 0 {
		return false
	}
	wb := router.workbenchFor(node)
	ui.Column(c.Key("lead-report")).FillWidth().MinWidth(0).Gap(8).Children(func() {
		for i, project := range report.Projects {
			name := project.Name
			if name == "" && wb != nil {
				name = wb.projectNameFor(project.Project)
			}
			var rows []view.CardRow
			section := func(key, label string, tone view.CardTone, lines []string) {
				for j, line := range lines[:min(len(lines), leadReportSectionRows)] {
					if line = strings.TrimSpace(line); line != "" {
						rows = append(rows, view.CardRow{ID: fmt.Sprintf("%s-%d", key, j), Title: line, Status: label, StatusTone: tone})
					}
				}
			}
			section("done", i18n.T(c, "assistant_report_done"), view.CardToneSuccess, project.Done)
			section("doing", i18n.T(c, "assistant_report_doing"), view.CardToneInfo, project.Doing)
			section("risks", i18n.T(c, "assistant_report_risks"), view.CardToneWarning, project.Risks)
			section("next", i18n.T(c, "assistant_report_next"), view.CardToneNeutral, project.Next)
			rows = append(rows, liveTaskRows(c, router, node, project.Items[:min(len(project.Items), leadReportTaskRows)])...)
			(view.ActionCard{
				Title:      cmp.Or(name, i18n.T(c, "assistant_no_project")),
				Status:     healthLabel(c, project.Health),
				StatusTone: leadReportTone(project.Health),
				Detail:     strings.TrimSpace(project.Summary),
				Rows:       rows,
			}).Render(c.Key(i))
		}
	})
	return true
}

func leadReportTone(h service.Health) view.CardTone {
	switch h {
	case service.HealthOnTrack:
		return view.CardToneSuccess
	case service.HealthAtRisk:
		return view.CardToneWarning
	case service.HealthOffTrack:
		return view.CardToneDanger
	}
	return view.CardToneNeutral
}
