package desktop

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	kit "github.com/sailry/sailry-harness/sdk/desktop/controls"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type workspaceView int

const (
	viewRecipient workspaceView = iota
	viewBoard
	viewInbox
	viewOverview
	viewProject
	viewIssues  // every project's issues
	viewReports // every project's reports
)

func (p *workbench) activeView() workspaceView {
	if p.board {
		return viewBoard
	}
	return p.view
}

type projectTab string

const (
	projectTabLead    projectTab = "lead"
	projectTabBoard   projectTab = "board"
	projectTabTriage  projectTab = "triage"
	projectTabReports projectTab = "reports"
)

type inboxRow struct {
	service.InboxItem
	LiveApproval bool
	ProjectName  string
	WaitingKind  string
	// Node and Host are set on another host's item: it is shown with its
	// host's tag and opens by switching to that host.
	Node protocol.NodeID
	Host string
}

// remote reports whether the item belongs to a host that is not open.
func (r inboxRow) remote() bool { return r.Node != (protocol.NodeID{}) }

type projectNavRow struct {
	ProjectID      protocol.ProjectID
	Name           string
	Charter        service.Charter
	LeadRow        recipientRow
	OpenInbox      int
	Counts         service.LaneCounts
	Waiting        bool
	HealthTrend    []service.Health
	Usage          projectUsageSummary
	StandingGrants []protocol.StandingApproval
}

type charterDialogRequest struct {
	seq     uint64
	project protocol.ProjectID
	section settingsSection // "" opens the first
}

func (p *workbench) charterFor(project protocol.ProjectID) (service.Charter, bool) {
	if project == (protocol.ProjectID{}) {
		return service.Charter{}, false
	}
	for _, c := range p.charters {
		if c.Project == project {
			return c, true
		}
	}
	return service.Charter{}, false
}

func (p *workbench) projectNameFor(id protocol.ProjectID) string {
	if id == (protocol.ProjectID{}) {
		return ""
	}
	for _, proj := range p.data.projects {
		if proj.id == id {
			return proj.Name
		}
	}
	return ""
}

func (p *workbench) leadRecipientRow(lead string) recipientRow {
	if lead == "" || lead == service.LeadBot {
		if r, ok := p.data.recipient(sailry); ok {
			return r.recipientRow
		}
		return recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey}
	}
	if r, ok := p.data.recipient(lead); ok {
		return r.recipientRow
	}
	if kind, id, ok := strings.Cut(lead, ":"); ok && (kind == "team" || kind == "role") {
		return recipientRow{Key: lead, ID: id, Group: kind, Name: "Lead removed", nameKey: leadRemovedNameKey}
	}
	if id, ok := service.LeadBotID(lead); ok {
		return recipientRow{Key: lead, ID: id, Group: botRecipientKind, Name: "Lead removed", nameKey: leadRemovedNameKey}
	}
	return recipientRow{Key: sailry, Name: "Assistant", nameKey: assistantBotNameKey}
}

func (p *workbench) leadScopeFor(project protocol.ProjectID, lead string) service.Scope {
	return service.Scope{
		Node:   p.services.Node,
		Target: "project:" + project.String() + "|lead:" + lead,
	}
}

func isProjectLeadSession(session view.Session, project protocol.ProjectID) bool {
	if session.ID == (protocol.SessionID{}) || session.Archived || session.Delegation != nil ||
		session.Project != nil || session.Config.Resource != nil || session.Config.Assistant != nil {
		return false
	}
	pid, ok := session.Association.ProjectLeadID()
	return ok && pid == project
}

func matchesLeadRoster(session view.Session, lead string) bool {
	_, bot := service.LeadBotID(lead)
	switch {
	case lead == "" || bot:
		return session.Roles.Execution == protocol.ConversationExecutionModel &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 0
	case strings.HasPrefix(lead, "team:"):
		id := strings.TrimPrefix(lead, "team:")
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team != nil && session.Roles.Team.ID.String() == id
	case strings.HasPrefix(lead, "role:"):
		id := strings.TrimPrefix(lead, "role:")
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 1 && session.Roles.Profiles[0].ID.String() == id
	default:
		return false
	}
}

func isCurrentLeadSession(session view.Session, charter service.Charter) bool {
	if !isProjectLeadSession(session, charter.Project) || !matchesLeadRoster(session, charter.Lead) {
		return false
	}
	if slices.Contains(charter.RetiredSessions, session.ID) {
		return false
	}
	if charter.Session != (protocol.SessionID{}) {
		return session.ID == charter.Session
	}
	return charter.LeadMinCreationOrder == 0 || session.CreationOrder > charter.LeadMinCreationOrder
}

func (p *workbench) leadSessionFor(charter service.Charter) (view.Session, bool) {
	if charter.Session != (protocol.SessionID{}) {
		if s, ok := p.data.sessions[charter.Session]; ok && isCurrentLeadSession(s, charter) {
			return s, true
		}
		return view.Session{}, false
	}
	for _, s := range p.data.leadSessions[charter.Project] {
		if isCurrentLeadSession(s, charter) {
			return s, true
		}
	}
	return view.Session{}, false
}

