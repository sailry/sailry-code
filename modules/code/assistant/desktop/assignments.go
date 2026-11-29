package desktop

import (
	"bytes"
	"cmp"
	"strings"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// Discussion ownership comes from the saved association or a ready legacy
// binding, not a configured roster. Archiving does not change that ownership.
func discussionOrigins(node protocol.NodeID, sessions []view.Session, bindings []service.Binding) map[protocol.SessionID]service.Scope {
	if node == (protocol.NodeID{}) {
		return nil
	}
	type legacyKey struct {
		project protocol.ProjectID
		session protocol.SessionID
	}
	legacy := make(map[legacyKey]string, len(bindings))
	for _, b := range bindings {
		if b.Node != node || !b.Ready || b.Pending != nil || !validAssignmentRecipient(b.Target) || service.IsGroupKey(b.Target) {
			continue
		}
		key := legacyKey{b.Project, b.Session}
		if target, exists := legacy[key]; exists && target != b.Target {
			legacy[key] = "" // Conflicting legacy bindings do not establish an owner.
		} else {
			legacy[key] = b.Target
		}
	}

	origins := make(map[protocol.SessionID]service.Scope)
	for _, s := range sessions {
		if s.ID == (protocol.SessionID{}) || s.Delegation != nil || s.ProjectTask != nil {
			continue
		}
		scope := sessionScope(node, s, associatedRecipient(s))
		if scope.Target == "" && s.Association != nil && s.Project == nil {
			if pid, isLead := s.Association.ProjectLeadID(); isLead {
				scope.Target = "project:" + pid.String()
			}
		}
		if s.Association == nil {
			scope.Target = legacy[legacyKey{scope.Project, s.ID}]
		}
		if validAssignmentRecipient(scope.Target) || isProjectLeadOrigin(scope.Target) {
			origins[s.ID] = scope
		}
	}
	return origins
}

// discussionChild resolves an internal run for display only. A role can be
// responsible for a child without acquiring a separate assigned work item.
func discussionChild(child view.Session, origins map[protocol.SessionID]service.Scope) (service.Scope, string, bool) {
	if child.ID == (protocol.SessionID{}) || child.Delegation == nil || *child.Delegation == nil {
		return service.Scope{}, "", false
	}
	d := *child.Delegation
	parent, ok := origins[d.Session]
	if !ok || d.Session == child.ID || !inProject(child, parent.Project) {
		return service.Scope{}, "", false
	}
	assignee := parent.Target
	if d.Role != nil {
		if *d.Role == (view.ConversationDraft{}).Role {
			return service.Scope{}, "", false
		}
		assignee = "role:" + d.Role.String()
	}
	return parent, assignee, true
}

// assignedWork admits only independent project sessions that Node has linked
// to a dispatching discussion. A delegation is never that link.
func assignedWork(node protocol.NodeID, sessions []view.Session, origins map[protocol.SessionID]service.Scope) map[protocol.SessionID]service.Assignment {
	if node == (protocol.NodeID{}) {
		return nil
	}
	work := make(map[protocol.SessionID]service.Assignment)
	for _, session := range sessions {
		if assignment, ok := projectWorkAssignment(session); ok {
			if origin, found := origins[assignment.Session]; found && origin.Node == node {
				assignment.Node, assignment.Target = origin.Node, origin.Target
				work[assignment.Child] = assignment
			}
		}
	}
	return work
}

func compareAssignments(a, b service.Assignment) int {
	return cmp.Or(cmp.Compare(a.CreatedAt, b.CreatedAt), bytes.Compare(a.Child[:], b.Child[:]))
}

func projectWorkAssignment(s view.Session) (service.Assignment, bool) {
	task := s.ProjectTask
	if task == nil || s.Delegation != nil || s.Project == nil || *s.Project == (protocol.ProjectID{}) ||
		s.ID == (protocol.SessionID{}) || task.Source == (protocol.SessionID{}) || task.Source == s.ID ||
		task.SourceTurn == [16]byte{} || task.Turn == [16]byte{} || task.SourceTurn == task.Turn {
		return service.Assignment{}, false
	}
	// The title is presentation only. Neither it nor the work session's
	// association identifies the dispatch or its recipient.
	return service.Assignment{Project: *s.Project, Session: task.Source, Child: s.ID, Title: strings.TrimSpace(s.Activity.Title)}, true
}

func validAssignmentRecipient(key string) bool {
	if key == sailry || service.IsGroupKey(key) {
		return true
	}
	group, id, _ := strings.Cut(key, ":")
	var draft view.ConversationDraft
	switch group {
	case "role":
		return draft.Role.UnmarshalText([]byte(id)) == nil && draft.Role != (view.ConversationDraft{}).Role && draft.Role.String() == id
	case "team":
		return draft.Team.UnmarshalText([]byte(id)) == nil && draft.Team != (view.ConversationDraft{}).Team && draft.Team.String() == id
	}
	return false
}

func isProjectLeadOrigin(key string) bool {
	id, ok := strings.CutPrefix(key, "project:")
	if !ok {
		return false
	}
	parsed, err := protocol.ParseProjectID(id)
	return err == nil && parsed != (protocol.ProjectID{}) && parsed.String() == id
}

func projectLeadPersonKey(s *view.Session) string {
	if s == nil {
		return sailry
	}
	if s.Roles.Team != nil {
		return "team:" + s.Roles.Team.ID.String()
	}
	if len(s.Roles.Profiles) == 1 {
		return "role:" + s.Roles.Profiles[0].ID.String()
	}
	return sailry
}
