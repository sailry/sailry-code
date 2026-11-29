package desktop

import (
	"strings"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type cardMeta struct {
	Message   string
	UpdatedAt int64 // Latest stored card update or source run activity, in Unix milliseconds.
	People    []recipientRow
	WorkState cardWorkState
}

func (p *workbench) cardParent(item service.Item) *view.Session {
	s := p.data.cardSessions[item.Session]
	if item.Node == p.services.Node && item.Session != (protocol.SessionID{}) && s != nil && s.Delegation == nil {
		if work := p.data.cardSessions[item.Assignment]; work != nil && work.ProjectTask != nil {
			if assignment, ok := p.data.assignments[item.Assignment]; ok && matchesProjectWorkCard(item, assignment) {
				return s
			}
		} else if inProject(*s, item.Project) {
			return s
		}
	}
	return nil
}

func (p *workbench) cardSource(item service.Item) *view.Session {
	s := p.data.cardSessions[cardSourceID(item)]
	if item.Node != p.services.Node || s == nil || !matchesCardSource(item, *s) {
		return nil
	}
	if s.ProjectTask != nil && s.ProjectTask.Task == nil {
		if assignment, ok := p.data.assignments[s.ID]; !ok || !matchesProjectWorkCard(item, assignment) {
			return nil
		}
	}
	return s
}

func cardSourceID(item service.Item) protocol.SessionID {
	if item.Assignment != (protocol.SessionID{}) {
		return item.Assignment
	}
	return item.Session
}

func matchesProjectWorkCard(item service.Item, assignment service.Assignment) bool {
	return item.Assignment != (protocol.SessionID{}) && item.Assignment == assignment.Child &&
		item.Project == assignment.Project && item.Session == assignment.Session
}

// Legacy delegated cards keep the exact child they were saved with. Independent
// project work instead requires the Node's explicit dispatch origin.
func matchesCardSource(item service.Item, s view.Session) bool {
	if s.ProjectTask != nil && s.ProjectTask.Task != nil {
		return item.WorkID != (protocol.RequestID{}) && *s.ProjectTask.Task == item.WorkID && s.ID == item.Assignment && inProject(s, item.Project) && s.Delegation == nil && s.ProjectTask.Source == item.Session
	}
	if item.Session == (protocol.SessionID{}) || s.ID != cardSourceID(item) || !inProject(s, item.Project) {
		return false
	}
	if s.ProjectTask != nil {
		assignment, ok := projectWorkAssignment(s)
		return ok && matchesProjectWorkCard(item, assignment)
	}
	if item.Assignment == (protocol.SessionID{}) {
		return s.Delegation == nil
	}
	return item.Assignment != item.Session && s.Delegation != nil && *s.Delegation != nil && (*s.Delegation).Session == item.Session
}

func (p *workbench) cardMetadata(item service.Item) cardMeta {
	meta := cardMeta{UpdatedAt: item.UpdatedAt}
	if item.Node != p.services.Node {
		return cardMeta{}
	}
	parent, source := p.cardParent(item), p.cardSource(item)
	if cardSourceID(item) != (protocol.SessionID{}) {
		meta.WorkState = projectCardWorkState(source, p.data.connected)
	}
	if source != nil {
		if key, ok := p.data.previews[source.ID]; ok && p.previewVersions[source.ID] == key {
			if text := p.previews[source.ID]; text != "" && text != strings.Join(strings.Fields(item.Title), " ") {
				meta.Message = text
			}
		}
		if run := source.Activity.Run; run != nil {
			if run.StartedMs != nil {
				meta.UpdatedAt = max(meta.UpdatedAt, *run.StartedMs)
			}
			if run.FinishedMs != nil {
				meta.UpdatedAt = max(meta.UpdatedAt, *run.FinishedMs)
			}
		}
	}
	add := func(key string) {
		if key == "" || len(meta.People) != 0 && meta.People[0].Key == key {
			return
		}
		if row, ok := p.data.cardPerson(key, source, parent); ok {
			meta.People = append(meta.People, row)
		}
	}
	if assignment, ok := p.data.assignments[item.Assignment]; ok && matchesProjectWorkCard(item, assignment) {
		if isProjectLeadOrigin(assignment.Target) {
			add(projectLeadPersonKey(parent))
		} else {
			add(assignment.Target)
		}
	} else {
		if parent != nil {
			add(p.cardRecipient(*parent))
		}
		if source != nil && source.Delegation != nil {
			if role := (*source.Delegation).Role; role != nil {
				add("role:" + role.String())
			}
		}
	}
	if source == nil || len(meta.People) == 0 {
		// The stored assignee survives removal of the origin or its configuration.
		add(item.Target)
	}
	return meta
}

func (p *workbench) cardRecipient(s view.Session) string {
	if s.Association != nil {
		return associatedRecipient(s)
	}
	for _, b := range p.bindings {
		if b.Node == p.services.Node && b.Session == s.ID && b.Ready && b.Pending == nil && inProject(s, b.Project) {
			return b.Target
		}
	}
	if team := s.Roles.Team; team != nil {
		return "team:" + team.ID.String()
	}
	if len(s.Roles.Profiles) == 1 {
		return "role:" + s.Roles.Profiles[0].ID.String()
	}
	return ""
}

func (c catalog) cardPerson(key string, sessions ...*view.Session) (recipientRow, bool) {
	if r, ok := c.recipient(key); ok {
		return r.recipientRow, true
	}
	if !validAssignmentRecipient(key) || key == sailry {
		return recipientRow{}, false
	}
	group, id, _ := strings.Cut(key, ":")
	row := recipientRow{Key: key, ID: id, Group: group, Name: id}
	// Only resolve an already identified participant from the frozen profiles.
	// Other available roles never establish participation.
	if group == "role" {
		for _, s := range sessions {
			if s == nil {
				continue
			}
			for _, profile := range s.Roles.Profiles {
				if profile.ID.String() == id {
					row.Name = profile.Name
					if profile.Appearance != nil {
						row.Icon = profile.Appearance.Icon
					}
					return row, true
				}
			}
		}
	}
	return row, true
}
