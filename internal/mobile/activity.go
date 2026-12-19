package mobile

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/mobile/i18n"
	"github.com/sailry/sailry-code/internal/mobile/inbox"
)

func (th *thread) toggle(key string, shown bool) func() {
	return func() {
		th.scroll.HoldPlace()
		th.expanded[key] = !shown
	}
}

func chevron(c *ui.Context, shown bool) {
	e := icon(c, arrow, 15, c.Theme().TextMuted)
	var angle float32
	if shown {
		angle = 90
	}
	e.Rotate(e.Animate("angle", angle, 165*time.Millisecond))
}

func (th *thread) checklist(c *ui.Context, m inbox.Message) bool {
	key := "steps:" + m.ID
	t := c.Theme()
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
	ui.Column(c.Key(key)).FillWidth().Background(t.Surface).Radius(17).PaddingX(14).Children(func() {
		ui.Row(c).Height(44).Gap(8).AlignItems(ui.Center).Children(func() {
			icon(c, listIcon, 17, t.TextMuted)
			label(c, title, 15, t.Text).Grow(1).Basis(0)
			label(c, count, 14, t.TextMuted)
		})
		taskRows(c, m)
	})
	return active != ""
}

func taskRows(c *ui.Context, m inbox.Message) {
	t := c.Theme()
	ui.Column(c.Key("items")).FillWidth().PaddingBottom(9).Children(func() {
		line(c, 0)
		ui.Box(c).Height(5)
		for i, step := range m.Steps {
			ui.Row(c.Key(i)).Gap(9).AlignItems(ui.Center).MinHeight(32).PaddingY(5).Children(func() {
				color := t.TextMuted
				switch {
				case step.State == "completed":
					icon(c, checkCircle, 16, t.Success)
				case step.State == "skipped":
					icon(c, arrow, 16, t.TextMuted)
				case step.State == "in_progress" && m.Running:
					color = t.Text
					ui.Spinner(c).Size(16, 16).TextColor(t.Accent).Label(i18n.T("common_in_progress"))
				default:
					ui.Box(c).Size(13, 13).Radius(7).MarginX(1.5).Border(1, t.TextMuted)
				}
				ui.Text(c, step.Description).FontSize(14).TextColor(color).Grow(1).Basis(0)
			})
		}
	})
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

// Keep settled summaries compact, but never put a spinner in front of a
// completed tool just because an adjacent tool is running.
func (th *thread) activityRow(c *ui.Context, m inbox.Message) bool {
	c = c.Key("work:" + m.ID)
	working := m.Turn != th.stopped && slices.ContainsFunc(m.Activity, func(a inbox.Activity) bool {
		return a.Count > 0 && a.Running
	}) && (m.Running || th.active() == m.Turn)
	m.Running = working
	if !working || len(m.Activity) == 1 {
		toolRow(c, m)
	} else {
		for i, a := range m.Activity {
			if a.Count > 0 {
				toolRow(c.Key(i), inbox.Message{Running: true, Activity: m.Activity[i : i+1]})
			}
		}
	}
	return working
}

func toolRow(c *ui.Context, m inbox.Message) {
	t := c.Theme()
	title, working, failed := toolActivity(m)
	// Anchor the indicator to the first line and give every line the
	// full text column, including on narrow screens.
	ui.Row(c).FillWidth().AlignItems(ui.Start).Gap(7).Padding(7, 3).Children(func() {
		ui.Box(c).Size(16, 20).Shrink(0).Center().Children(func() {
			switch {
			case working:
				ui.Spinner(c).Size(15, 15).TextColor(t.Accent).Label(i18n.T("common_in_progress"))
			case failed:
				icon(c, infoIcon, 16, t.Warning)
			case len(m.Activity) == 1 && m.Activity[0].Kind == "load_skill":
				icon(c, bookIcon, 16, t.TextMuted)
			default:
				icon(c, checkCircle, 16, t.TextMuted)
			}
		})
		ui.Text(c, title).FontSize(14).LineHeight(1.4).TextColor(t.TextMuted).
			MinWidth(0).Grow(1).Basis(0).MaxLines(2).Ellipsis("…")
	})
}
