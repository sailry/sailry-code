package assistant

import (
	"cmp"
	"slices"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// LeadReportBlock names the fenced Markdown block a lead's combined report
// is posted in; clients draw it as one card per project.
const LeadReportBlock = "report"

// LeadReport combines the briefs a lead's projects filed into one post in
// the lead's own chat, daily-report style.
type LeadReport struct {
	At       int64               `json:"at"`
	Projects []LeadReportProject `json:"projects"`
}

// LeadReportProject is one project's brief within a LeadReport.
type LeadReportProject struct {
	Project protocol.ProjectID `json:"project"`
	Name    string             `json:"name,omitempty"`
	Health  Health             `json:"health,omitempty"`
	Summary string             `json:"summary"`
	Done    []string           `json:"done,omitempty"`
	Doing   []string           `json:"doing,omitempty"`
	Risks   []string           `json:"risks,omitempty"`
	Next    []string           `json:"next,omitempty"`
	Items   []uint64           `json:"items,omitempty"`
}

// PendingLeadReport returns, oldest first, the newest brief each of lead's
// brief-enabled projects filed since lead's last combined report, leaving out
// briefs skip rejects, and the highest brief ID it looked at.
func (s *Store) PendingLeadReport(lead string, skip func(Report) bool) ([]Report, uint64, error) {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return nil, 0, err
	}
	projects := map[protocol.ProjectID]bool{}
	for _, c := range data.Charters {
		if c.Lead == lead && c.Brief.Enabled {
			projects[c.Project] = true
		}
	}
	cursor := data.LeadReports[lead]
	maxID := cursor
	latest := map[protocol.ProjectID]Report{}
	for _, r := range data.Reports {
		if r.Kind != ReportKindBrief || r.ID <= cursor || !projects[r.Project] {
			continue
		}
		maxID = max(maxID, r.ID)
		if (skip == nil || !skip(r)) && r.ID > latest[r.Project].ID {
			latest[r.Project] = cloneReport(r)
		}
	}
	out := make([]Report, 0, len(latest))
	for _, r := range latest {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b Report) int { return cmp.Compare(a.ID, b.ID) })
	return out, maxID, nil
}

// AdvanceLeadReport records that lead's combined reports cover briefs up to id.
func (s *Store) AdvanceLeadReport(lead string, id uint64) error {
	s.lock()
	defer s.unlock()
	data, err := s.load()
	if err != nil {
		return err
	}
	if id <= data.LeadReports[lead] {
		return nil
	}
	if data.LeadReports == nil {
		data.LeadReports = map[string]uint64{}
	}
	data.LeadReports[lead] = id
	return s.save(data)
}
