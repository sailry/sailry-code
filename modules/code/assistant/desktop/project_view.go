package desktop

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/icons"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type projectReportsUIState struct {
	expanded map[string]bool // toggled reports; absent follows the default
}

type projectReportsUIKey struct{}

// renderProjectTitle is the Shell header's title: the project name, its
// health and lead tags, then the page's tabs as a segmented control.
func renderProjectTitle(c *ui.Context, s screen, a screenActions) {
	p, m := theme.Of(c), metricsOf(c)
	ui.Row(c.Key("project-title")).Gap(m.item).AlignItems(ui.Center).MinWidth(0).Children(func() {
		name := s.ProjectName
		if name == "" {
			name = i18n.T(c, "assistant_project")
		}
		ui.Text(c, name).FontSize(kit.RowFont).TextColor(p.Foreground).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if s.Charter != nil && s.Charter.Health != service.HealthUnknown {
			kit.Badge(c.Key("health"), healthLabel(c, s.Charter.Health), healthBadgeTone(s.Charter.Health)).Shrink(0)
		}
		if s.Charter != nil {
			kit.Tags(c.Key("lead"), s.ProjectLead.displayName(c)).Shrink(0)
		}
		if s.LeadSessionWaiting {
			dot := ui.Box(c.Key("wait")).Size(m.dot, m.dot).Radius(m.dot / 2).Background(p.Warning).Shrink(0)
			kit.Tooltip(c, dot, i18n.T(c, "assistant_waiting_badge"))
		}
		issues := i18n.T(c, "assistant_project_tab_triage")
		if s.OpenTriageCount > 0 {
			issues = i18n.T(c, "assistant_project_tab_triage_count", "count", fmt.Sprint(s.OpenTriageCount))
		}
		tabs := []projectTab{projectTabLead, projectTabBoard, projectTabTriage, projectTabReports}
		labels := []string{i18n.T(c, "assistant_project_tab_lead"), i18n.T(c, "assistant_project_tab_board"), issues, i18n.T(c, "assistant_project_tab_reports")}
		selected := max(0, slices.Index(tabs, s.ProjectTab))
		seg := kit.Segmented(c, "project-tabs", &selected, labels, kit.SegmentedProps{}).Shrink(0)
		if seg.Changed() && selected >= 0 && selected < len(tabs) && a.SelectProjectTab != nil {
			a.SelectProjectTab(tabs[selected])
		}
	})
}

// renderProjectHeader fills the Shell header's trailing slot with the
// current tab's controls and the project's sources and settings.
func renderProjectHeader(c *ui.Context, p *workbench, scope service.Scope, s screen, a screenActions) {
	m := metricsOf(c)
	ui.Row(c.Key("project-header")).Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		switch s.ProjectTab {
		case projectTabLead:
			if header := s.Conversation.Header; header != nil && p.active && p.visible() && p.view == viewProject && p.projectTab == projectTabLead {
				header(c.Key(scope), "")
			}
		case projectTabBoard:
			from := s
			from.Project = s.SelectedProject.String()
			renderNewTaskButton(c, s, a, from)
		case projectTabTriage:
			renderTriageHeader(c, s, a)
		}
		if s.Charter != nil && a.OpenCharterDialog != nil {
			kit.IconButton(c.Key("project-settings"), icons.Settings2, i18n.T(c, "assistant_project_settings"), m.control, false).
				Disabled(!s.CanWrite).OnClick(func() {
				a.OpenCharterDialog(s.SelectedProject)
			})
		}
	})
}

// renderProjectReports is the reports timeline, newest first and grouped by
// day. The latest report starts open; a click on any one toggles it.
func renderProjectReports(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	root := ui.Column(c.Key("project-reports")).FillWidth().Grow(1).Basis(0).MinHeight(0).MinWidth(0)
	state := ui.Local(c.Root(), projectReportsUIKey{}, func() projectReportsUIState {
		return projectReportsUIState{expanded: make(map[string]bool)}
	})
	root.Children(func() {
		if len(s.ProjectReports) == 0 {
			ui.Column(c.Key("empty")).FillWidth().Grow(1).Justify(ui.Center).Padding(m.pane).Children(func() {
				kit.Result(c, kit.ResultProps{
					Icon:     iconReports,
					Title:    i18n.T(c, "assistant_reports_empty"),
					SubTitle: i18n.T(c, "assistant_reports_empty_hint"),
				})
			})
			return
		}
		latest := reportKey(s.ProjectReports[0])
		ui.Scroll(c.Key("list")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Column(c.Key("inner")).FillWidth().Padding(m.inset).AlignItems(ui.Center).Children(func() {
				ui.Column(c.Key("col")).FillWidth().MaxWidth(c.Theme().Space(220)).Gap(m.section).Children(func() {
					for _, day := range groupByDay(c, s.ProjectReports, func(r service.Report) int64 { return r.At }) {
						day := day
						ui.Column(c.Key(day.key)).FillWidth().Children(func() {
							kit.ListHeading(c, day.label)
							kit.ListGroup(c, "rows", func() {
								for _, i := range day.rows {
									report := s.ProjectReports[i]
									key := reportKey(report)
									toggled, ok := state.expanded[key]
									expanded := key == latest
									if ok {
										expanded = toggled
									}
									renderProjectReportRow(c, s, a, report, expanded, func() {
										if state.expanded == nil {
											state.expanded = make(map[string]bool)
										}
										state.expanded[key] = !expanded
									})
								}
							})
						})
					}
				})
			})
		})
	})
}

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
