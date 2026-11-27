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

type activityEntry struct {
	activityRow
	node    protocol.NodeID
	session protocol.SessionID
	order   uint64
}

type previewKey struct {
	turn, status string
	waiting      bool
	attention    uint64
}

type catalog struct {
	connected      bool
	activityOnline bool
	assignments    []service.Assignment
	recipients     []recipient
	projects       []projectEntry
	sessions       map[protocol.SessionID]view.Session
	cardSessions   map[protocol.SessionID]*view.Session
	associated     map[service.Scope]protocol.SessionID
	previews       map[protocol.SessionID]previewKey
	activities     []activityEntry
}

func readCatalog(services view.Services, conversationProject protocol.ProjectID, bindings []service.Binding) catalog {
	out := catalog{
		recipients: []recipient{{recipientRow: recipientRow{Key: sailry, Name: "Sailry Group Chat", nameKey: sailryGroupChatNameKey}}},
		projects:   []projectEntry{{}}, sessions: make(map[protocol.SessionID]view.Session),
		previews: make(map[protocol.SessionID]previewKey), associated: make(map[service.Scope]protocol.SessionID),
	}
	out.connected = services.Connected != nil && services.Connected()
	if services.Snapshot == nil {
		return out
	}
	local, ok := services.Snapshot(services.Node)
	if ok && local != nil {
		out.activityOnline = out.connected
		if out.connected {
			out.assignments = assignedWork(services.Node, local.Sessions, bindings)
		}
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
			if session.Archived || session.Delegation != nil {
				continue
			}
			out.sessions[session.ID] = *session
			if target := associatedRecipient(*session); target != "" {
				scope := sessionScope(services.Node, *session, target)
				// A project-bound Sailry session is history, not a recipient default.
				if row, found := out.recipient(target); found && !legacyBotScope(scope) && configured(*session, row) {
					if previous, exists := out.associated[scope]; !exists || preferConversation(*session, out.sessions[previous]) {
						out.associated[scope] = session.ID
					}
				}
			}
			if out.connected {
				person, _ := out.sourceRecipient(services.Node, *session, bindings)
				global := person.Key == sailry && inProject(*session, protocol.ProjectID{})
				out.addActivity(services.Node, *session, local.Projects, global || inProject(*session, conversationProject), person.Name, person)
			}
		}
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
			for _, session := range snap.Sessions {
				// A remote Node is named by its label; it has no recipient avatar.
				out.addActivity(node.ID, session, snap.Projects, false, source, recipientRow{})
			}
		}
	}
	slices.SortStableFunc(out.recipients[1:], func(a, b recipient) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group)*-1, cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	})
	slices.SortStableFunc(out.activities, func(a, b activityEntry) int {
		if a.Waiting != b.Waiting {
			if a.Waiting {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.order, a.order)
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

func (c *catalog) addActivity(node protocol.NodeID, session view.Session, projects []protocol.Project, follow bool, source string, person recipientRow) {
	state := session.Activity
	waiting := state.Waiting != nil
	active := state.Run != nil && runningStatus(string(state.Run.Status))
	if session.Archived || session.Delegation != nil || !waiting && (!follow || !active && state.Queued == 0 && state.Background == 0) {
		return
	}
	detail := ""
	if session.Project != nil {
		if i := slices.IndexFunc(projects, func(project protocol.Project) bool { return project.ID == *session.Project }); i >= 0 {
			detail = projects[i].Name
		}
	}
	kind := "background"
	switch {
	case waiting:
		kind = string(*state.Waiting)
	case active && state.Run.Status != "queued":
		kind = "running"
	case state.Queued > 0 || active:
		kind = "queued"
	}
	c.activities = append(c.activities, activityEntry{activityRow{Key: node.String() + "/" + session.ID.String(), Title: state.Title, Detail: detail, Source: source, Person: person, Kind: kind, Waiting: waiting}, node, session.ID, session.CreationOrder})
}

// sourceRecipient resolves a conversation's recipient by its association,
// binding or team key.
func (c *catalog) sourceRecipient(node protocol.NodeID, session view.Session, bindings []service.Binding) (recipientRow, bool) {
	key := associatedRecipient(session)
	if session.Association == nil {
		for _, binding := range bindings {
			if binding.Ready && binding.Pending == nil && binding.Node == node && binding.Session == session.ID && inProject(session, binding.Project) {
				key = binding.Target
				break
			}
		}
	}
	if r, ok := c.recipient(key); ok {
		return r.recipientRow.forSession(&session), true
	}
	if team := session.Roles.Team; team != nil {
		if r, ok := c.recipient("team:" + team.ID.String()); ok {
			return r.recipientRow, true
		}
	}
	return recipientRow{}, false
}

func runningStatus(status string) bool {
	return status == "running" || status == "stopping" || status == "queued"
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