func leadDraftFor(charter service.Charter) view.ConversationDraft {
	draft := view.ConversationDraft{
		Project: protocol.ProjectID{},
		Association: &view.ConversationAssociation{
			Namespace: assistantNamespace,
			Kind:      view.ProjectLeadAssociationKind,
			ID:        "project:" + charter.Project.String(),
		},
	}
	if id, ok := strings.CutPrefix(charter.Lead, "team:"); ok {
		_ = draft.Team.UnmarshalText([]byte(id))
	} else if id, ok := strings.CutPrefix(charter.Lead, "role:"); ok {
		_ = draft.Role.UnmarshalText([]byte(id))
	}
	return draft
}

func (p *workbench) mountLeadConversation(
	charter service.Charter,
	projectName string,
	leadRow recipientRow,
	initial protocol.SessionID,
) view.Conversation {
	scope := p.leadScopeFor(charter.Project, charter.Lead)
	if mounted, ok := p.conversations[scope]; ok {
		return mounted
	}
	if p.services.MountConversation == nil {
		return view.Conversation{}
	}
	draft := leadDraftFor(charter)
	projectID := charter.Project
	leadKey := charter.Lead
	var renderContext *ui.Context
	spec := view.ConversationSpec{
		Match: func(s view.Session) bool {
			if !isProjectLeadSession(s, projectID) {
				return false
			}
			if current, ok := p.charterFor(projectID); ok {
				return isCurrentLeadSession(s, current)
			}
			return matchesLeadRoster(s, leadKey)
		},
		ReadOnlyHistory: func(s view.Session) bool {
			if !isProjectLeadSession(s, projectID) {
				return false
			}
			if current, ok := p.charterFor(projectID); ok {
				return !isCurrentLeadSession(s, current)
			}
			return !matchesLeadRoster(s, leadKey)
		},
		Config:               func(config view.SessionConfig) view.SessionConfig { return config },
		Draft:                &draft,
		ProjectMentions:      false,
		HideWelcomeShortcuts: true,
		HideNewSession:       true, // lead chats are continuous
		HideModeControls:     true,
		Identity: func() view.ConversationIdentity {
			row := p.leadRecipientRow(leadKey)
			name := row.displayName(renderContext)
			pName := p.projectNameFor(projectID)
			if pName == "" {
				pName = projectName
			}
			label := name
			if pName != "" {
				label = pName + " — " + name
			}
			return view.ConversationIdentity{
				Name:   label,
				Avatar: func(c *ui.Context, size float32) { renderAvatarAt(c, row, size) },
			}
		},
		DefaultSpeaker: func() view.ConversationIdentity {
			row := p.leadRecipientRow(leadKey)
			return view.ConversationIdentity{
				Name:   row.displayName(renderContext),
				Avatar: func(c *ui.Context, size float32) { renderAvatarAt(c, row, size) },
			}
		},
		CanSend: func() bool {
			if !p.active || !p.visible() || p.view != viewProject || p.projectTab != projectTabLead ||
				p.selectedProject != projectID || p.boardItem != 0 || !p.loaded || !p.data.connected {
				return false
			}
			currentCharter, ok := p.charterFor(projectID)
			if !ok || currentCharter.Lead != leadKey {
				return false
			}
			selected := p.conversations[scope].SelectedSession
			if selected == nil {
				return false
			}
			if id := selected(); id != (protocol.SessionID{}) {
				session, exists := p.data.sessions[id]
				return exists && isCurrentLeadSession(session, currentCharter)
			}
			return true
		},
	}
	mounted := p.services.MountConversation(spec)
	if mounted.Render != nil && mounted.Close != nil {
		render := mounted.Render
		mounted.Render = func(c *ui.Context) {
			renderContext = c
			defer func() { renderContext = nil }()
			render(c)
		}
		p.conversations[scope] = mounted
		if initial != (protocol.SessionID{}) && mounted.FocusSession != nil {
			mounted.FocusSession(initial)
		}
	}
	return mounted
}

func (p *workbench) focusLeadSession(charter service.Charter, id protocol.SessionID) {
	p.stopOverviewUsage(true)
	p.selectedProject = charter.Project
	p.projectTab = projectTabLead
	p.view, p.board = viewProject, false
	p.openedActivity = activityTarget{}
	p.revealed = false
	p.boardItem = 0
	if id != (protocol.SessionID{}) {
		sid := id
		p.opened = &sid
		p.pendingFocus = sid
		if mounted, ok := p.conversations[p.leadScopeFor(charter.Project, charter.Lead)]; ok && mounted.FocusSession != nil {
			if mounted.FocusSession(sid) && mounted.SelectedSession != nil && mounted.SelectedSession() == sid {
				p.pendingFocus = protocol.SessionID{}
			}
		}
	} else {
		p.opened = nil
		p.pendingFocus = protocol.SessionID{}
	}
	p.invalidate()
}

func (p *workbench) showInbox() {
	p.stopOverviewUsage(true)
	p.view, p.board = viewInbox, false
	p.revealed = false
	p.pendingFocus = protocol.SessionID{}
	p.openedActivity = activityTarget{}
	p.boardItem = 0
	p.reload()
	p.invalidate()
}

// showGlobal opens a global list view: Issues or Reports.
func (p *workbench) showGlobal(v workspaceView) {
	p.stopOverviewUsage(true)
	p.view, p.board = v, false
	p.revealed = false
	p.pendingFocus = protocol.SessionID{}
	p.openedActivity = activityTarget{}
	p.boardItem = 0
	p.invalidate()
}

func (p *workbench) showIssues()  { p.showGlobal(viewIssues) }
func (p *workbench) showReports() { p.showGlobal(viewReports) }

