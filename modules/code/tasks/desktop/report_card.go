package desktop

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/reportblock"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
)

func renderLeadReportBlock(c *ui.Context, raw string, props kit.MarkdownProps) bool {
	report, ok := reportblock.Parse(raw)
	if !ok {
		return false
	}
	ui.Dynamic(func() {
		var paragraphs []string
		for _, project := range report.Projects {
			name := cmp.Or(strings.TrimSpace(project.Name), project.Project)
			if project.Health != "" {
				name = strings.TrimSpace(name + "  " + i18n.T(c, healthLocaleKey(project.Health)))
			}
			if name != "" {
				paragraphs = append(paragraphs, name)
			}
			if summary := strings.TrimSpace(project.Summary); summary != "" {
				paragraphs = append(paragraphs, summary)
			}
			for _, section := range []struct {
				key   string
				items []string
			}{
				{"tasks_report_done", project.Done}, {"tasks_report_doing", project.Doing}, {"tasks_report_risks", project.Risks}, {"tasks_report_next", project.Next},
			} {
				var lines []string
				for _, line := range section.items {
					if line = strings.TrimSpace(line); line != "" {
						lines = append(lines, "- "+line)
					}
				}
				if len(lines) > 0 {
					paragraphs = append(paragraphs, i18n.T(c, section.key)+"\n\n"+strings.Join(lines, "\n"))
				}
			}
		}
		kit.Markdown(c, strings.Join(paragraphs, "\n\n"), props).Key("lead-report").Style(style.Width(style.Fill))
	})
	return true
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
