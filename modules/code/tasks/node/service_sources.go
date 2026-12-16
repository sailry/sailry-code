package tasksnode

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (bc *boardCallCtx) callSourcesAction() (json.RawMessage, []protocol.Event, error) {
	s := bc.s
	ctx := bc.ctx
	host := bc.host
	user := bc.user
	allowed := bc.allowed
	nodeID := bc.nodeID
	pinnedProject := bc.pinnedProject
	projectScoped := bc.projectScoped
	requestID := bc.requestID
	call := bc.call
	_, _, _, _, _, _, _, _, _, _ = s, ctx, host, user, allowed, nodeID, pinnedProject, projectScoped, requestID, call
	changedEvents := bc.changedEvents
	requireProject := bc.requireProject
	requireItemProject := bc.requireItemProject
	requireItemAccess := bc.requireItemAccess
	projectVisible := bc.projectVisible
	requireFeedbackSource := bc.requireFeedbackSource
	inboxVisible := bc.inboxVisible
	requireInboxAccess := bc.requireInboxAccess
	historyBots := bc.historyBots
	_, _, _, _, _, _, _, _, _ = changedEvents, requireProject, requireItemProject, requireItemAccess, projectVisible, requireFeedbackSource, inboxVisible, requireInboxAccess, historyBots

	switch call.Action {
	case "source_accounts":
		if !user.Local {
			return nil, nil, permissionDenied("connector accounts are restricted to the local user")
		}
		accounts, err := host.ListConnectorAccounts(ctx)
		if err != nil {
			return nil, nil, err
		}
		if accounts == nil {
			accounts = []native.ConnectorAccountSummary{}
		}
		packages, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
		if err != nil {
			return nil, nil, err
		}
		if packages == nil {
			packages = []string{}
		}
		return encodeJSON(struct {
			Accounts []native.ConnectorAccountSummary `json:"accounts"`
			Packages []string                         `json:"packages"`
		}{accounts, packages}, nil)

	case "source_plugins":
		if !user.Local {
			return nil, nil, permissionDenied("work source plugins are restricted to the local user")
		}
		var plugins []native.WorkSourcePlugin
		var statuses []native.PluginWebSocketStatus
		if wsHost, ok := host.(native.WorkSourcePluginHost); ok {
			var err error
			plugins, err = wsHost.EnabledWorkSourcePlugins(ctx)
			if err != nil {
				return nil, nil, err
			}
			statuses = wsHost.PluginWebSocketStatuses()
		} else {
			names, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
			if err != nil {
				return nil, nil, err
			}
			ownerNames, _ := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
			for _, name := range names {
				plugins = append(plugins, native.WorkSourcePlugin{
					Package:           name,
					AllowOwnerCommand: slices.Contains(ownerNames, name),
				})
			}
		}
		if plugins == nil {
			plugins = []native.WorkSourcePlugin{}
		}
		if statuses == nil {
			statuses = []native.PluginWebSocketStatus{}
		}
		builtinIDs := make([]string, 0, len(assistant.ChannelDrivers))
		for _, d := range assistant.ChannelDrivers {
			builtinIDs = append(builtinIDs, d.ID)
		}
		wsStatuses := make([]sourceWSStatus, 0, len(statuses))
		for _, st := range statuses {
			wsStatuses = append(wsStatuses, sourceWSStatus{PluginWebSocketStatus: st})
		}
		return encodeJSON(struct {
			Builtin  []string                  `json:"builtin_drivers"`
			Plugins  []native.WorkSourcePlugin `json:"plugins"`
			Statuses []sourceWSStatus          `json:"statuses"`
		}{builtinIDs, plugins, wsStatuses}, nil)

	case "source_contact_list":
		if !user.Local {
			return nil, nil, permissionDenied("channel bindings are restricted to the local user")
		}
		var req struct {
			Recipient string `json:"recipient"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || strings.TrimSpace(req.Recipient) == "" {
			return nil, nil, invalidCall("invalid source_contact_list payload")
		}
		sources, err := s.store.ListContactSources(req.Recipient)
		if err != nil {
			return nil, nil, err
		}
		sources = slices.DeleteFunc(sources, func(src assistant.ProjectSource) bool { return !projectVisible(src.Project) })
		if sources == nil {
			sources = []assistant.ProjectSource{}
		}
		return encodeJSON(struct {
			Sources []assistant.ProjectSource `json:"sources"`
		}{redactClientSources(sources, user.Local)}, nil)

	case "source_webhook_url":
		var req struct {
			ID string `json:"id"`
		}
		if !user.Local || projectScoped || json.Unmarshal(call.Input, &req) != nil {
			return nil, nil, permissionDenied("local workspace required")
		}
		src, ok, err := s.store.ReadSourceByID(req.ID)
		if err != nil || !ok || src.Kind != assistant.SourceKindWebhook || !src.Enabled {
			return nil, nil, invalidCall("webhook unavailable")
		}
		if err := requireProject(src.Project, true); err != nil {
			return nil, nil, err
		}
		if err := s.syncReceiver(); err != nil {
			return nil, nil, err
		}
		return encodeJSON(s.webhookURL(src), nil)
	case "source_save":
		var req struct {
			assistant.ProjectSource
			ExpectedRevision uint64 `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid source_save payload")
		}
		var rawOpts struct {
			AllowOwnerCommands *bool `json:"allow_owner_commands"`
		}
		_ = json.Unmarshal(call.Input, &rawOpts)
		var wxOwner string
		if req.Driver == "weixin" && len(req.Config) > 0 {
			wxOwner = strings.TrimSpace(req.Config["owner_external_id"])
			delete(req.Config, "owner_external_id")
		}
		if req.ExpectedRevision == 0 && wxOwner != "" && strings.TrimSpace(req.OwnerExternalID) == "" {
			req.OwnerExternalID = wxOwner
			if rawOpts.AllowOwnerCommands == nil {
				req.AllowOwnerCommands = true
			}
		}
		targetRecipient := strings.TrimSpace(req.TargetRecipient)
		if req.Kind == assistant.SourceKindFeishu {
			return nil, nil, invalidCall("select the Feishu channel driver in a group")
		}
		isLegacyChannel := func() bool {
			return strings.HasPrefix(targetRecipient, "role:") || targetRecipient == "" && (req.AllowOwnerCommands || strings.TrimSpace(req.OwnerExternalID) != "" || len(req.ExternalMembers) > 0)
		}
		if isLegacyChannel() && req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("new channel bindings require a group")
		}
		if req.Project == (protocol.ProjectID{}) && !req.WorkspaceSource() && (!req.Kind.Channel() || targetRecipient == "") {
			return nil, nil, invalidCall("invalid source_save payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		for _, pid := range req.AdditionalProjects {
			if err := requireProject(pid, true); err != nil {
				return nil, nil, err
			}
		}
		if targetRecipient != "" && !user.Local {
			return nil, nil, permissionDenied("channel bindings are restricted to the local user")
		}
		if req.ExpectedRevision > 0 {
			old, found, err := s.store.ReadSourceByID(req.ID)
			if err != nil {
				return nil, nil, err
			}
			if !found {
				return nil, nil, mapStoreErr(assistant.ErrSourceNotFound)
			}
			for _, pid := range old.AdditionalProjects {
				if err := requireProject(pid, true); err != nil {
					return nil, nil, err
				}
			}
			req.RetainChannelSecrets(old)
			if wxOwner != "" {
				curOwner := strings.TrimSpace(req.OwnerExternalID)
				if curOwner == "" || curOwner == strings.TrimSpace(old.OwnerExternalID) {
					req.OwnerExternalID = wxOwner
				}
			}
			if isLegacyChannel() && (old.TargetRecipient != targetRecipient || targetRecipient == "" && !old.AllowOwnerCommands && old.OwnerExternalID == "" && len(old.ExternalMembers) == 0) {
				return nil, nil, invalidCall("new channel bindings require a group")
			}
			if (old.TargetRecipient != "" || old.Project != req.Project) && !user.Local {
				return nil, nil, permissionDenied("channel bindings are restricted to the local user")
			}
			if old.Project != req.Project {
				if err := requireProject(old.Project, true); err != nil {
					return nil, nil, err
				}
			}
		}
		if targetRecipient != "" {
			switch {
			case strings.HasPrefix(targetRecipient, "role:"):
				roleIDText := strings.TrimSpace(strings.TrimPrefix(targetRecipient, "role:"))
				var roleID protocol.RoleID
				if err := roleID.UnmarshalText([]byte(roleIDText)); err != nil {
					return nil, nil, invalidCall("invalid target bot ID")
				}
				roles, err := host.ListRoles(ctx)
				if err != nil {
					return nil, nil, err
				}
				if !slices.ContainsFunc(roles, func(r protocol.RoleProfile) bool { return r.ID == roleID }) {
					return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "selected target bot does not exist"}
				}
			case strings.HasPrefix(targetRecipient, "team:"):
				teamIDText := strings.TrimSpace(strings.TrimPrefix(targetRecipient, "team:"))
				var teamID protocol.TeamID
				if err := teamID.UnmarshalText([]byte(teamIDText)); err != nil {
					return nil, nil, invalidCall("invalid target group ID")
				}
				teams, err := host.ListTeams(ctx)
				if err != nil {
					return nil, nil, err
				}
				if !slices.ContainsFunc(teams, func(t protocol.TeamProfile) bool { return t.ID == teamID }) {
					return nil, nil, &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "selected target group does not exist"}
				}
			default:
				return nil, nil, invalidCall("target_recipient must start with role: or team:")
			}
		}
		if req.Kind == assistant.SourceKindPlugin && (req.Enabled || req.ExpectedRevision == 0) {
			packages, err := host.EnabledPackageNamesForAction(ctx, sourcePackageAction)
			if err != nil {
				return nil, nil, err
			}
			if !slices.Contains(packages, req.PackageID) {
				return nil, nil, invalidCall("select an enabled plugin with the work.sources action")
			}
			if req.AllowOwnerCommands {
				ownerPackages, err := host.EnabledPackageNamesForAction(ctx, sourceOwnerCommandAction)
				if err != nil {
					return nil, nil, err
				}
				if !slices.Contains(ownerPackages, req.PackageID) {
					return nil, nil, invalidCall("selected plugin does not grant work.sources.owner_command")
				}
			}
		}
		if req.Kind.Polled() && (req.Account != (protocol.ConnectorAccountID{}) || req.Kind != assistant.SourceKindRSSFeed) && (req.Enabled || req.ExpectedRevision == 0 || req.Kind == assistant.SourceKindRSSFeed) {
			accounts, err := host.ListConnectorAccounts(ctx)
			if err != nil {
				return nil, nil, err
			}
			var found *native.ConnectorAccountSummary
			for i := range accounts {
				if accounts[i].ID == req.Account {
					found = &accounts[i]
					break
				}
			}
			if found == nil {
				return nil, nil, invalidCall("selected connector account is unavailable")
			}
			if req.Kind == assistant.SourceKindRSSFeed && !assistant.FeedAccountAllowsURL(req.FeedURL, found.AllowedHosts) {
				return nil, nil, invalidCall("feed URL must match the connector account host")
			}
			if !connectorAccountMatchesSource(*found, req.Kind) {
				return nil, nil, invalidCall("selected connector account does not match source kind")
			}
		}
		if req.SubscriptionContact != "" {
			if !req.TaskSource() {
				return nil, nil, invalidCall("a task source is required")
			}
			if err := validateOwnerCatalog(ctx, host, req.SubscriptionContact, ""); err != nil {
				return nil, nil, err
			}
		}
		req.TargetRecipient = targetRecipient
		if req.Kind == assistant.SourceKindWebhook && req.Enabled {
			s.webhooks.mu.Lock()
			err := s.listenWebhookLocked()
			s.webhooks.mu.Unlock()
			if err != nil {
				return nil, nil, err
			}
		}
		saved, err := s.store.SaveProjectSource(req.ProjectSource, req.ExpectedRevision)
		if req.Kind == assistant.SourceKindWebhook {
			if e := s.syncReceiver(); e != nil && err == nil {
				return nil, nil, e
			}
		}
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if saved.Kind.Polled() {
			if err := bc.syncSubscriptionSchedule(saved.Project); err != nil {
				sdklogging.Warn("tasks", "schedule_subscription", sdklogging.ErrorDetail(err))
				if activeSubscription(saved) {
					updated, writeErr := s.store.SetProjectSourceError(saved.Project, saved.ID, sourceScheduleProblem)
					if writeErr != nil {
						return nil, nil, mapStoreErr(writeErr)
					}
					saved = updated
				}
			}
		}
		return encodeJSON(redactClientSource(saved, user.Local), changedEvents(true))

	case "source_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ID               string             `json:"id"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || strings.TrimSpace(req.ID) == "" || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid source_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		src, exists, err := s.store.ReadSourceByID(req.ID)
		if err != nil {
			return nil, nil, err
		}
		if !exists || src.Project != req.Project {
			return nil, nil, mapStoreErr(assistant.ErrSourceNotFound)
		}
		for _, pid := range src.AdditionalProjects {
			if err := requireProject(pid, true); err != nil {
				return nil, nil, err
			}
		}
		if err := s.store.DeleteProjectSource(req.Project, req.ID, req.ExpectedRevision); err != nil {
			return nil, nil, mapStoreErr(err)
		}
		s.deleteSourcePollLock(req.Project, req.ID)
		if src.Kind == assistant.SourceKindWebhook {
			if err := s.syncReceiver(); err != nil {
				return nil, nil, err
			}
		}
		if src.Kind.Polled() {
			if err := bc.syncSubscriptionSchedule(req.Project); err != nil {
				sdklogging.Warn("tasks", "remove_subscription", sdklogging.ErrorDetail(err))
			}
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "source_poll_now":
		var req struct {
			Project     protocol.ProjectID `json:"project"`
			SummaryOnly bool               `json:"summary_only,omitempty"`
			SourceID    string             `json:"source_id,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) && req.SourceID == "" {
			return nil, nil, invalidCall("invalid source_poll_now payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		pollRes := pollProjectSources(ctx, host, s, req.Project, nowOrWall(host), req.SourceID)
		if scheduleErr := bc.syncSubscriptionSchedule(req.Project); scheduleErr != nil {
			if pollRes.Errors == nil {
				pollRes.Errors = map[string]string{}
			}
			pollRes.Errors["schedule"] = sourceScheduleProblem
			if req.SourceID != "" && pollRes.Polled > 0 && pollRes.Errors[req.SourceID] == "" {
				_, _ = s.store.SetProjectSourceError(req.Project, req.SourceID, sourceScheduleProblem)
			}
		}
		// Desktop reloads its paginated board after the mutation. Avoid sending the full history twice.
		if req.SummaryOnly {
			return encodeJSON(struct {
				Polled       int               `json:"polled"`
				NewOrChanged int               `json:"new_or_changed"`
				Errors       map[string]string `json:"errors,omitempty"`
			}{pollRes.Polled, len(pollRes.NewOrChanged), pollRes.Errors}, changedEvents(pollRes.Polled > 0))
		}
		sources, err := s.store.ListProjectSources(req.Project)
		if err != nil {
			return nil, nil, err
		}
		triage, err := s.store.ListTriageItems(req.Project, true)
		if err != nil {
			return nil, nil, err
		}
		if req.Project == (protocol.ProjectID{}) {
			sources = slices.DeleteFunc(sources, func(src assistant.ProjectSource) bool { return !src.WorkspaceSource() || src.ID != req.SourceID })
			triage = slices.DeleteFunc(triage, func(t assistant.TriageItem) bool { return t.Project != req.Project || t.SourceID != req.SourceID })
		}
		return encodeJSON(struct {
			Polled       int                       `json:"polled"`
			NewOrChanged int                       `json:"new_or_changed"`
			Sources      []assistant.ProjectSource `json:"sources"`
			Triage       []assistant.TriageItem    `json:"triage"`
			Errors       map[string]string         `json:"errors,omitempty"`
		}{
			Polled:       pollRes.Polled,
			NewOrChanged: len(pollRes.NewOrChanged),
			Sources:      redactClientSources(slices.DeleteFunc(sources, func(src assistant.ProjectSource) bool { return !user.Local && src.TargetRecipient != "" }), user.Local),
			Triage:       triage,
			Errors:       pollRes.Errors,
		}, changedEvents(pollRes.Polled > 0))

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

const sourceScheduleProblem = "Automatic sync unavailable. Sync manually to retry."

func (bc *boardCallCtx) syncSubscriptionSchedule(project protocol.ProjectID) error {
	return reconcileProjectPoll(bc.ctx, bc.host, bc.s.store, project)
}

func redactClientSource(src assistant.ProjectSource, local bool) assistant.ProjectSource {
	if !local {
		src.Config, src.ConfiguredSecrets, src.ExternalMembers, src.OwnerExternalID = nil, nil, nil, ""
		return src
	}
	return src.PublicChannel()
}

func redactClientSources(sources []assistant.ProjectSource, local bool) []assistant.ProjectSource {
	out := make([]assistant.ProjectSource, len(sources))
	for i, src := range sources {
		out[i] = redactClientSource(src, local)
	}
	return out
}