func (p *workbench) showOverview() {
	p.view, p.board = viewOverview, false
	p.revealed = false
	p.pendingFocus = protocol.SessionID{}
	p.openedActivity = activityTarget{}
	p.boardItem = 0
	p.reload()
	p.invalidate()
}

func (p *workbench) openProject(projectID protocol.ProjectID) {
	p.openProjectTab(projectID, projectTabLead)
}

func (p *workbench) openProjectTab(projectID protocol.ProjectID, tab projectTab) {
	if projectID == (protocol.ProjectID{}) {
		return
	}
	p.stopOverviewUsage(true)
	p.pendingFocus = protocol.SessionID{}
	if p.selectedProject != projectID {
		p.opened = nil
		p.revealed = false
	}
	p.selectedProject = projectID
	p.projectTab = tab
	p.view, p.board = viewProject, false
	p.openedActivity = activityTarget{}
	p.boardItem = 0
	p.invalidate()
	// A project in the default mode keeps it as its charter once opened, so
	// its lead chat, board and settings work as any led project's do.
	p.ensureDefaultCharter(projectID)
}

func (p *workbench) ensureDefaultCharter(projectID protocol.ProjectID) {
	if projectID == (protocol.ProjectID{}) || !p.loaded || !p.projection.CanWrite {
		return
	}
	if _, ok := p.charterFor(projectID); ok {
		return
	}
	if _, listed := p.projectByKey(projectID.String()); !listed {
		return
	}
	if p.autoChartered != nil && p.autoChartered[projectID] {
		return
	}
	if p.autoChartered == nil {
		p.autoChartered = make(map[protocol.ProjectID]bool)
	}
	p.autoChartered[projectID] = true
	p.saveCharter(defaultCharter(projectID), 0, nil)
}

func (p *workbench) ensureOpenProjectCharter() {
	if p.view == viewProject && p.selectedProject != (protocol.ProjectID{}) {
		p.ensureDefaultCharter(p.selectedProject)
	}
}

func leadSessionsFingerprint(byProject map[protocol.ProjectID][]view.Session) string {
	if len(byProject) == 0 {
		return ""
	}
	pids := make([]protocol.ProjectID, 0, len(byProject))
	for pid := range byProject {
		pids = append(pids, pid)
	}
	slices.SortFunc(pids, func(a, b protocol.ProjectID) int {
		return strings.Compare(a.String(), b.String())
	})
	var b strings.Builder
	for _, pid := range pids {
		for _, s := range byProject[pid] {
			fmt.Fprintf(&b, "%s:%s:%t", pid.String(), s.ID.String(), s.Archived)
			if s.Activity.Run != nil {
				fmt.Fprintf(&b, ":%s:%s", s.Activity.Run.Turn.String(), s.Activity.Run.Status)
			}
			if s.Activity.Waiting != nil {
				fmt.Fprintf(&b, ":w=%s", *s.Activity.Waiting)
			}
			b.WriteByte(';')
		}
	}
	return b.String()
}

func (p *workbench) selectProjectTab(tab projectTab) {
	if p.view != viewProject {
		return
	}
	if p.projectTab != tab {
		p.projectTab = tab
		p.pendingFocus = protocol.SessionID{}
		p.openedActivity = activityTarget{}
		if tab == projectTabLead {
			p.revealed = false
		}
		p.reload()
		p.invalidate()
	}
}

func sessionActivityFingerprint(sessions map[protocol.SessionID]view.Session, id protocol.SessionID) string {
	if id == (protocol.SessionID{}) {
		return ""
	}
	s, ok := sessions[id]
	if !ok {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s:%t", s.ID.String(), s.Archived)
	if s.Activity.Run != nil {
		fmt.Fprintf(&b, ":%s:%s", s.Activity.Run.Turn.String(), s.Activity.Run.Status)
	}
	if s.Activity.Waiting != nil {
		fmt.Fprintf(&b, ":w=%s", *s.Activity.Waiting)
	}
	return b.String()
}

func (p *workbench) openDigestDialog() {
	p.digestDialogSeq++
	p.invalidate()
}

func (p *workbench) saveDigestConfig(draft service.OwnerDigestConfig, expectedRev uint64, done func(error)) {
	if !p.projection.CanWrite {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.OwnerDigestConfig](services, ctx, "digest_config_save", protocol.ProjectID{}, map[string]any{
				"expected_revision": expectedRev,
				"enabled":           draft.Enabled,
				"weekdays":          draft.Weekdays,
				"hour":              draft.Hour,
				"minute":            draft.Minute,
				"timezone":          draft.Timezone,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.SaveOwnerDigestConfig(draft, expectedRev)
		return err
	}, done)
}

func (p *workbench) endMeeting(session protocol.SessionID, groupKey string, done func(error)) {
	if !p.projection.CanWrite || session == (protocol.SessionID{}) {
		if done != nil {
			done(errors.New("group chat session unavailable"))
		}
		return
	}
	if !p.useNodeBoard() {
		if done != nil {
			done(errors.New("node connection required to end meeting"))
		}
		return
	}
	services, ctx := p.services, p.ctx
	if services.RevealDetails != nil {
		services.RevealDetails()
	}
	p.runAfter(func() error {
		_, err := callNodeBoard[struct {
			OK bool `json:"ok"`
		}](services, ctx, "group_end_meeting", protocol.ProjectID{}, map[string]any{
			"session":   session,
			"group_key": groupKey,
		})
		return err
	}, done)
}

func (p *workbench) confirmMinutes(id uint64, todoIDs []uint64, defaultProject protocol.ProjectID, done func(error)) {
	if !p.projection.CanWrite || id == 0 {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			payload := map[string]any{
				"id":       id,
				"todo_ids": todoIDs,
			}
			if defaultProject != (protocol.ProjectID{}) {
				payload["default_project"] = defaultProject.String()
			}
			_, err := callNodeBoard[struct {
				Minutes service.MeetingMinutes `json:"minutes"`
				Created []service.Item         `json:"created"`
			}](services, ctx, "minutes_confirm", protocol.ProjectID{}, payload)
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, _, err := store.ConfirmMeetingMinutes(id, services.Node, todoIDs, defaultProject, "")
		return err
	}, done)
}

