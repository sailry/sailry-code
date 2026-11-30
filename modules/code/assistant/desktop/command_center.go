package desktop

import (
	"encoding/json"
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
)

func (p *workbench) activeView() workspaceView {
	if p.board {
		return viewBoard
	}
	return p.view
}

type deskProposal struct {
	Project   protocol.ProjectID `json:"project"`
	Title     string             `json:"title"`
	Session   protocol.SessionID `json:"session"`
	Approval  string             `json:"approval"`
	CreatedAt int64              `json:"created_at"`
}

func (proposal deskProposal) inboxRow(node protocol.NodeID, name string) inboxRow {
	return inboxRow{Proposal: proposal.Approval, Node: node, LiveApproval: true, WaitingKind: "approval", ProjectName: name,
		InboxItem: service.InboxItem{Kind: service.InboxApproval, Project: proposal.Project, Session: proposal.Session, Title: proposal.Title, CreatedAt: proposal.CreatedAt, State: service.InboxOpen}}
}

type inboxRow struct {
	FeedbackKey, FeedbackProvider string
	Proposal                      string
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
	ProjectID protocol.ProjectID
	Name      string
	Charter   service.Charter
	OpenInbox int
	Counts    service.LaneCounts
	Waiting   bool
}

type charterDialogRequest struct {
	seq        uint64
	project    protocol.ProjectID
	advanced   bool
	refreshing bool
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

func isProjectLeadSession(session view.Session, project protocol.ProjectID) bool {
	if session.ID == (protocol.SessionID{}) || session.Delegation != nil ||
		session.Project != nil || session.Config.Resource != nil || session.Config.Assistant != nil {
		return false
	}
	pid, ok := session.Association.ProjectLeadID()
	return ok && session.Association.Namespace == assistantNamespace && pid == project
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
	if session.Archived {
		return false
	}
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

func (p *workbench) focusLeadSession(charter service.Charter, id protocol.SessionID) {
	if id == (protocol.SessionID{}) {
		p.selectRecipient(sailry)
		return
	}
	if session, ok := p.data.sessions[id]; ok && isProjectLeadSession(session, charter.Project) {
		p.focusConversation(id)
	}
}

func (p *workbench) showInbox() {
	p.view, p.board = viewInbox, false
	p.revealed = false
	p.pendingFocus = protocol.SessionID{}
	p.openedActivity = activityTarget{}
	p.boardItem = 0
	p.reload()
	p.invalidate()
}

func (p *workbench) openProject(projectID protocol.ProjectID) {
	if projectID == (protocol.ProjectID{}) {
		return
	}
	p.showBoard()
	p.boardFilter = projectID.String()
	p.ensureDefaultCharter(projectID)
	p.invalidate()
}

func (p *workbench) ensureDefaultCharter(projectID protocol.ProjectID) {
	if projectID == (protocol.ProjectID{}) || !p.loaded || !p.projection.CanWrite || p.charterDialogReq.seq != 0 && p.charterDialogReq.project == projectID {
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
	p.saveCharter(p.services.Node, defaultCharter(projectID), 0, nil)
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

func (p *workbench) openCharterDialog(projectID protocol.ProjectID) {
	p.openCharterDialogAt(projectID, false)
}

// openCharterDialogAt opens project settings at one of its sections.
func (p *workbench) openCharterDialogAt(projectID protocol.ProjectID, advanced bool) {
	p.charterDialogSeq++
	p.charterDialogReq = charterDialogRequest{seq: p.charterDialogSeq, project: projectID, advanced: advanced, refreshing: true}
	// Read the latest project revision before seeding the editable draft.
	p.storeDirty.Store(true)
	p.invalidate()
}

func (p *workbench) closeCharterDialog(seq uint64) {
	if p.charterDialogReq.seq == seq {
		p.charterDialogReq = charterDialogRequest{}
		p.invalidate()
	}
}

func (p *workbench) openSourcesDialog(projectID protocol.ProjectID) {
	if projectID == (protocol.ProjectID{}) {
		return
	}
	// Sources live in project settings.
	p.refreshSourceAccounts()
	p.openCharterDialogAt(projectID, true)
}

type pluginLocalizedText struct {
	Default   string            `json:"label"`
	Localized map[string]string `json:"locales,omitempty"`
}

type pluginWorkSourceFieldView struct {
	Key         string               `json:"key"`
	Label       pluginLocalizedText  `json:"label"`
	Placeholder *pluginLocalizedText `json:"placeholder,omitempty"`
	Required    bool                 `json:"required,omitempty"`
	Secret      bool                 `json:"secret,omitempty"`
}

type pluginWorkSourceDeclView struct {
	Scope  string                      `json:"scope,omitempty"`
	Label  pluginLocalizedText         `json:"label"`
	Fields []pluginWorkSourceFieldView `json:"fields,omitempty"`
}

type workSourcePluginView struct {
	Package           string                    `json:"package"`
	Declaration       *pluginWorkSourceDeclView `json:"declaration,omitempty"`
	HasWebSocket      bool                      `json:"has_websocket,omitempty"`
	AllowOwnerCommand bool                      `json:"allow_owner_command,omitempty"`
}

type pluginWSStatusView struct {
	Package       string `json:"package"`
	ConnectionKey string `json:"connection_key"`
	Connected     bool   `json:"connected"`
	BotName       string `json:"bot_name,omitempty"`
	LastError     string `json:"last_error,omitempty"`
	UpdatedAt     int64  `json:"updated_at,omitempty"`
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
			Packages []string                           `json:"packages"`
		}](services, readCtx, "source_accounts", protocol.ProjectID{}, nil)
		pluginRes, pluginErr := callNodeBoard[struct {
			BuiltinDrivers []string               `json:"builtin_drivers"`
			Plugins        []workSourcePluginView `json:"plugins"`
			Statuses       []pluginWSStatusView   `json:"statuses"`
		}](services, readCtx, "source_plugins", protocol.ProjectID{}, nil)
		services.Post(func(*ui.Context) {
			if p.closed || !p.active || p.sourceAccountsGen != gen {
				return
			}
			p.sourceAccountsBusy = false
			if err == nil {
				err = pluginErr
			}
			if err != nil {
				p.sourceAccountsErr = err.Error()
			} else {
				p.sourceAccounts = res.Accounts
				p.sourcePackages = res.Packages
				p.builtinDrivers = pluginRes.BuiltinDrivers
				p.sourcePlugins = pluginRes.Plugins
				p.sourceWSStatuses = pluginRes.Statuses
				p.sourceAccountsErr = ""
			}
			p.invalidate()
		})
	}) {
		p.sourceAccountsBusy = false
	}
}

