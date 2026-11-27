package desktop

import (
	"cmp"
	"slices"

	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const sailry = "sailry"

type recipient struct {
	recipientRow
	draft view.ConversationDraft
}

type projectEntry struct {
	projectRow
	id protocol.ProjectID
}

type previewKey struct {
	turn, status string
	waiting      bool
	attention    uint64
}

type catalog struct {
	connected       bool
	workCursor      uint64
	activityOnline  bool
	assignments     map[protocol.SessionID]service.Assignment
	recipients      []recipient
	groups          map[string]service.Group
	projects        []projectEntry
	sessions        map[protocol.SessionID]view.Session
	cardSessions    map[protocol.SessionID]*view.Session
	associated      map[service.Scope]protocol.SessionID
	previews        map[protocol.SessionID]previewKey
	origins         map[protocol.SessionID]service.Scope
	remoteAttention []activityEntry
}

func readCatalog(services view.Services, bindings []service.Binding, groups ...service.Group) catalog {
	out := catalog{
		recipients: []recipient{{recipientRow: recipientRow{Key: sailry, Name: "Sailry Group Chat", nameKey: sailryGroupChatNameKey}}},
		projects:   []projectEntry{{}}, sessions: make(map[protocol.SessionID]view.Session),
		previews: make(map[protocol.SessionID]previewKey), associated: make(map[service.Scope]protocol.SessionID),
	}
	out.groups = make(map[string]service.Group, len(groups))
	for _, group := range groups {
		key := group.Key()
		out.groups[key] = group
		out.recipients = append(out.recipients, recipient{recipientRow: recipientRow{
			Key: key, ID: string(group.ID), Group: groupRecipientKind, Name: group.Name,
		}})
	}
	firstLiveRecipient := len(out.recipients)
	out.connected = services.Connected != nil && services.Connected()
	if services.Snapshot == nil {
		return out
	}
	local, ok := services.Snapshot(services.Node)
	if ok && local != nil {
		out.workCursor = local.ProjectTaskWorkCursor
		out.activityOnline = out.connected
		out.origins = discussionOrigins(services.Node, local.Sessions, bindings)
		for _, team := range local.Teams {
			row := recipientRow{Key: "team:" + team.ID.String(), ID: team.ID.String(), Group: "team", Name: team.Name}
			if team.Appearance != nil {
				row.Icon = team.Appearance.Icon
			}
			out.recipients = append(out.recipients, recipient{row, view.ConversationDraft{Team: team.ID}})
		}
		for _, role := range local.Roles {
			row := recipientRow{Key: "role:" + role.ID.String(), ID: role.ID.String(), Group: "role", Name: role.Name}
			if role.Appearance != nil {
				row.Icon = role.Appearance.Icon
			}
			out.recipients = append(out.recipients, recipient{row, view.ConversationDraft{Role: role.ID}})
		}
		for _, project := range local.Projects {
			out.projects = append(out.projects, projectEntry{projectRow{Key: project.ID.String(), Name: project.Name}, project.ID})
		}
		out.cardSessions = make(map[protocol.SessionID]*view.Session, len(local.Sessions))
		for i := range local.Sessions {
			session := &local.Sessions[i]
			out.cardSessions[session.ID] = session
			if run := session.Activity.Run; run != nil {
				out.previews[session.ID] = previewKey{run.Turn.String(), string(run.Status), session.Activity.Waiting != nil, session.Activity.Attention.Revision}
			}
			target := associatedRecipient(*session)
			scope := sessionScope(services.Node, *session, target)
			if session.Archived || session.Delegation != nil {
				continue
			}
			out.sessions[session.ID] = *session
			if target != "" {
				// Project-bound sessions appear only as explicit history, never as defaults.
				if row, found := out.recipient(target); found && scope.Project == (protocol.ProjectID{}) && configured(*session, row) {
					if previous, exists := out.associated[scope]; !exists || preferConversation(*session, out.sessions[previous]) {
						out.associated[scope] = session.ID
					}
				}
			}
		}
		out.assignments = assignedWork(services.Node, local.Sessions, out.origins)
	}
	if services.Nodes != nil {
		for _, node := range services.Nodes() {
			if node.Local || node.ID == services.Node || !node.Connected {
				continue
			}
			snap, ok := services.Snapshot(node.ID)
			if !ok || snap == nil {
				continue
			}
			out.activityOnline = true
			source := node.Label
			if services.NodeLabel != nil {
				source = services.NodeLabel(node.ID)
			}
			out.remoteAttention = append(out.remoteAttention, remoteAttention(node.ID, source, snap.Projects, snap.Sessions)...)
		}
	}
	slices.SortStableFunc(out.recipients[firstLiveRecipient:], func(a, b recipient) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group)*-1, cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// Prefer an existing group chat without removing ordinary Bot history.
func preferConversation(candidate, current view.Session) bool {
	if nextGroup, currentGroup := isSailryGroupChat(candidate), isSailryGroupChat(current); nextGroup != currentGroup {
		return nextGroup
	}
	return candidate.CreationOrder > current.CreationOrder
}

func (r recipientRow) forSession(session *view.Session) recipientRow {
	if r.Key == sailry && (session == nil || !isSailryGroupChat(*session)) {
		r.Name, r.nameKey = "Sailry Bot", sailryBotNameKey
	}
	return r
}

func (c catalog) recipient(key string) (recipient, bool) {
	for _, r := range c.recipients {
		if r.Key == key {
			return r, true
		}
	}
	return recipient{}, false
}

func inProject(session view.Session, project protocol.ProjectID) bool {
	if session.Project == nil {
		return project == (protocol.ProjectID{})
	}
	return *session.Project == project
}
