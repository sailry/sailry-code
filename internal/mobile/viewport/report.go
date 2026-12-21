package viewport

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/reportblock"
)

// Markdown shares phone typography and wrapping across conversations, plans,
// attachments and repository previews. Leave copying and highlighting to MyGo.
func Markdown(t *ui.Theme) *markdown.Options {
	th := markdown.DefaultTheme(t)
	th.FontSize = 16
	th.StrongWeight, th.LinkWeight = 400, 400
	for i := range th.Headings {
		th.Headings[i].Weight = 400
	}
	return markdownOptions(t, th)
}

func reportName(project reportblock.Project) string {
	if name := strings.TrimSpace(project.Name); name != "" {
		return name
	}
	return strings.TrimSpace(project.Project)
}

func renderReportLists(observe reportText, project reportblock.Project) {
	list := func(key, title string, items []string) {
		clean := make([]string, 0, len(items))
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" {
				clean = append(clean, item)
			}
		}
		if len(clean) > 0 {
			renderMobileReportList(observe, key, title, clean)
		}
	}
	list("done", i18n.T("report_done"), project.Done)
	list("doing", i18n.T("report_doing"), project.Doing)
	list("risks", i18n.T("report_risks"), project.Risks)
	list("next", i18n.T("report_next"), project.Next)
}

func mobileReportHealth(raw string) string {
	switch raw {
	case "on_track":
		return i18n.T("report_health_on_track")
	case "at_risk":
		return i18n.T("report_health_at_risk")
	case "off_track":
		return i18n.T("report_health_off_track")
	default:
		return ""
	}
}

func reportInk(t *ui.Theme, health string) s.Color {
	switch health {
	case "on_track":
		return t.Success
	case "at_risk":
		return t.Warning
	case "off_track":
		return t.Danger
	default:
		return t.TextMuted
	}
}