func (p *workbench) startChannelQR(driver string, done func(qrToken, qrURL string, err error)) {
	if !p.useNodeBoard() || p.services.Async == nil || p.services.Post == nil {
		if done != nil {
			done("", "", errors.New("assistant workspace unavailable"))
		}
		return
	}
	services, readCtx := p.services, p.readContext
	if readCtx == nil {
		readCtx = p.ctx
	}
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			QRCode    string `json:"qrcode"`
			QRCodeURL string `json:"qrcode_url"`
		}](services, readCtx, "channel_qr_start", protocol.ProjectID{}, map[string]any{"driver": driver})
		services.Post(func(*ui.Context) {
			if p.closed {
				return
			}
			if done != nil {
				done(res.QRCode, res.QRCodeURL, err)
			}
			p.invalidate()
		})
	}) {
		if done != nil {
			done("", "", errors.New("assistant workspace unavailable"))
		}
	}
}

func (p *workbench) pollChannelQR(driver, qrToken string, done func(status string, cfg map[string]string, err error)) {
	if !p.useNodeBoard() || p.services.Async == nil || p.services.Post == nil {
		if done != nil {
			done("", nil, errors.New("assistant workspace unavailable"))
		}
		return
	}
	services, readCtx := p.services, p.readContext
	if readCtx == nil {
		readCtx = p.ctx
	}
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			Status string            `json:"status"`
			Config map[string]string `json:"config,omitempty"`
		}](services, readCtx, "channel_qr_status", protocol.ProjectID{}, map[string]any{"driver": driver, "qrcode": qrToken})
		services.Post(func(*ui.Context) {
			if p.closed {
				return
			}
			if done != nil {
				done(res.Status, res.Config, err)
			}
			p.invalidate()
		})
	}) {
		if done != nil {
			done("", nil, errors.New("assistant workspace unavailable"))
		}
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
			input := map[string]any{
				"id":                   draft.ID,
				"name":                 draft.Name,
				"expected_revision":    expectedRev,
				"kind":                 draft.Kind,
				"target":               draft.Target,
				"package_id":           draft.PackageID,
				"driver":               draft.Driver,
				"target_recipient":     draft.TargetRecipient,
				"allow_owner_commands": draft.AllowOwnerCommands,
				"owner_external_id":    draft.OwnerExternalID,
				"config":               draft.Config,
				"external_members":     draft.ExternalMembers,
				"gitlab_project_path":  draft.GitLabProjectPath,
				"linear_team_key":      draft.LinearTeamKey,
				"linear_states":        draft.LinearStates,
				"jira_project_key":     draft.JiraProjectKey,
				"jira_jql":             draft.JiraJQL,
				"feed_url":             draft.FeedURL,
				"feishu_app_id":        draft.FeishuAppID,
				"feishu_owner":         draft.FeishuOwner,
				"enabled":              draft.Enabled,
				"owner":                draft.Owner,
				"repo":                 draft.Repo,
				"branch":               draft.Branch,
				"include_issues":       draft.IncludeIssues,
				"include_prs":          draft.IncludePRs,
				"include_ci":           draft.IncludeCI,
				"labels":               draft.Labels,
				"sentry_org":           draft.SentryOrg,
				"sentry_project":       draft.SentryProject,
				"sentry_query":         draft.SentryQuery,
				"two_way":              draft.TwoWay,
			}
			if draft.Project != (protocol.ProjectID{}) {
				input["project"] = draft.Project
			}
			if draft.Kind.Polled() && draft.Account != (protocol.ConnectorAccountID{}) {
				input["account"] = draft.Account
			}
			scope := draft.Project
			if draft.TargetRecipient != "" {
				scope = protocol.ProjectID{}
			}
			_, err := callNodeBoard[service.ProjectSource](services, ctx, "source_save", scope, input)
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
	if !p.projection.CanWrite || id == "" {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	p.runAfter(func() error {
		if useNode {
			payload := map[string]any{
				"id":                id,
				"expected_revision": expectedRev,
			}
			if project != (protocol.ProjectID{}) {
				payload["project"] = project
			}
			_, err := callNodeBoard[struct {
				Deleted bool `json:"deleted"`
			}](services, ctx, "source_delete", project, payload)
			return err
		}
		if store == nil {
			return errors.New("assistant workspace unavailable")
		}
		return store.DeleteProjectSource(project, id, expectedRev)
	}, done)
}

func (p *workbench) readTriageDetail(project protocol.ProjectID, id uint64, refresh bool, done func(service.TriageDetail, string, error)) {
	if done == nil || id == 0 {
		return
	}
	localFallback := func() service.TriageDetail {
		for _, it := range p.triage {
			if it.ID == id && (project == (protocol.ProjectID{}) || it.Project == project) {
				return service.FallbackTriageDetail(it)
			}
		}
		return service.TriageDetail{ItemID: id}
	}
	services := p.services
	if !p.useNodeBoard() || services.Async == nil || services.Post == nil {
		done(localFallback(), "", nil)
		return
	}
	readCtx := p.readContext
	fallback := localFallback()
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			Detail  service.TriageDetail `json:"detail"`
			Warning string               `json:"warning,omitempty"`
		}](services, readCtx, "triage_detail", project, map[string]any{
			"project": project,
			"id":      id,
			"refresh": refresh,
		})
		services.Post(func(*ui.Context) {
			if p.closed || !p.active {
				return
			}
			if err != nil {
				done(fallback, err.Error(), nil)
			} else {
				done(res.Detail, res.Warning, nil)
			}
			p.invalidate()
		})
	}) {
		done(fallback, "", nil)
	}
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

