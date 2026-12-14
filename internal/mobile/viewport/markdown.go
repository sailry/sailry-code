package viewport

import (
	"fmt"
	"strings"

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
	return &markdown.Options{Theme: th, WrapCode: true, Code: map[string]func(*ui.Context, *markdown.CodeBlockView){
		"report": func(c *ui.Context, block *markdown.CodeBlockView) {
			report, ok := reportblock.Parse(block.Code())
			if !ok {
				markdown.DefaultCodeBlock(c, block)
				return
			}
			renderLeadReport(c, report)
		},
	}, CodeBlock: func(c *ui.Context, block *markdown.CodeBlockView) {
		box := ui.Column(c).FillWidth().Direction(ui.LeftToRight).Background(th.CodeBlockBackground).
			Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).Clip().Role(ui.RoleGroup)
		if block.Language != "" {
			box.Label(block.Language)
		}
		box.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Padding(0, 6, 0, th.FontSize*th.CodeBlockPadding).Gap(6).Children(func() {
				ui.Text(c, block.Language).Grow(1).Basis(0).MinWidth(0).SingleLine().Ellipsis("…").FontSize(14).TextColor(th.Muted).Unselectable()
				block.CopyButton(c).MinHeight(44).MinWidth(44).Shrink(0)
			})
			block.Body(c)
		})
	}}
}

func renderLeadReport(c *ui.Context, report reportblock.Report) {
	t := c.Theme()
	ui.Column(c.Key("lead-report")).FillWidth().Gap(10).Padding(12, 14).Radius(15).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		for i, project := range report.Projects {
			if i > 0 {
				ui.Box(c.Key(fmt.Sprintf("divider-%d", i))).FillWidth().Height(1).Background(t.Border)
			}
			ui.Column(c.Key(fmt.Sprintf("project-%d", i))).FillWidth().Gap(6).Children(func() {
				ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					name := strings.TrimSpace(project.Name)
					if name == "" {
						name = strings.TrimSpace(project.Project)
					}
					ui.Text(c.Key("name"), name).FontSize(15).TextColor(t.Text).Grow(1).MinWidth(0)
					if health := mobileReportHealth(project.Health); health != "" {
						ink := t.TextMuted
						switch project.Health {
						case "on_track":
							ink = t.Success
						case "at_risk":
							ink = t.Warning
						case "off_track":
							ink = t.Danger
						}
						ui.Text(c.Key("health"), health).FontSize(14).SingleLine().Padding(3, 7).
							Radius(8).Background(ink.Alpha(.09)).TextColor(ink).Shrink(0)
					}
				})
				if summary := strings.TrimSpace(project.Summary); summary != "" {
					ui.Text(c.Key("summary"), summary).FillWidth().FontSize(15).LineHeight(1.45).TextColor(t.Text)
				}
				renderMobileReportList(c, "done", i18n.T("report_done"), project.Done)
				renderMobileReportList(c, "doing", i18n.T("report_doing"), project.Doing)
				renderMobileReportList(c, "risks", i18n.T("report_risks"), project.Risks)
				renderMobileReportList(c, "next", i18n.T("report_next"), project.Next)
			})
		}
	})
}

func renderMobileReportList(c *ui.Context, key, title string, items []string) {
	clean := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			clean = append(clean, item)
		}
	}
	if len(clean) == 0 {
		return
	}
	t := c.Theme()
	ui.Column(c.Key(key)).FillWidth().Gap(3).Children(func() {
		ui.Text(c.Key("label"), title).FontSize(14).TextColor(t.TextMuted)
		for i, item := range clean {
			ui.Text(c.Key(fmt.Sprintf("item-%d", i)), "• "+item).FillWidth().FontSize(15).LineHeight(1.4).TextColor(t.Text)
		}
	})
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