func (p *workbench) dismissMinutes(id uint64, done func(error)) {
	if !p.projection.CanWrite || id == 0 {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.MeetingMinutes](services, ctx, "minutes_dismiss", protocol.ProjectID{}, map[string]any{
				"id": id,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.DismissMeetingMinutes(id)
		return err
	}, done)
}

func (p *workbench) openCharterDialog(projectID protocol.ProjectID) {
	p.openCharterDialogAt(projectID, "")
}

// openCharterDialogAt opens project settings at one of its sections.
func (p *workbench) openCharterDialogAt(projectID protocol.ProjectID, section settingsSection) {
	p.charterDialogSeq++
	p.charterDialogReq = charterDialogRequest{seq: p.charterDialogSeq, project: projectID, section: section}
	if p.data.connected && (!p.standingGrantsLoaded || p.standingGrantsObservedRev != p.data.standingApprovalsRev || p.standingGrantsFailed) {
		p.standingGrantsFailed = false
		p.refreshStandingGrants(p.data.standingApprovalsRev)
	}
	p.invalidate()
}

func (p *workbench) openSourcesDialog(projectID protocol.ProjectID) {
	if projectID == (protocol.ProjectID{}) {
		return
	}
	// Sources live in project settings.
	p.refreshSourceAccounts()
	p.openCharterDialogAt(projectID, settingsSources)
}

func (p *workbench) refreshSourceAccounts() {
	services := p.services
	if !p.useNodeBoard() || services.Async == nil || services.Post == nil {
		p.sourceAccountsBusy = false
		return
	}
	p.sourceAccountsGen++
	gen := p.sourceAccountsGen
	p.sourceAccountsBusy = true
	p.sourceAccountsErr = ""
	readCtx := p.readContext
	p.invalidate()
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			Accounts []protocol.ConnectorAccountSummary `json:"accounts"`
		}](services, readCtx, "source_accounts", protocol.ProjectID{}, nil)
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.sourceAccountsGen != gen {
				return
			}
			p.sourceAccountsBusy = false
			if err != nil {
				p.sourceAccountsErr = err.Error()
			} else {
				p.sourceAccounts = res.Accounts
				p.sourceAccountsErr = ""
			}
			p.invalidate()
		})
	}) {
		p.sourceAccountsBusy = false
	}
}

func (p *workbench) saveProjectSource(draft service.ProjectSource, expectedRev uint64, done func(error)) {
	if !p.projection.CanWrite {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.ProjectSource](services, ctx, "source_save", draft.Project, map[string]any{
				"id":                draft.ID,
				"project":           draft.Project,
				"expected_revision": expectedRev,
				"kind":              draft.Kind,
				"account":           draft.Account,
				"enabled":           draft.Enabled,
				"owner":             draft.Owner,
				"repo":              draft.Repo,
				"branch":            draft.Branch,
				"include_issues":    draft.IncludeIssues,
				"include_prs":       draft.IncludePRs,
				"include_ci":        draft.IncludeCI,
				"labels":            draft.Labels,
				"sentry_org":        draft.SentryOrg,
				"sentry_project":    draft.SentryProject,
				"sentry_query":      draft.SentryQuery,
				"two_way":           draft.TwoWay,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.SaveProjectSource(draft, expectedRev)
		return err
	}, done)
}