// dismissTriageItems dismisses the listed open feedback, one call per project.
func (p *workbench) dismissTriageItems(items []service.TriageItem, done func(int, error)) {
	if !p.projection.CanWrite || len(items) == 0 {
		if done != nil {
			done(0, errors.New("assistant workspace unavailable"))
		}
		return
	}
	byProject := map[protocol.ProjectID][]uint64{}
	for _, it := range items {
		byProject[it.Project] = append(byProject[it.Project], it.ID)
	}
	useNode, services, store, ctx := p.useNodeBoard(), p.services, p.store, p.ctx
	dismissed := 0
	p.runAfter(func() error {
		for project, ids := range byProject {
			if useNode {
				res, err := callNodeBoard[struct {
					Dismissed int `json:"dismissed"`
				}](services, ctx, "triage_dismiss_open", project, map[string]any{"project": project, "ids": ids})
				if err != nil {
					return err
				}
				dismissed += res.Dismissed
				continue
			}
			if store == nil {
				return errors.New("assistant workspace unavailable")
			}
			closed, err := store.DismissOpenTriageItems(project, ids)
			if err != nil {
				return err
			}
			dismissed += len(closed)
		}
		return nil
	}, func(err error) {
		if done != nil {
			done(dismissed, err)
		}
	})
}

