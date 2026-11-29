package desktop

import (
	"cmp"
	"slices"
	"strings"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type activityGroup uint8

const (
	activityWaiting activityGroup = iota
	activityRunning
	activityResults
	activityFollowUp
	activityOther
)

type activityTarget struct {
	node             protocol.NodeID
	project          protocol.ProjectID
	session, parent  protocol.SessionID
	dispatch         protocol.SessionID
	sourceTurn, turn [16]byte
}

func (t activityTarget) matches(s view.Session) bool {
	if s.ID != t.session || !inProject(s, t.project) {
		return false
	}
	if t.dispatch != (protocol.SessionID{}) {
		work, ok := projectWorkAssignment(s)
		return ok && work.Session == t.dispatch && s.ProjectTask.SourceTurn == t.sourceTurn && s.ProjectTask.Turn == t.turn
	}
	if t.parent != (protocol.SessionID{}) {
		return s.Delegation != nil && *s.Delegation != nil && (*s.Delegation).Session == t.parent
	}
	return s.Delegation == nil && s.ProjectTask == nil
}

type activityEntry struct {
	Key, Title, Detail, Kind, Project, Source string
	Person                                    recipientRow
	ItemID                                    uint64
	Stage                                     service.Status
	CanOpen, Selected, Other                  bool
	ContextKey                                string
	target                                    activityTarget
	order                                     uint64
}

func (a activityEntry) group() activityGroup {
	if a.Other {
		return activityOther
	}
	switch a.Kind {
	case "approval", "input":
		return activityWaiting
	case "completed", "failed", "cancelled", "interrupted":
		return activityResults
	case "follow-up":
		return activityFollowUp
	default:
		return activityRunning
	}
}

func activityKind(s view.Session, retainResult bool) string {
	state := s.Activity
	run := state.Run
	// A fork can carry another conversation's run and its pending approval.
	// Neither can establish the state of the linked execution.
	inherited := run != nil && (run.Origin != nil && *run.Origin != s.ID || run.Session != (protocol.SessionID{}) && run.Session != s.ID)
	if !s.Archived {
		if !inherited && state.Waiting != nil {
			switch kind := string(*state.Waiting); kind {
			case "approval", "input":
				return kind
			}
		}
		if run != nil && !inherited {
			switch run.Status {
			case protocol.ConversationStatusRunning, protocol.ConversationStatusStopping:
				return string(run.Status)
			}
		}
		if state.Queued != 0 || run != nil && !inherited && run.Status == protocol.ConversationStatusQueued {
			return "queued"
		}
		if state.Background != 0 {
			return "background"
		}
	}
	if retainResult && run != nil && !inherited {
		switch run.Status {
		case "completed", "failed", "cancelled", "interrupted":
			return string(run.Status)
		}
	}
	return ""
}

func newActivity(node protocol.NodeID, s view.Session, kind, project string) activityEntry {
	return activityEntry{
		Key: node.String() + "/" + s.ID.String(), Title: strings.TrimSpace(s.Activity.Title), Kind: kind,
		Project: project, CanOpen: !s.Archived, order: s.CreationOrder,
		target: activityTarget{node: node, project: sessionScope(node, s, "").Project, session: s.ID},
	}
}

func itemActivityKey(id uint64) string { return "item/" + itemNumber(id) }

func (a *activityEntry) addItem(item service.Item) {
	a.ItemID = item.ID
	if a.Title != item.Title {
		a.Title, a.Detail = item.Title, a.Title
	}
}

func (p *workbench) activityTarget() string {
	if p.view == viewProject && p.selectedProject != (protocol.ProjectID{}) {
		return "project:" + p.selectedProject.String()
	}
	return p.selected
}

// Activities span a recipient's admitted discussions, not the current draft or
// history selection. Internal runs are shown only under the originating
// discussion's owner, even when an individual role was asked to execute.
func (p *workbench) projectActivities(current protocol.SessionID) []activityEntry {
	var rows []activityEntry
	target := p.activityTarget()
	if target == sailry {
		rows = append(rows, p.data.remoteAttention...)
	}
	if p.data.connected {
		executionCards := make(map[protocol.SessionID]service.Item)
		linked := make(map[protocol.SessionID][]service.Item)
		for _, item := range p.items {
			source := p.cardSource(item)
			if source == nil {
				continue
			}
			if item.Assignment != (protocol.SessionID{}) {
				executionCards[source.ID] = item
				continue
			}
			owner, owned := p.data.origins[source.ID]
			if !owned && source.Association == nil && validAssignmentRecipient(item.Target) {
				owner.Target = item.Target // The task's explicit recipient, not ownership of the discussion.
			}
			if item.Status != service.Done && owner.Target == target {
				linked[source.ID] = append(linked[source.ID], item)
			}
		}
		for id, session := range p.data.cardSessions {
			if id == (protocol.SessionID{}) {
				continue
			}
			if session.ProjectTask != nil {
				if assignment, ok := p.data.assignments[id]; ok {
					if row, visible := p.projectWorkActivity(*session, assignment, executionCards[id]); visible {
						rows = append(rows, row)
					}
				}
				continue
			}
			if session.Delegation != nil {
				if row, ok := p.discussionActivity(*session, executionCards[id]); ok {
					rows = append(rows, row)
				}
				continue
			}
			items := linked[id]
			origin, owned := p.data.origins[id]
			if origin.Target != target && len(items) == 0 {
				// Preserve workspace attention on the Sailry landing view without
				// attributing unowned conversations to a Bot, team, or role.
				if !owned && target == sailry {
					kind := activityKind(*session, false)
					if kind != "" && (kind == "input" || kind == "approval" || inProject(*session, protocol.ProjectID{})) {
						row := newActivity(p.services.Node, *session, kind, p.data.activityProject(session.Project))
						row.Other = true
						rows = append(rows, row)
					}
				}
				continue
			}
			// A top-level conversation's latest turn is not evidence that a
			// manually linked work item produced a result.
			kind := activityKind(*session, false)
			if kind == "" && len(items) == 0 {
				continue
			}
			row := newActivity(p.services.Node, *session, kind, p.data.activityProject(session.Project))
			personKey := target
			if isProjectLeadOrigin(personKey) {
				personKey = projectLeadPersonKey(session)
			}
			row.Person, _ = p.data.cardPerson(personKey, session)
			row.Selected = current == id
			if kind != "" {
				// Keep the conversation-level activity singular, even with
				// several linked work items.
				if len(items) == 1 {
					row.addItem(items[0])
					row.Key = itemActivityKey(items[0].ID)
					items = nil
				}
				rows = append(rows, row)
			}
			for _, item := range items {
				followUp := row
				followUp.Key, followUp.Kind, followUp.Stage = itemActivityKey(item.ID), "follow-up", item.Status
				followUp.addItem(item)
				rows = append(rows, followUp)
			}
		}
	}
	slices.SortFunc(rows, func(a, b activityEntry) int {
		return cmp.Or(cmp.Compare(a.group(), b.group()), cmp.Compare(b.order, a.order), cmp.Compare(a.Key, b.Key))
	})
	return rows
}

func (p *workbench) discussionActivity(child view.Session, item service.Item) (activityEntry, bool) {
	origin, responsible, ok := discussionChild(child, p.data.origins)
	if !ok || origin.Target != p.activityTarget() {
		return activityEntry{}, false
	}
	kind := activityKind(child, true)
	if kind == "" {
		if item.ID == 0 || item.Status == service.Done {
			return activityEntry{}, false
		}
		kind = "follow-up"
	}
	row := newActivity(origin.Node, child, kind, p.data.activityProject(child.Project))
	row.ContextKey = "assistant_activity_discussion_run"
	row.target.parent = (*child.Delegation).Session
	parent := p.data.cardSessions[row.target.parent]
	personKey := responsible
	if isProjectLeadOrigin(personKey) {
		personKey = projectLeadPersonKey(parent)
	}
	row.Person, _ = p.data.cardPerson(personKey, &child, parent)
	if item.ID != 0 {
		row.addItem(item)
		row.Stage = item.Status
	}
	return row, true
}

func (p *workbench) projectWorkActivity(work view.Session, assignment service.Assignment, item service.Item) (activityEntry, bool) {
	if assignment.Node != p.services.Node || assignment.Target != p.activityTarget() {
		return activityEntry{}, false
	}
	// A later conversation turn can need attention, but it is not the
	// admitted task's result. That result is only known from its own turn.
	run, task := work.Activity.Run, work.ProjectTask
	kind := activityKind(work, run != nil && run.Turn == task.Turn)
	if kind == "" {
		if item.ID == 0 || item.Status == service.Done {
			return activityEntry{}, false
		}
		kind = "follow-up"
	}
	row := newActivity(assignment.Node, work, kind, p.data.activityProject(work.Project))
	row.ContextKey = "assistant_activity_project_work"
	row.target.dispatch, row.target.sourceTurn, row.target.turn = task.Source, task.SourceTurn, task.Turn
	source := p.data.cardSessions[assignment.Session]
	personKey := assignment.Target
	if isProjectLeadOrigin(personKey) {
		personKey = projectLeadPersonKey(source)
	}
	row.Person, _ = p.data.cardPerson(personKey, source)
	if item.ID != 0 {
		row.ItemID, row.Stage = item.ID, item.Status
	}
	return row, true
}

func (c catalog) activityProject(id *protocol.ProjectID) string {
	if id == nil || *id == (protocol.ProjectID{}) {
		return ""
	}
	for _, project := range c.projects {
		if project.id == *id && project.Name != "" {
			return project.Name
		}
	}
	return id.String()
}

func remoteAttention(node protocol.NodeID, label string, snapProjects []protocol.Project, sessions []view.Session) []activityEntry {
	var rows []activityEntry
	for _, s := range sessions {
		if s.Delegation != nil || s.ProjectTask != nil || s.ID == (protocol.SessionID{}) {
			continue
		}
		kind := activityKind(s, false)
		if kind != "approval" && kind != "input" {
			continue
		}
		project := ""
		if s.Project != nil {
			project = s.Project.String()
			if i := slices.IndexFunc(snapProjects, func(p protocol.Project) bool { return p.ID == *s.Project }); i >= 0 && snapProjects[i].Name != "" {
				project = snapProjects[i].Name
			}
		}
		row := newActivity(node, s, kind, project)
		// The native mount is scoped to the current Node. Remote attention is
		// useful here, but cannot be opened as a local assistant conversation.
		row.Source, row.Other, row.CanOpen = label, true, false
		rows = append(rows, row)
	}
	return rows
}
