package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	service "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type workspaceView int

const (
	viewRecipient workspaceView = iota
	viewRecords
)

func (p *workbench) activeView() workspaceView {
	return p.view
}

type deskProposal struct {
	Project   protocol.ProjectID `json:"project"`
	Title     string             `json:"title"`
	Session   protocol.SessionID `json:"session"`
	Approval  string             `json:"approval"`
	CreatedAt int64              `json:"created_at"`
}

type projectNavRow struct {
	ProjectID protocol.ProjectID
	Name      string
	Charter   service.Charter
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

func (p *workbench) showRecords(contactKey string) {
	p.showRecordsFiltered(contactKey, recordStatusAll)
}

func (p *workbench) showRecordsFiltered(contactKey string, status recordStatusFilter) {
	p.view = viewRecords
	p.recordsFeedbackProject = protocol.ProjectID{}
	p.recordsFilterContact = strings.TrimSpace(contactKey)
	p.recordsFilterStatus = status
	p.pendingFocus = protocol.SessionID{}
	p.openedActivity = activityTarget{}
	if p.visible != nil && !p.visible() && p.services.OpenPage != nil {
		p.services.OpenPage(string(PageID))
	}
	p.reload()
	p.invalidate()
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

func (p *workbench) startChannelQR(driver string, done func(qrToken, qrURL string, err error)) context.CancelFunc {
	if !p.useNodeBoard() || p.services.Async == nil || p.services.Post == nil {
		if done != nil {
			done("", "", errors.New("assistant workspace unavailable"))
		}
		return nil
	}
	services, parentCtx := p.services, p.readContext
	if parentCtx == nil {
		parentCtx = p.ctx
	}
	reqCtx, cancel := context.WithCancel(parentCtx)
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			QRCode    string `json:"qrcode"`
			QRCodeURL string `json:"qrcode_url"`
		}](services, reqCtx, "channel_qr_start", protocol.ProjectID{}, map[string]any{"driver": driver})
		canceled := reqCtx.Err() != nil
		cancel()
		if canceled {
			return
		}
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
		cancel()
		if done != nil {
			done("", "", errors.New("assistant workspace unavailable"))
		}
		return nil
	}
	return cancel
}

func (p *workbench) pollChannelQR(driver, qrToken string, done func(status string, cfg map[string]string, err error)) context.CancelFunc {
	if !p.useNodeBoard() || p.services.Async == nil || p.services.Post == nil {
		if done != nil {
			done("", nil, errors.New("assistant workspace unavailable"))
		}
		return nil
	}
	services, parentCtx := p.services, p.readContext
	if parentCtx == nil {
		parentCtx = p.ctx
	}
	reqCtx, cancel := context.WithCancel(parentCtx)
	if !services.Async(func() {
		res, err := callNodeBoard[struct {
			Status string            `json:"status"`
			Config map[string]string `json:"config,omitempty"`
		}](services, reqCtx, "channel_qr_status", protocol.ProjectID{}, map[string]any{"driver": driver, "qrcode": qrToken})
		canceled := reqCtx.Err() != nil
		cancel()
		if canceled {
			return
		}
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
		cancel()
		if done != nil {
			done("", nil, errors.New("assistant workspace unavailable"))
		}
		return nil
	}
	return cancel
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
		_, card, err := store.PromoteTriageItem(project, id, services.Node, "", "", "", "", nil)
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

func (p *workbench) buildProjectNavRows() []projectNavRow {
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
		})
	}
	return rows
}

// defaultCharter is a project's default mode: the default Bot leads it and
// acts directly when assigned work; no brief, heartbeat or wakes.
func defaultCharter(project protocol.ProjectID) service.Charter {
	return service.Charter{Project: project, Lead: service.LeadBot, Autonomy: service.AutonomyAct}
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
