package desktop

import (
	"slices"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// The inbox includes sources, issues and reports from projects on this host.
func (p *workbench) projectGlobalLists(s *screen) {
	keep := func(id protocol.ProjectID) bool {
		_, ok := p.projectByKey(id.String())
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

// Open issues contribute to the inbox badge.
func (p *workbench) openIssueCount() int {
	n := 0
	for _, it := range p.triage {
		if _, ok := p.projectByKey(it.Project.String()); ok && it.Status == service.TriageOpen {
			n++
		}
	}
	return n
}
