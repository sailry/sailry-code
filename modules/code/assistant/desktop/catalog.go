package desktop

import (
	"cmp"
	"slices"

	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const sailry = "sailry"

type recipient struct {
	recipientRow
	ref targetRef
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
}

type catalog struct {
	connected  bool
	startup    *view.SessionConfig
	recipients []recipient
	projects   []projectEntry
	sessions   map[protocol.SessionID]view.Session
	previews   map[protocol.SessionID]previewKey
	activities []activityEntry
}

func readCatalog(services view.Services, conversationProject protocol.ProjectID) catalog {
	out := catalog{
		recipients: []recipient{{recipientRow: recipientRow{Key: sailry, Name: "Sailry", Icon: "sparkles"}}},
		projects:   []projectEntry{{}}, sessions: make(map[protocol.SessionID]view.Session),
		previews: make(map[protocol.SessionID]previewKey),
	}
	out.connected = services.Connected != nil && services.Connected()
	if services.Snapshot == nil {
		return out
	}
	local, ok := services.Snapshot(services.Node)
	if ok && local != nil {
		// A new profile can already have one configured channel before its
		// first conversation saves default composer settings. Do not choose
		// between multiple channels on the user's behalf.
		if local.Defaults.Config == nil {
			channels := 0
			for _, provider := range local.Providers {
				if !provider.Enabled || provider.DefaultModel == "" {
					continue
				}
				for _, model := range provider.Models {
					if model.ID == provider.DefaultModel {
						channels++
						out.startup = &view.SessionConfig{Provider: provider.ID, Model: model.ID, Effort: model.DefaultEffort, Mode: "code", Permission: "ask", Credential: provider.Credential}
						break
					}
				}
			}
			if channels != 1 {
				out.startup = nil
			}
		}
		for _, team := range local.Teams {
			row := recipientRow{Key: "team:" + team.ID.String(), Group: "team", Name: team.Name}
			if team.Appearance != nil {
				row.Icon = team.Appearance.Icon
			}
			out.recipients = append(out.recipients, recipient{row, targetRef{team.ID.String(), team.Revision}})
		}
		for _, role := range local.Roles {
			row := recipientRow{Key: "role:" + role.ID.String(), Group: "role", Name: role.Name}
			if role.Appearance != nil {
				row.Icon = role.Appearance.Icon
			}
			out.recipients = append(out.recipients, recipient{row, targetRef{role.ID.String(), role.Revision}})
		}
		for _, project := range local.Projects {
			out.projects = append(out.projects, projectEntry{projectRow{Key: project.ID.String(), Name: project.Name}, project.ID})
		}
		for _, session := range local.Sessions {
			if session.Archived || session.Delegation != nil {
				continue
			}
			out.sessions[session.ID] = session
			if run := session.Activity.Run; run != nil {
				out.previews[session.ID] = previewKey{run.Turn.String(), string(run.Status), session.Activity.Waiting != nil}
			}
			if out.connected {
				out.addActivity(services.Node, session, local.Projects, inProject(session, conversationProject))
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
			for _, session := range snap.Sessions {
				out.addActivity(node.ID, session, snap.Projects, false)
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

func (c *catalog) addActivity(node protocol.NodeID, session view.Session, projects []protocol.Project, follow bool) {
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
	c.activities = append(c.activities, activityEntry{activityRow{Key: node.String() + "/" + session.ID.String(), Title: state.Title, Detail: detail, Waiting: waiting}, node, session.ID, session.CreationOrder})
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
