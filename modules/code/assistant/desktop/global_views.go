package desktop

import (
	"slices"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// projectGlobalLists fills the Issues and Reports views with every
// chartered project's rows, or the header filter's project only.
func (p *workbench) projectGlobalLists(s *screen) {
	var only protocol.ProjectID
	if p.boardFilter != boardAllProjects {
		if entry, ok := p.projectByKey(p.boardFilter); ok {
			only = entry.id
		}
	}
	keep := func(id protocol.ProjectID) bool {
		if only != (protocol.ProjectID{}) {
			return id == only
		}
		_, ok := p.charterFor(id)
		return ok
	}
	for _, src := range p.sources {
		if keep(src.Project) {
			s.ProjectSources = append(s.ProjectSources, src)
		}
	}
	for _, it := range p.triage {
		if keep(it.Project) {
			s.ProjectTriage = append(s.ProjectTriage, it)
			if it.Status == service.TriageOpen {
				s.OpenTriageCount++
			}
		}
	}
	for _, rep := range p.reports {
		if keep(rep.Project) {
			s.ProjectReports = append(s.ProjectReports, rep)
		}
	}
	slices.SortStableFunc(s.ProjectReports, func(a, b service.Report) int {
		switch {
		case a.At != b.At:
			if a.At > b.At {
				return -1
			}
			return 1
		case a.ID > b.ID:
			return -1
		case a.ID < b.ID:
			return 1
		}
		return 0
	})
	s.GlobalList = true
}

// openIssueCount is the open issues of chartered projects, for the nav.
func (p *workbench) openIssueCount() int {
	n := 0
	for _, it := range p.triage {
		if _, ok := p.charterFor(it.Project); ok && it.Status == service.TriageOpen {
			n++
		}
	}
	return n
}

// renderGlobalTitle names the Issues or Reports view in the Shell title.
func renderGlobalTitle(c *ui.Context, s screen) {
	p, m := theme.Of(c), metricsOf(c)
	key := "assistant_issues"
	if s.View == viewReports {
		key = "assistant_reports"
	}
	ui.Text(c.Key("global-title"), i18n.T(c, key)).FontSize(m.title).TextColor(p.Foreground).SingleLine()
}

// renderGlobalHeader is the shared project filter, plus the Issues
// view's own controls.
func renderGlobalHeader(c *ui.Context, s screen, a screenActions) {
	m := metricsOf(c)
	ui.Row(c.Key("global-header")).Shrink(0).Gap(m.item).AlignItems(ui.Center).Children(func() {
		if s.View == viewIssues {
			renderTriageHeader(c, s, a)
		}
		renderProjectPicker(c, s, a)
	})
}