func (p *workbench) deleteProjectSource(project protocol.ProjectID, id string, expectedRev uint64, done func(error)) {
	if !p.projection.CanWrite || project == (protocol.ProjectID{}) || id == "" {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[struct {
				Deleted bool `json:"deleted"`
			}](services, ctx, "source_delete", project, map[string]any{
				"project":           project,
				"id":                id,
				"expected_revision": expectedRev,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		return store.DeleteProjectSource(project, id, expectedRev)
	}, done)
}

func (p *workbench) pollProjectSources(project protocol.ProjectID, sourceID string, done func(int, error)) {
	if !p.projection.CanWrite {
		if done != nil {
			done(0, errors.New("assistant workspace unavailable"))
		}
		return
	}
	if !p.useNodeBoard() {
		if done != nil {
			done(0, errors.New("node connection required to sync external sources"))
		}
		return
	}
	var projects []protocol.ProjectID
	trimmedSourceID := strings.TrimSpace(sourceID)
	if project != (protocol.ProjectID{}) {
		projects = []protocol.ProjectID{project}
	} else if trimmedSourceID == "" {
		seen := make(map[protocol.ProjectID]bool)
		for _, src := range p.sources {
			if src.Project == (protocol.ProjectID{}) || seen[src.Project] || !src.Enabled {
				continue
			}
			if _, ok := p.charterFor(src.Project); !ok {
				continue
			}
			seen[src.Project] = true
			projects = append(projects, src.Project)
		}
		if len(projects) == 0 {
			if done != nil {
				done(0, errors.New("no enabled external sources to sync"))
			}
			return
		}
	} else {
		if done != nil {
			done(0, errors.New("assistant workspace unavailable"))
		}
		return
	}
	services, ctx := p.services, p.ctx
	var newCount int
	p.runAfter(func() error {
		var msgs []string
		for _, targetProject := range projects {
			payload := map[string]any{"project": targetProject}
			if trimmedSourceID != "" {
				payload["source_id"] = trimmedSourceID
			}
			res, err := callNodeBoard[struct {
				Polled       int               `json:"polled"`
				NewOrChanged int               `json:"new_or_changed"`
				Errors       map[string]string `json:"errors,omitempty"`
			}](services, ctx, "source_poll_now", targetProject, payload)
			if err != nil {
				msgs = append(msgs, err.Error())
				continue
			}
			newCount += res.NewOrChanged
			if len(res.Errors) > 0 {
				keys := make([]string, 0, len(res.Errors))
				for k := range res.Errors {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				for _, k := range keys {
					if msg := strings.TrimSpace(res.Errors[k]); msg != "" && !slices.Contains(msgs, msg) {
						msgs = append(msgs, msg)
					}
				}
				if len(msgs) == 0 {
					msgs = append(msgs, "external source sync failed")
				}
			}
		}
		if len(msgs) > 0 {
			return errors.New(strings.Join(msgs, "; "))
		}
		return nil
	}, func(err error) {
		if done != nil {
			done(newCount, err)
		}
	})
}

func (p *workbench) promoteTriageItem(project protocol.ProjectID, id uint64, done func(service.Item, error)) {
	if !p.projection.CanWrite || project == (protocol.ProjectID{}) || id == 0 {
		if done != nil {
			done(service.Item{}, errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var created service.Item
	p.runAfter(func() error {
		if useNode {
			res, err := callNodeBoard[struct {
				Triage service.TriageItem `json:"triage"`
				Item   service.Item       `json:"item"`
			}](services, ctx, "triage_promote", project, map[string]any{
				"project": project,
				"id":      id,
			})
			if err != nil {
				return err
			}
			created = res.Item
			return nil
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, card, err := store.PromoteTriageItem(project, id, services.Node, "", "", "", "", "")
		if err != nil {
			return err
		}
		created = card
		return nil
	}, func(err error) {
		if done != nil {
			done(created, err)
		}
	})
}

func (p *workbench) dismissTriageItem(project protocol.ProjectID, id uint64, done func(error)) {
	if !p.projection.CanWrite || project == (protocol.ProjectID{}) || id == 0 {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			_, err := callNodeBoard[service.TriageItem](services, ctx, "triage_dismiss", project, map[string]any{
				"project": project,
				"id":      id,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.DismissTriageItem(project, id)
		return err
	}, done)
}

func (p *workbench) saveCharter(draft service.Charter, expectedRev uint64, done func(error)) {
	if !p.projection.CanWrite {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	oldCharter, hadCharter := p.charterFor(draft.Project)
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	var saved service.Charter
	p.runAfter(func() error {
		var err error
		if useNode {
			saved, err = callNodeBoard[service.Charter](services, ctx, "charter_save", draft.Project, map[string]any{
				"project":           draft.Project,
				"expected_revision": expectedRev,
				"lead":              draft.Lead,
				"goal":              draft.Goal,
				"autonomy":          draft.Autonomy,
				"brief":             draft.Brief,
				"heartbeat":         draft.Heartbeat,
				"daily_wake_limit":  draft.DailyWakeLimit,
				"executor_model":    draft.ExecutorModel,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		saved, err = store.SaveCharter(draft, expectedRev)
		return err
	}, func(err error) {
		if err == nil && saved.Project != (protocol.ProjectID{}) {
			if p.view == viewProject && p.selectedProject == saved.Project {
				if !hadCharter || oldCharter.Lead != saved.Lead {
					p.opened = nil
					p.pendingFocus = protocol.SessionID{}
				}
				p.invalidate()
			} else {
				p.opened = nil
				p.openProjectTab(saved.Project, projectTabLead)
			}
		}
		if done != nil {
			done(err)
		}
	})
}

func (p *workbench) resolveInbox(id uint64, state string) {
	if !p.projection.CanWrite || id == 0 {
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.run(func() error {
		if useNode {
			_, err := callNodeBoard[service.InboxItem](services, ctx, "inbox_resolve", protocol.ProjectID{}, map[string]any{
				"id":    id,
				"state": state,
			})
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		_, err := store.ResolveInboxItem(id, state)
		return err
	})
}

func (p *workbench) openTaskByID(itemID uint64) {
	if itemID == 0 {
		return
	}
	for _, it := range p.items {
		if it.Node == p.services.Node && it.ID == itemID {
			p.openItem(it)
			return
		}
	}
}

func (p *workbench) openInboxItem(row inboxRow) {
	if row.Kind == service.InboxReview && row.Item != 0 {
		p.openTaskByID(row.Item)
		return
	}
	if row.Item != 0 && row.Session == (protocol.SessionID{}) && row.Project == (protocol.ProjectID{}) {
		p.openTaskByID(row.Item)
		return
	}
	if row.Session != (protocol.SessionID{}) {
		if sess, ok := p.data.sessions[row.Session]; ok {
			if pid, isLead := sess.Association.ProjectLeadID(); isLead {
				if charter, hasCharter := p.charterFor(pid); hasCharter {
					p.focusLeadSession(charter, row.Session)
					return
				}
			}
			p.openSession(p.services.Node, row.Session)
			return
		}
		if row.Project != (protocol.ProjectID{}) {
			if charter, hasCharter := p.charterFor(row.Project); hasCharter {
				p.focusLeadSession(charter, row.Session)
				return
			}
		}
		p.openSession(p.services.Node, row.Session)
		return
	}
	if row.Project != (protocol.ProjectID{}) {
		if charter, hasCharter := p.charterFor(row.Project); hasCharter {
			p.focusLeadSession(charter, protocol.SessionID{})
			return
		}
	}
	if row.Item != 0 {
		p.openTaskByID(row.Item)
	}
}

var errInboxDecisionUnavailable = errors.New("no active project lead session is available to receive this reply")

func formatDecisionOptionContext(c *ui.Context, title, option string) string {
	title = strings.TrimSpace(title)
	option = strings.TrimSpace(option)
	if title == "" {
		return option
	}
	if c != nil {
		if formatted := i18n.T(c, "assistant_inbox_decision_context", "title", title, "option", option); formatted != "assistant_inbox_decision_context" {
			return formatted
		}
	}
	return fmt.Sprintf("Regarding: %s\n%s", title, option)
}

func (p *workbench) resolveInboxOptionTarget(row inboxRow) (view.Session, bool, bool) {
	if row.Project != (protocol.ProjectID{}) {
		charter, hasCharter := p.charterFor(row.Project)
		if !hasCharter {
			return view.Session{}, false, false
		}
		if charter.Session != (protocol.SessionID{}) && row.Session == charter.Session &&
			!slices.Contains(charter.RetiredSessions, charter.Session) {
			if sess, ok := p.data.sessions[row.Session]; ok &&
				isProjectLeadSession(sess, charter.Project) &&
				matchesLeadRoster(sess, charter.Lead) {
				return sess, false, true
			}
		}
		if current, ok := p.leadSessionFor(charter); ok {
			return current, true, true
		}
		return view.Session{}, false, false
	}
	if row.Session != (protocol.SessionID{}) {
		if sess, ok := p.data.sessions[row.Session]; ok {
			return sess, false, true
		}
	}
	return view.Session{}, false, false
}

func (p *workbench) replyInboxOption(row inboxRow, option, contextualReply string, done func(error)) {
	option = strings.TrimSpace(option)
	if option == "" {
		if done != nil {
			done(errors.New("reply option is required"))
		}
		return
	}
	if !p.projection.CanWrite {
		if done != nil {
			done(errInboxDecisionUnavailable)
		}
		return
	}
	useNode, services, ctx := p.useNodeBoard(), p.services, p.ctx
	if useNode {
		sess, redirected, ok := p.resolveInboxOptionTarget(row)
		if !ok {
			if done != nil {
				done(errInboxDecisionUnavailable)
			} else {
				p.err = errInboxDecisionUnavailable
			}
			p.invalidate()
			return
		}
		replyText := option
		if redirected {
			if contextual := strings.TrimSpace(contextualReply); contextual != "" {
				replyText = contextual
			} else {
				replyText = formatDecisionOptionContext(nil, row.Title, option)
			}
		}
		targetSession := sess.ID
		expectedRev := sess.Revision
		p.runAfter(func() error {
			// Resolve the inbox item first so a resolve failure never sends
			// duplicate turns on retry; reopen it when the answer is not
			// sent, so the owner's choice is never lost.
			if row.ID != 0 {
				if _, err := callNodeBoard[service.InboxItem](services, ctx, "inbox_resolve", protocol.ProjectID{}, map[string]any{
					"id":    row.ID,
					"state": service.InboxResolved,
				}); err != nil {
					return err
				}
			}
			input := protocol.DefaultConversationInput()
			input.Text = replyText
			cmd, err := nodeCommand("submit_turn", map[string]any{
				"session":           targetSession,
				"expected_revision": expectedRev,
				"message":           input,
			})
			if err == nil {
				_, err = services.Execute(ctx, services.Prepare(cmd))
			}
			if err != nil && row.ID != 0 {
				_, _ = callNodeBoard[service.InboxItem](services, ctx, "inbox_reopen", protocol.ProjectID{}, map[string]any{"id": row.ID})
			}
			return err
		}, done)
		return
	}
	// Without a Node the answer cannot be sent, so the item stays open.
	if done != nil {
		done(errInboxDecisionUnavailable)
	}
}

func (p *workbench) buildCommandCenterInbox() []inboxRow {
	var out []inboxRow
	// Live pending Harness approvals on each project's current lead session
	// (never stored; input waits are covered by blocked inbox items).
	if p.data.connected {
		for _, charter := range p.charters {
			s, ok := p.leadSessionFor(charter)
			if !ok || s.Activity.Waiting == nil || string(*s.Activity.Waiting) != "approval" {
				continue
			}
			projName := p.projectNameFor(charter.Project)
			title := strings.TrimSpace(s.Activity.Title)
			if title == "" {
				title = projName
			}
			if title == "" {
				title = charter.Project.String()
			}
			var at int64
			if s.Activity.Run != nil && s.Activity.Run.StartedMs != nil {
				at = *s.Activity.Run.StartedMs
			}
			out = append(out, inboxRow{
				InboxItem: service.InboxItem{
					Kind:      service.InboxApproval,
					Project:   charter.Project,
					Session:   s.ID,
					Title:     title,
					State:     service.InboxOpen,
					CreatedAt: at,
				},
				LiveApproval: true,
				ProjectName:  projName,
				WaitingKind:  "approval",
			})
		}
	}
	for _, it := range p.inbox {
		if it.State != service.InboxOpen {
			continue
		}
		out = append(out, inboxRow{
			InboxItem:   it,
			ProjectName: p.projectNameFor(it.Project),
		})
	}
	slices.SortStableFunc(out, compareInboxRows)
	return out
}

func (p *workbench) buildProjectNavRows(openInbox []inboxRow) []projectNavRow {
	inboxByProject := make(map[protocol.ProjectID]int)
	waitingByProject := make(map[protocol.ProjectID]bool)
	for _, row := range openInbox {
		if row.Project != (protocol.ProjectID{}) {
			inboxByProject[row.Project]++
			if row.LiveApproval {
				waitingByProject[row.Project] = true
			}
		}
	}
	countsByProject := make(map[protocol.ProjectID]service.LaneCounts)
	for _, item := range p.items {
		if item.Node != p.services.Node || item.Project == (protocol.ProjectID{}) {
			continue
		}
		c := countsByProject[item.Project]
		switch item.Status {
		case service.Todo:
			c.Todo++
		case service.InProgress:
			c.InProgress++
		case service.InReview:
			c.InReview++
		case service.Done:
			c.Done++
		}
		countsByProject[item.Project] = c
	}

	trendsByProject := buildProjectHealthTrends(p.reports, overviewHealthTrendLimit)
	nowMs := p.nowTime().UnixMilli()
	// The host's projects in its own order, so a row keeps its place when
	// the charters load. A project without a charter is listed in the
	// default mode (the default Bot leads it until its lead is set, saved
	// when it is first opened: openProjectTab) once the charters are read,
	// so a led project never shows as a default one meanwhile.
	rows := make([]projectNavRow, 0, len(p.data.projects))
	for _, project := range p.data.projects {
		if project.id == (protocol.ProjectID{}) {
			continue
		}
		charter, chartered := p.charterFor(project.id)
		if !chartered {
			if !p.loaded {
				continue
			}
			charter = defaultCharter(project.id)
		}
		name := p.projectNameFor(project.id)
		if name == "" {
			name = project.Name
		}
		var usage projectUsageSummary
		if p.overviewUsage != nil {
			usage = p.overviewUsage[project.id]
		}
		rows = append(rows, projectNavRow{
			ProjectID:      project.id,
			Name:           name,
			Charter:        charter,
			LeadRow:        p.leadRecipientRow(charter.Lead),
			OpenInbox:      inboxByProject[project.id],
			Counts:         countsByProject[project.id],
			Waiting:        waitingByProject[project.id],
			HealthTrend:    trendsByProject[project.id],
			Usage:          usage,
			StandingGrants: matchingStandingDispatchGrants(p.standingGrants, project.id, nowMs),
		})
	}
	return rows
}

// defaultCharter is a project's default mode: the default Bot leads it and
// proposes before it dispatches; no brief, heartbeat or wakes.
func defaultCharter(project protocol.ProjectID) service.Charter {
	return service.Charter{Project: project, Lead: service.LeadBot, Autonomy: service.AutonomyPropose}
}

func (p *workbench) buildProjectLeadInfo(s screen) *recipientInfo {
	if s.Charter == nil {
		return nil
	}
	charter := *s.Charter
	info := &recipientInfo{
		Kind:        "project_lead",
		Identity:    s.ProjectLead,
		Charter:     &charter,
		ProjectName: s.ProjectName,
		ProjectID:   charter.Project,
	}
	// Populate lead team members or role metadata when applicable.
	switch {
	case strings.HasPrefix(charter.Lead, "team:"):
		if meta, ok := p.data.teamDetails[charter.Lead]; ok {
			info.HandleKey = meta.Key
			info.Description = strings.TrimSpace(meta.Description)
			for _, rid := range meta.Members {
				rk := "role:" + rid.String()
				if r, found := p.data.recipient(rk); found {
					info.Members = append(info.Members, p.toInspectorMember(r.recipientRow))
				}
			}
		}
	case strings.HasPrefix(charter.Lead, "role:"):
		if meta, ok := p.data.roleDetails[charter.Lead]; ok {
			info.HandleKey = meta.Key
			info.Description = strings.TrimSpace(meta.Description)
			info.ReadOnly = meta.ReadOnly
		}
	}

	p.populateInspectorTasks(info, "project:"+charter.Project.String(), s.Session, func(item service.Item) bool {
		return item.Project == charter.Project
	})
	return info
}

func (p *workbench) populateInspectorTasks(info *recipientInfo, keyPrefix string, activeSession protocol.SessionID, match func(service.Item) bool) {
	var related []service.Item
	itemByID := make(map[uint64]service.Item)
	for _, item := range p.items {
		if item.Node != p.services.Node || !match(item) {
			continue
		}
		related = append(related, item)
		itemByID[item.ID] = item
	}
	slices.SortStableFunc(related, func(a, b service.Item) int {
		pa, pb := inspectorTaskPriority(a, activeSession), inspectorTaskPriority(b, activeSession)
		if pa != pb {
			if pa < pb {
				return -1
			}
			return 1
		}
		if a.UpdatedAt != b.UpdatedAt {
			if a.UpdatedAt > b.UpdatedAt {
				return -1
			}
			return 1
		}
		if a.ID > b.ID {
			return -1
		}
		return 1
	})
	if len(related) > inspectorMaxTasks {
		related = related[:inspectorMaxTasks]
	}
	info.Tasks = related
	if len(related) > 0 {
		var keyBuilder strings.Builder
		keyBuilder.WriteString(keyPrefix)
		info.taskIDs = make([]uint64, len(related))
		for i, item := range related {
			info.taskIDs[i] = item.ID
			fmt.Fprintf(&keyBuilder, "|%d:%d", item.ID, item.Revision)
		}
		info.historyKey = keyBuilder.String()
		if p.inspectorHistoryKey == info.historyKey {
			for _, rec := range p.inspectorHistory {
				if item, ok := itemByID[rec.ItemID]; ok {
					info.Timeline = append(info.Timeline, inspectorEvent{Item: item, Record: rec})
				}
			}
		}
	}
}

func healthLabel(c *ui.Context, h service.Health) string {
	switch h {
	case service.HealthOnTrack:
		return i18n.T(c, "assistant_health_on_track")
	case service.HealthAtRisk:
		return i18n.T(c, "assistant_health_at_risk")
	case service.HealthOffTrack:
		return i18n.T(c, "assistant_health_off_track")
	default:
		return i18n.T(c, "assistant_health_unknown")
	}
}

func healthTone(p *theme.Palette, h service.Health) ui.Color {
	switch h {
	case service.HealthOnTrack:
		return p.Success
	case service.HealthAtRisk:
		return p.Warning
	case service.HealthOffTrack:
		return p.Danger
	default:
		return p.MutedForeground
	}
}

func healthBadgeTone(h service.Health) kit.Tone {
	switch h {
	case service.HealthOnTrack:
		return kit.Positive
	case service.HealthAtRisk:
		return kit.Caution
	case service.HealthOffTrack:
		return kit.Negative
	default:
		return kit.Neutral
	}
}

func autonomyLabel(c *ui.Context, a service.Autonomy) string {
	switch a {
	case service.AutonomyObserve:
		return i18n.T(c, "assistant_autonomy_observe")
	case service.AutonomyAct:
		return i18n.T(c, "assistant_autonomy_act")
	default:
		return i18n.T(c, "assistant_autonomy_propose")
	}
}

func localIANATimezone() string {
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" && tz != "Local" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	if name := time.Local.String(); name != "" && name != "Local" {
		if _, err := time.LoadLocation(name); err == nil {
			return name
		}
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, zone, ok := strings.Cut(target, "zoneinfo/"); ok {
			zone = strings.TrimPrefix(zone, "/")
			if zone != "" {
				if _, err := time.LoadLocation(zone); err == nil {
					return zone
				}
			}
		}
	}
	return "UTC"
}

func weekdayShortLabel(c *ui.Context, day int) string {
	key := fmt.Sprintf("assistant_weekday_%d", day)
	if c != nil {
		if localized := i18n.T(c, key); localized != key {
			return localized
		}
	}
	names := [...]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	if day >= 1 && day <= 7 {
		return names[day-1]
	}
	return fmt.Sprint(day)
}

func briefScheduleTags(c *ui.Context, b service.BriefSchedule) []string {
	if !b.Enabled || len(b.Weekdays) == 0 {
		return []string{i18n.T(c, "assistant_brief_off")}
	}
	tags := make([]string, 0, len(b.Weekdays)+2)
	for _, d := range b.Weekdays {
		tags = append(tags, weekdayShortLabel(c, d))
	}
	tags = append(tags, fmt.Sprintf("%02d:%02d", b.Hour, b.Minute))
	if tz := strings.TrimSpace(b.Timezone); tz != "" {
		tags = append(tags, tz)
	}
	return tags
}

func briefScheduleLabel(c *ui.Context, b service.BriefSchedule) string {
	return strings.Join(briefScheduleTags(c, b), " ")
}

func heartbeatIntervalLabel(c *ui.Context, minutes int) string {
	if minutes <= 0 {
		return i18n.T(c, "assistant_heartbeat_off")
	}
	if minutes%60 == 0 {
		return i18n.T(c, "assistant_heartbeat_hours", "count", fmt.Sprint(minutes/60))
	}
	return i18n.T(c, "assistant_heartbeat_minutes", "count", fmt.Sprint(minutes))
}

func digestScheduleLabel(c *ui.Context, cfg service.OwnerDigestConfig) string {
	return briefScheduleLabel(c, service.BriefSchedule{
		Enabled:  cfg.Enabled,
		Weekdays: cfg.Weekdays,
		Hour:     cfg.Hour,
		Minute:   cfg.Minute,
		Timezone: cfg.Timezone,
	})
}

func inboxKindLabel(c *ui.Context, k service.InboxKind) string {
	switch k {
	case service.InboxDecision:
		return i18n.T(c, "assistant_inbox_kind_decision")
	case service.InboxReview:
		return i18n.T(c, "assistant_inbox_kind_review")
	case service.InboxBlocked:
		return i18n.T(c, "assistant_inbox_kind_blocked")
	case service.InboxBrief:
		return i18n.T(c, "assistant_inbox_kind_brief")
	case service.InboxApproval:
		return i18n.T(c, "assistant_inbox_kind_approval")
	default:
		return string(k)
	}
}
