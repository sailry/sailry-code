package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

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

type teamMeta struct {
	Key          string
	Description  string
	Instructions string
	Members      []protocol.RoleID
	Lead         *protocol.RoleID
	Model        string // the bound model's name; empty follows the default
	MemberModels map[protocol.RoleID]string
}

type roleMeta struct {
	Key          string
	Description  string
	Instructions string
	ReadOnly     bool
	Model        string // the bound model's name; empty follows the default
}

type catalog struct {
	connected      bool
	memoryRevision uint64
	user           protocol.UserID
	workCursor     uint64
	noticeKey      string
	deskApprovals  string
	assignments    map[protocol.SessionID]service.Assignment
	recipients     []recipient
	groups         map[string]service.Group
	bots           map[string]service.Bot
	teamDetails    map[string]teamMeta
	roleDetails    map[string]roleMeta
	projects       []projectEntry
	sessions       map[protocol.SessionID]view.Session
	leadSessions   map[protocol.ProjectID][]view.Session
	cardSessions   map[protocol.SessionID]*view.Session
	associated     map[service.Scope]protocol.SessionID
	origins        map[protocol.SessionID]service.Scope
	contacts       []contactRow
}

func readCatalog(services view.Services, bindings []service.Binding, groups ...service.Group) catalog {
	out := catalog{
		recipients: []recipient{{recipientRow: recipientRow{Key: sailry, Name: "Sailry", nameKey: assistantBotNameKey}}},
		projects:   []projectEntry{{}}, sessions: make(map[protocol.SessionID]view.Session),
		leadSessions: make(map[protocol.ProjectID][]view.Session),
		associated:   make(map[service.Scope]protocol.SessionID),
	}
	out.groups = make(map[string]service.Group, len(groups))
	for _, group := range groups {
		key := group.Key()
		out.groups[key] = group
	}
	firstLiveRecipient := len(out.recipients)
	out.connected = services.Connected != nil && services.Connected()
	if services.Snapshot == nil {
		return out
	}
	local, ok := services.Snapshot(services.Node)
	desktop, roster := services.Node, local
	var nodes []view.NodeInfo
	if services.Nodes != nil {
		nodes = services.Nodes()
		for _, node := range nodes {
			if node.Local && node.ID != services.Node {
				desktop = node.ID
				roster, _ = services.Snapshot(desktop)
				break
			}
		}
	}
	out.teamDetails = make(map[string]teamMeta)
	out.roleDetails = make(map[string]roleMeta)
	if roster != nil {
		out.addRoster(roster.Roles, roster.Teams)
		out.contacts = projectContacts(desktop, out.recipients, roster.Sessions)
	}
	if ok && local != nil {
		out.memoryRevision = local.MemoryRevision
		if local.User != nil {
			out.user = local.User.ID
		}
		out.workCursor = local.ProjectTaskWorkCursor
		out.noticeKey = assistantNoticesFingerprint(local.Notifications)
		out.origins = discussionOrigins(services.Node, local.Sessions, bindings)
		for _, project := range local.Projects {
			row := projectRow{Key: project.ID.String(), Name: project.Name, Appearance: project.Appearance}
			out.projects = append(out.projects, projectEntry{row, project.ID})
		}
		var deskApprovals strings.Builder
		out.cardSessions = make(map[protocol.SessionID]*view.Session, len(local.Sessions))
		for i := range local.Sessions {
			session := &local.Sessions[i]
			out.cardSessions[session.ID] = session
			target := associatedRecipient(*session)
			scope := sessionScope(services.Node, *session, target)
			if session.Delegation != nil {
				continue
			}
			out.sessions[session.ID] = *session
			if !session.Archived && (target == sailry || deskRecipient(*session) != "") && session.Activity.Waiting != nil && string(*session.Activity.Waiting) == "approval" {
				fmt.Fprintf(&deskApprovals, "/%s/%d", session.ID, session.Activity.Attention.Revision)
			}
			if session.Archived {
				continue
			}
			if pid, isLead := session.Association.ProjectLeadID(); isLead && session.Association.Namespace == assistantNamespace && session.Project == nil &&
				session.Config.Resource == nil && session.Config.Assistant == nil {
				out.leadSessions[pid] = append(out.leadSessions[pid], *session)
			}
			if target != "" {
				// Project-bound sessions appear only as explicit history, never as defaults.
				if row, found := out.recipient(target); found && scope.Project == (protocol.ProjectID{}) && configured(*session, row) {
					if previous, exists := out.associated[scope]; !exists || preferConversation(*session, out.sessions[previous]) {
						out.associated[scope] = session.ID
					}
				}
			}
		}
		out.deskApprovals = deskApprovals.String()
		for pid := range out.leadSessions {
			slices.SortStableFunc(out.leadSessions[pid], func(a, b view.Session) int {
				if a.CreationOrder != b.CreationOrder {
					if a.CreationOrder > b.CreationOrder {
						return -1
					}
					return 1
				}
				return cmp.Compare(b.ID.String(), a.ID.String())
			})
		}
		out.assignments = assignedWork(services.Node, local.Sessions, out.origins)
	}
	if len(nodes) > 0 {
		for _, node := range nodes {
			if node.ID == services.Node || node.Local {
				continue
			}
			remote, ok := services.Snapshot(node.ID)
			if !ok || remote == nil {
				continue
			}
			for _, project := range remote.Projects {
				row := projectRow{Key: node.ID.String() + "/" + project.ID.String(), Name: project.Name, Appearance: project.Appearance, ExecutionNode: node.ID, ExecutionName: node.Label}
				out.projects = append(out.projects, projectEntry{row, project.ID})
			}
		}
	}
	slices.SortStableFunc(out.recipients[firstLiveRecipient:], func(a, b recipient) int {
		return cmp.Or(cmp.Compare(a.Group, b.Group)*-1, cmp.Compare(a.Name, b.Name), cmp.Compare(a.Key, b.Key))
	})
	return out
}

