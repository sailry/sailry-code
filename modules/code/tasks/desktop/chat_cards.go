package desktop

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/tasks/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	leadReportSectionRows = 4
	leadReportTaskRows    = 5
)

func registerChatTaskBlocks(assembly *native.Assembly, bv *boardView, router *taskLinkRouter) {
	if assembly == nil {
		return
	}
	assembly.RegisterMarkdownBlock("tasks", func(c *ui.Context, _ protocol.NodeID, code string) bool {
		return renderTasksMarkdownBlock(c, bv, router, code)
	})
	assembly.RegisterMarkdownBlock("lead-report", func(c *ui.Context, _ protocol.NodeID, code string) bool {
		return renderLeadReportBlock(c, bv, code)
	})
}

func parseTaskToken(raw string) (uint64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "#")
	if len(s) >= 2 && (s[0] == 'T' || s[0] == 't') && s[1] == '-' {
		s = s[2:]
	}
	if s == "" {
		return 0, false
	}
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 {
		return 0, false
	}
	return id, true
}

func parseTaskBlockIDs(code string) []uint64 {
	var ids []uint64
	seen := make(map[uint64]bool)
	for _, field := range strings.FieldsFunc(code, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' || r == '\t'
	}) {
		if id, ok := parseTaskToken(field); ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

func renderTasksMarkdownBlock(c *ui.Context, bv *boardView, router *taskLinkRouter, code string) bool {
	ids := parseTaskBlockIDs(code)
	if len(ids) == 0 {
		return false
	}
	pal := theme.Of(c)
	ui.Column(c.Key("tasks-block")).FillWidth().Gap(6).Children(func() {
		for _, id := range ids {
			item, found := bv.item(id)
			title := fmt.Sprintf("#T-%d", id)
			status := ""
			projName := ""
			var execMeta executorMeta
			hasExec := false
			if found {
				if t := strings.TrimSpace(item.Title); t != "" {
					title = fmt.Sprintf("#T-%d %s", id, t)
				}
				status = statusLabel(c, item.Status)
				projName = bv.projectName(item.Project)
				execKey := cmp.Or(item.ContactExecutor(), item.SourceGroup)
				execMeta, hasExec = bv.executorInfo(execKey)
			}
			taskID := id
			row := ui.ButtonBase(c.Key(id)).Label(title).FillWidth().Padding(8, 12).Radius(10).Gap(8).
				AlignItems(ui.Center).Background(pal.Foreground.Alpha(0.04)).Cursor(ui.CursorPointer).
				OnClick(func() {
					if router != nil {
						router.openTask(taskID)
					}
				})
			if row.Hovered() {
				row.Background(pal.Hover)
			}
			row.Children(func() {
				if found {
					if bv.itemHasRunningSession(item) {
						kit.Loader(c, 12)
					} else {
						renderStatusDot(c, item.Status)
					}
				}
				ui.Text(c.Key("title"), title).FontSize(14).TextColor(pal.Foreground).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
				if projName != "" {
					kit.Badge(c.Key("proj"), projName, kit.Neutral).Shrink(0)
				}
				if hasExec {
					renderExecutorAvatar(c, execMeta, 18)
				}
				if status != "" {
					ui.Text(c.Key("status"), status).FontSize(14).TextColor(pal.MutedForeground).SingleLine().Shrink(0)
				}
			})
		}
	})
	return true
}

func renderLeadReportBlock(c *ui.Context, bv *boardView, code string) bool {
	var report service.LeadReport
	if json.Unmarshal([]byte(code), &report) != nil || len(report.Projects) == 0 {
		return false
	}
	ui.Column(c.Key("lead-report")).FillWidth().MinWidth(0).Gap(8).Children(func() {
		for i, project := range report.Projects {
			name := strings.TrimSpace(project.Name)
			if name == "" && bv != nil {
				name = bv.projectName(project.Project)
			}
			var rows []view.CardRow
			section := func(key, label string, tone view.CardTone, lines []string) {
				for j, line := range lines[:min(len(lines), leadReportSectionRows)] {
					if line = strings.TrimSpace(line); line != "" {
						rows = append(rows, view.CardRow{
							ID:         fmt.Sprintf("%s-%d", key, j),
							Title:      line,
							Status:     label,
							StatusTone: tone,
						})
					}
				}
			}
			section("done", i18n.T(c, "tasks_report_done"), view.CardToneSuccess, project.Done)
			section("doing", i18n.T(c, "tasks_report_doing"), view.CardToneInfo, project.Doing)
			section("risks", i18n.T(c, "tasks_report_risks"), view.CardToneWarning, project.Risks)
			section("next", i18n.T(c, "tasks_report_next"), view.CardToneNeutral, project.Next)
			for _, id := range project.Items[:min(len(project.Items), leadReportTaskRows)] {
				if item, ok := bv.item(id); ok {
					rows = append(rows, view.CardRow{
						ID:         fmt.Sprintf("task-%d", id),
						Title:      fmt.Sprintf("#T-%d %s", id, strings.TrimSpace(item.Title)),
						Status:     statusLabel(c, item.Status),
						StatusTone: statusCardTone(item.Status),
					})
				}
			}
			(view.ActionCard{
				Title:      cmp.Or(name, i18n.T(c, "tasks_no_project")),
				Status:     healthLabel(c, project.Health),
				StatusTone: leadReportTone(project.Health),
				Detail:     strings.TrimSpace(project.Summary),
				Rows:       rows,
			}).Render(c.Key(i))
		}
	})
	return true
}

func statusCardTone(status service.Status) view.CardTone {
	switch status {
	case service.Done:
		return view.CardToneSuccess
	case service.InProgress:
		return view.CardToneWarning
	case service.InReview:
		return view.CardToneInfo
	case service.Failed:
		return view.CardToneDanger
	default:
		return view.CardToneNeutral
	}
}

func leadReportTone(h service.Health) view.CardTone {
	switch h {
	case service.HealthOnTrack:
		return view.CardToneSuccess
	case service.HealthAtRisk:
		return view.CardToneWarning
	case service.HealthOffTrack:
		return view.CardToneDanger
	default:
		return view.CardToneNeutral
	}
}
