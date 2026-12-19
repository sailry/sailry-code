package mobile

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (th *thread) toggle(key string, shown bool) func() {
	return func() {
		th.scroll.HoldPlace()
		th.expanded[key] = !shown
	}
}

var activityNames = map[string]i18n.Key{
	"load_skill":          i18n.Key("activity_load_skill"),
	"read_skill_resource": i18n.Key("activity_read_skill_resource"),
	"tool_search":         i18n.Key("activity_tool_search"),
	"set_session_title":   i18n.Key("activity_set_session_title"),
	"present_files":       i18n.Key("activity_present_files"),
	"list_sessions":       i18n.Key("activity_list_sessions"),
	"read_session":        i18n.Key("activity_read_session"),
	"search_session":      i18n.Key("activity_search_session"),
	"read_tool_output":    i18n.Key("activity_read_tool_output"),
	"compact_context":     i18n.Key("activity_compact_context"),
	"plan_review":         i18n.Key("activity_plan_review"),
}

func toolActivity(m inbox.Message) (summary string, working, failed bool) {
	var parts []string
	for _, a := range m.Activity {
		n := a.Count
		if n <= 0 {
			continue
		}
		working = working || a.Running
		failed = failed || a.Warning
		var part string
		switch a.Kind {
		case "read":
			part = i18n.Count("activity_read_files", n)
		case "command":
			part = i18n.Count("activity_run_commands", n)
		case "list":
			part = i18n.Count("activity_list_directories", n)
		case "search":
			part = i18n.Count("activity_searches", n)
		case "edit":
			part = i18n.Count("activity_edits", n)
		default:
			switch {
			case a.Kind == "named":
				part = i18n.Label(a.Label)
			case a.Kind == "load_skill" && a.Skill != "":
				part = i18n.With("activity_with_skill", "name", a.Skill)
			case activityNames[a.Kind] != "":
				part = activityNames[a.Kind].Text()
			}
			if part == "" {
				part = i18n.Count("activity_tool_calls", n)
			} else if n > 1 {
				part += fmt.Sprintf(" ×%d", n)
			}
		}
		if len(parts) > 0 && a.Kind != "named" && a.Skill == "" {
			part = strings.ToLower(part)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, i18n.T("common_clause_separator")), working && m.Running, failed
}

func checklistSummary(m inbox.Message) (string, string, bool) {
	title := i18n.T("activity_tasks")
	active := ""
	for _, step := range m.Steps {
		if step.State == "in_progress" && m.Running {
			active = step.Description
			break
		}
	}
	if m.Completed == len(m.Steps) {
		title = i18n.T("activity_all_done")
	}
	count := fmt.Sprintf("%d/%d", m.Completed, len(m.Steps))
	return title, count, active != ""
}

func (th *thread) activityRunning(m inbox.Message) bool {
	return m.Turn != th.stopped && slices.ContainsFunc(m.Activity, func(a inbox.Activity) bool {
		return a.Count > 0 && a.Running
	}) && (m.Running || th.active() == m.Turn)
}
