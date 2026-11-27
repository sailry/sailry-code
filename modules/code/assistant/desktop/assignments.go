package desktop

import (
	"bytes"
	"cmp"
	"slices"
	"strings"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// An admitted child retains its origin after either conversation is archived.
func assignedWork(node protocol.NodeID, sessions []view.Session, bindings []service.Binding) []service.Assignment {
	if node == (protocol.NodeID{}) {
		return nil
	}
	type legacyKey struct {
		project protocol.ProjectID
		session protocol.SessionID
	}
	legacy := make(map[legacyKey]string, len(bindings))
	for _, b := range bindings {
		if b.Node == node && b.Ready && b.Pending == nil {
			legacy[legacyKey{b.Project, b.Session}] = b.Target
		}
	}

	parents := make(map[protocol.SessionID]service.Scope)
	var children []*view.Session
	for i := range sessions {
		s := &sessions[i]
		if s.ID == (protocol.SessionID{}) {
			continue
		}
		if s.Delegation != nil {
			if *s.Delegation != nil && strings.TrimSpace(s.Activity.Title) != "" {
				children = append(children, s)
			}
			continue
		}
		// The global group chat has no project to validate against. Its
		// addressed child runs are discussion, not board assignments.
		if isSailryGroupChat(*s) {
			continue
		}
		scope := sessionScope(node, *s, associatedRecipient(*s))
		if s.Association == nil {
			scope.Target = legacy[legacyKey{scope.Project, s.ID}]
		}
		if validAssignmentRecipient(scope.Target) {
			parents[s.ID] = scope
		}
	}
	slices.SortFunc(children, func(a, b *view.Session) int {
		return cmp.Or(cmp.Compare(a.CreationOrder, b.CreationOrder), bytes.Compare(a.ID[:], b.ID[:]))
	})
	var assignments []service.Assignment
	for _, child := range children {
		d := *child.Delegation
		parent, ok := parents[d.Session]
		if !ok || !inProject(*child, parent.Project) {
			continue
		}
		target := parent.Target
		if d.Role != nil {
			if *d.Role == (view.ConversationDraft{}).Role {
				continue
			}
			target = "role:" + d.Role.String()
		}
		// The origin identifies the parent turn and tool entry, but carries no
		// timestamp. The child's activity run can be a later turn. Leave the
		// persisted dispatch time unknown until Node supplies that timestamp.
		assignments = append(assignments, service.Assignment{
			Node: node, Project: parent.Project, Session: d.Session, Child: child.ID,
			Title: strings.TrimSpace(child.Activity.Title), Target: target,
		})
	}
	return assignments
}

func validAssignmentRecipient(key string) bool {
	if key == sailry {
		return true
	}
	group, id, _ := strings.Cut(key, ":")
	var draft view.ConversationDraft
	switch group {
	case "role":
		return draft.Role.UnmarshalText([]byte(id)) == nil && draft.Role.String() == id
	case "team":
		return draft.Team.UnmarshalText([]byte(id)) == nil && draft.Team.String() == id
	}
	return false
}