func (out *catalog) addRoster(roles []protocol.RoleProfile, teams []protocol.TeamProfile) {
	memberIcons := make(map[protocol.RoleID]string, len(roles))
	for _, role := range roles {
		if role.Appearance != nil && role.Appearance.Icon != "" {
			memberIcons[role.ID] = role.Appearance.Icon
		}
	}
	for _, team := range teams {
		key := "team:" + team.ID.String()
		row := recipientRow{Key: key, ID: team.ID.String(), Group: "team", Name: team.Name}
		for _, member := range team.Members {
			icon := memberIcons[member]
			if icon == "" {
				icon = protocol.BotAvatarFor(member.String())
			}
			row.MemberAvatars = append(row.MemberAvatars, icon)
		}
		if team.Appearance != nil {
			row.Icon = team.Appearance.Icon
		}
		var lead *protocol.RoleID
		if team.Lead != nil {
			v := *team.Lead
			lead = &v
		}
		var memberModels map[protocol.RoleID]string
		if len(team.MemberModels) > 0 {
			memberModels = make(map[protocol.RoleID]string, len(team.MemberModels))
			for id, m := range team.MemberModels {
				if name := strings.TrimSpace(m.Model); name != "" {
					memberModels[id] = name
				}
			}
		}
		out.teamDetails[key] = teamMeta{
			Key:          team.Key,
			Description:  team.Description,
			Instructions: team.Instructions,
			Members:      slices.Clone(team.Members),
			Lead:         lead,
			MemberModels: memberModels,
		}
		if team.Model != nil && strings.TrimSpace(team.Model.Model) != "" {
			meta := out.teamDetails[key]
			meta.Model = strings.TrimSpace(team.Model.Model)
			out.teamDetails[key] = meta
		}
		out.recipients = append(out.recipients, recipient{row, view.ConversationDraft{Team: team.ID}})
	}
	for _, role := range roles {
		key := "role:" + role.ID.String()
		row := recipientRow{Key: key, ID: role.ID.String(), Group: "role", Name: role.Name}
		if role.Appearance != nil {
			row.Icon = role.Appearance.Icon
		}
		out.roleDetails[key] = roleMeta{
			Key:          role.Key,
			Description:  role.Description,
			Instructions: role.Instructions,
			ReadOnly:     role.ReadOnly,
		}
		if role.Model != nil && strings.TrimSpace(role.Model.Model) != "" {
			meta := out.roleDetails[key]
			meta.Model = strings.TrimSpace(role.Model.Model)
			out.roleDetails[key] = meta
		}
		out.recipients = append(out.recipients, recipient{row, view.ConversationDraft{Role: role.ID}})
	}
}

// Prefer an existing group chat without removing ordinary Bot history.
func preferConversation(candidate, current view.Session) bool {
	if nextGroup, currentGroup := isSailryGroupChat(candidate), isSailryGroupChat(current); nextGroup != currentGroup {
		return nextGroup
	}
	return candidate.CreationOrder > current.CreationOrder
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

func assistantNoticesFingerprint(notices []protocol.NotificationNotice) string {
	var count, readCount int
	var maxSeq uint64
	for _, n := range notices {
		if n.Content.Target == nil || n.Content.Target.Page != string(PageID) {
			continue
		}
		count++
		if n.Read {
			readCount++
		}
		if n.Sequence > maxSeq {
			maxSeq = n.Sequence
		}
	}
	if count == 0 {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d", count, readCount, maxSeq)
}