// handoffTriageItem asks the project's lead to judge one open feedback item;
// its conclusion comes back to the lead's chat.
func (p *workbench) handoffTriageItem(project protocol.ProjectID, id uint64, done func(error)) {
	if !p.projection.CanWrite || !p.useNodeBoard() || project == (protocol.ProjectID{}) || id == 0 {
		if done != nil {
			done(errors.New("node connection required to hand feedback to its lead"))
		}
		return
	}
	services, ctx, locale := p.services, p.ctx, p.locale
	p.runAfter(func() error {
		payload := map[string]any{"project": project, "id": id}
		if locale != "" {
			payload["locale"] = locale
		}
		_, err := callNodeBoard[json.RawMessage](services, ctx, "triage_handoff", project, payload)
		return err
	}, done)
}

func (p *workbench) saveCharter(node protocol.NodeID, draft service.Charter, expectedRev uint64, done func(error)) {
	if node != p.services.Node || !p.projection.CanWrite {
		if done != nil {
			done(errors.New("assistant workspace unavailable"))
		}
		return
	}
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
			p.invalidate()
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
	if row.Proposal != "" {
		if row.remote() && row.Node != p.services.Node {
			p.switchHost(row.Node, func() { p.pendingDeskSession = row.Session })
		} else {
			p.openSession(p.services.Node, row.Session)
		}
		return
	}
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

var errInboxDecisionUnavailable = errors.New("Sailry is unavailable to receive this reply")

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

// A first inbox reply can precede the first saved composer selection.
// Leave existing Node defaults authoritative; otherwise start with the
// execution host's enabled provider and its default model.
func firstSailryConfig(services view.Services) *protocol.SessionConfig {
	if services.Snapshot == nil {
		return nil
	}
	snap, ok := services.Snapshot(services.Node)
	if !ok || snap == nil || snap.Defaults.Config != nil {
		return nil
	}
	for _, provider := range snap.Providers {
		if !provider.Enabled || len(provider.Models) == 0 || provider.Credential != nil && provider.Credential.Node != services.Node {
			continue
		}
		model := provider.Models[0]
		for _, candidate := range provider.Models {
			if candidate.ID == provider.DefaultModel {
				model = candidate
				break
			}
		}
		return &protocol.SessionConfig{Provider: provider.ID, Model: model.ID, Effort: model.DefaultEffort,
			Permission: protocol.PermissionAsk, Mode: protocol.WorkModeCode, Credential: provider.Credential,
			Options: map[string]map[string]json.RawMessage{}}
	}
	return nil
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
		sess, exists := p.conversationSession(p.scopeFor(sailry))
		input := protocol.DefaultConversationInput()
		input.Text = option
		if !exists || sess.ID != row.Session {
			input.Text = strings.TrimSpace(contextualReply)
			if input.Text == "" {
				input.Text = formatDecisionOptionContext(nil, row.Title, option)
			}
		}
		var cmd protocol.Command
		if exists {
			var err error
			cmd, err = nodeCommand("submit_turn", map[string]any{
				"session": sess.ID, "expected_revision": sess.Revision, "message": input,
			})
			if err != nil {
				if done != nil {
					done(err)
				}
				return
			}
		} else {
			start := protocol.DefaultConversationStart()
			start.Execution = protocol.ConversationExecutionModel
			start.Title, start.Config = "Sailry", firstSailryConfig(services)
			start.Association = &view.ConversationAssociation{Namespace: assistantNamespace, Kind: view.GroupChatAssociationKind, ID: sailry}
			start.Message = input
			cmd = protocol.Command{Kind: "start_session", Data: &start}
		}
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
			req := services.Prepare(cmd)
			_, err := services.Execute(ctx, req)
			if err != nil && services.Resolve != nil {
				result, readErr := services.Resolve(ctx, req)
				switch {
				case readErr == nil && result.State == "applied":
					return nil
				case readErr != nil || result.State != "failed" && result.State != "absent":
					return fmt.Errorf("reply outcome is unconfirmed for request %s: %w", req.ID, err)
				}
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

func pendingInboxCount(rows []inboxRow) int {
	count := 0
	for _, row := range rows {
		if row.Kind != service.InboxBrief {
			count++
		}
	}
	return count
}

func (p *workbench) buildCommandCenterInbox() []inboxRow {
	var out []inboxRow
	proposed := make(map[protocol.SessionID]bool)
	for _, proposal := range p.proposals {
		if proposal.Approval == "" || proposal.Session == (protocol.SessionID{}) {
			continue
		}
		proposed[proposal.Session] = true
		out = append(out, proposal.inboxRow(protocol.NodeID{}, p.projectNameFor(proposal.Project)))
	}
	// Live approvals are read from the current conversation on this host.
	if p.data.connected {
		addApproval := func(s view.Session, project protocol.ProjectID, name string) {
			if proposed[s.ID] || s.Activity.Waiting == nil || string(*s.Activity.Waiting) != "approval" {
				return
			}
			title := strings.TrimSpace(s.Activity.Title)
			if title == "" {
				title = name
			}
			var at int64
			if s.Activity.Run != nil && s.Activity.Run.StartedMs != nil {
				at = *s.Activity.Run.StartedMs
			}
			out = append(out, inboxRow{
				InboxItem:    service.InboxItem{Kind: service.InboxApproval, Project: project, Session: s.ID, Title: title, State: service.InboxOpen, CreatedAt: at},
				LiveApproval: true, ProjectName: p.projectNameFor(project), WaitingKind: "approval",
			})
		}
		for _, contact := range p.data.recipients {
			if current, ok := p.conversationSession(p.scopeFor(contact.Key)); ok {
				addApproval(current, protocol.ProjectID{}, contact.Name)
			}
		}
		for _, charter := range p.charters {
			if current, ok := p.leadSessionFor(charter); ok {
				addApproval(current, charter.Project, p.projectNameFor(charter.Project))
			}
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
	for _, issue := range p.triage {
		if issue.Status == service.TriageOpen {
			inboxByProject[issue.Project]++
		}
	}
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
		rows = append(rows, projectNavRow{
			ProjectID: project.id,
			Name:      name,
			Charter:   charter,
			OpenInbox: inboxByProject[project.id],
			Counts:    countsByProject[project.id],
			Waiting:   waitingByProject[project.id],
		})
	}
	return rows
}

// defaultCharter is a project's default mode: the default Bot leads it and
// proposes before it dispatches; no brief, heartbeat or wakes.
func defaultCharter(project protocol.ProjectID) service.Charter {
	return service.Charter{Project: project, Lead: service.LeadBot, Autonomy: service.AutonomyPropose}
}

func (p *workbench) projectActivityHistory(s screen) *recipientInfo {
	info := &recipientInfo{}
	byID := make(map[uint64]service.Item, len(s.ProjectItems))
	var key strings.Builder
	key.WriteString(s.Host.String())
	for _, item := range s.ProjectItems {
		byID[item.ID] = item
		info.taskIDs = append(info.taskIDs, item.ID)
		fmt.Fprintf(&key, "|%d:%d", item.ID, item.Revision)
	}
	info.historyKey = key.String()
	if p.inspectorHistoryKey == info.historyKey {
		for _, record := range p.inspectorHistory {
			if item, found := byID[record.ItemID]; found {
				info.Timeline = append(info.Timeline, inspectorEvent{Item: item, Record: record})
			}
		}
	}
	return info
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

func heartbeatIntervalLabel(c *ui.Context, minutes int) string {
	if minutes <= 0 {
		return i18n.T(c, "assistant_heartbeat_off")
	}
	if minutes%60 == 0 {
		return i18n.T(c, "assistant_heartbeat_hours", "count", fmt.Sprint(minutes/60))
	}
	return i18n.T(c, "assistant_heartbeat_minutes", "count", fmt.Sprint(minutes))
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
