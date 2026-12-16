package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	sdklogging "github.com/sailry/sailry-harness/sdk/logging"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func (bc *boardCallCtx) callChartersAction() (json.RawMessage, []protocol.Event, error) {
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
	case "delivery_checks_save":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ExpectedRevision uint64             `json:"expected_revision"`
			Commands         *string            `json:"acceptance_commands"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.Commands == nil {
			return nil, nil, invalidCall("invalid delivery checks")
		}
		if !native.IsLocalProcessOwner(ctx) {
			return nil, nil, permissionDenied("only the local owner can configure delivery checks")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		saved, err := s.store.SaveDeliveryChecks(req.Project, *req.Commands, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))
	case "charter_save":
		var req struct {
			Project            protocol.ProjectID `json:"project"`
			ExpectedRevision   uint64             `json:"expected_revision"`
			Lead               *string            `json:"lead,omitempty"`
			Goal               string             `json:"goal,omitempty"`
			Autonomy           assistant.Autonomy `json:"autonomy,omitempty"`
			AcceptanceCommands *string            `json:"acceptance_commands"`
			DailyWakeLimit     *int               `json:"daily_wake_limit,omitempty"`
			// ExecutorModel is kept when absent; null or an empty provider or
			// model clears it.
			ExecutorModel json.RawMessage `json:"executor_model,omitempty"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) {
			return nil, nil, invalidCall("invalid charter_save payload")
		}
		var executorModel *protocol.RoleModel
		executorModelSet := len(req.ExecutorModel) > 0
		if executorModelSet {
			if err := json.Unmarshal(req.ExecutorModel, &executorModel); err != nil {
				return nil, nil, invalidCall("invalid charter executor_model")
			}
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dailyWakeLimit := 0
		var existingCharter assistant.Charter
		var hasExisting bool
		if req.ExpectedRevision > 0 {
			if existing, ok, readErr := s.store.ReadProjectSettings(req.Project); readErr == nil && ok {
				existingCharter, hasExisting = existing, true
			}
		}
		lead := assistant.LeadBot
		if req.Lead != nil {
			if value := strings.TrimSpace(*req.Lead); value != "" {
				lead = value
			}
		} else if hasExisting {
			lead = existingCharter.Lead
		}
		if lead != assistant.LeadBot {
			if !strings.HasPrefix(lead, "team:") && !strings.HasPrefix(lead, "role:") {
				return nil, nil, invalidCall("select a group or Bot to lead the project")
			}
			previousLead := ""
			if req.Lead == nil && hasExisting {
				previousLead = existingCharter.Lead
			}
			if err := validateOwnerCatalog(ctx, host, lead, previousLead); err != nil {
				return nil, nil, err
			}
		}
		if !executorModelSet && hasExisting {
			executorModel = existingCharter.ExecutorModel
		}
		if req.DailyWakeLimit != nil {
			dailyWakeLimit = *req.DailyWakeLimit
		} else if hasExisting {
			dailyWakeLimit = existingCharter.DailyWakeLimit
		}
		var minOrder uint64
		if req.ExpectedRevision == 0 || (hasExisting && existingCharter.Lead != lead) {
			watermark, wmErr := host.SessionCreationWatermark(ctx)
			if wmErr != nil {
				return nil, nil, wmErr
			}
			minOrder = watermark
			if hasExisting && existingCharter.Session != (protocol.SessionID{}) {
				if prevSess, sessErr := host.ReadSession(ctx, existingCharter.Session); sessErr == nil && prevSess.CreationOrder > minOrder {
					minOrder = prevSess.CreationOrder
				}
			}
		}
		commands := existingCharter.AcceptanceCommands
		if req.AcceptanceCommands != nil && commands != *req.AcceptanceCommands {
			if !native.IsLocalProcessOwner(ctx) {
				return nil, nil, permissionDenied("only the local owner can configure delivery checks")
			}
			commands = *req.AcceptanceCommands
		}
		saved, err := s.store.SaveCharter(assistant.Charter{
			AcceptanceCommands:   commands,
			Project:              req.Project,
			Lead:                 lead,
			LeadChangedAt:        nowOrWall(host).UnixMilli(),
			LeadMinCreationOrder: minOrder,
			Goal:                 req.Goal,
			Autonomy:             req.Autonomy,
			DailyWakeLimit:       dailyWakeLimit,
			ExecutorModel:        executorModel,
		}, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "charter_bind_session":
		var req struct {
			Project protocol.ProjectID `json:"project"`
			Session protocol.SessionID `json:"session"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.Session == (protocol.SessionID{}) {
			return nil, nil, invalidCall("invalid charter_bind_session payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		charter, found, err := s.store.ReadCharter(req.Project)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if !found {
			return nil, nil, mapStoreErr(assistant.ErrCharterNotFound)
		}
		sess, err := host.ReadSession(ctx, req.Session)
		if err != nil {
			return nil, nil, err
		}
		if charter.Session == req.Session {
			if err := sessionMatchesBoundCharter(sess, charter); err != nil {
				return nil, nil, err
			}
		} else {
			if err := sessionEligibleForCharterBind(sess, charter); err != nil {
				return nil, nil, err
			}
		}
		saved, err := s.store.BindCharterSession(req.Project, req.Session, charter.LeadGeneration)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		return encodeJSON(saved, changedEvents(true))

	case "charter_delete":
		var req struct {
			Project          protocol.ProjectID `json:"project"`
			ExpectedRevision uint64             `json:"expected_revision"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil || req.Project == (protocol.ProjectID{}) || req.ExpectedRevision == 0 {
			return nil, nil, invalidCall("invalid charter_delete payload")
		}
		if err := requireProject(req.Project, true); err != nil {
			return nil, nil, err
		}
		dismissed, err := s.store.DeleteCharterDismissed(req.Project, req.ExpectedRevision)
		if err != nil {
			return nil, nil, mapStoreErr(err)
		}
		if len(dismissed) > 0 {
			resolveInboxNotices(ctx, host, dismissed...)
		}
		if rmErr := removeNeedsInputSchedulesForProject(ctx, host, req.Project); rmErr != nil {
			sdklogging.Warn("tasks", "remove_charter_schedules", sdklogging.ErrorDetail(rmErr))
		}
		return encodeJSON(struct {
			Deleted bool `json:"deleted"`
		}{true}, changedEvents(true))

	case "set_contact_permission":
		if !user.Local || projectScoped {
			return nil, nil, permissionDenied("only the local owner can change dispatched session permissions")
		}
		var req struct {
			Target     string              `json:"target"`
			Permission protocol.Permission `json:"permission"`
		}
		if err := json.Unmarshal(call.Input, &req); err != nil {
			return nil, nil, invalidCall("invalid set_contact_permission payload")
		}
		if !assistant.ValidContactPermissionTarget(req.Target) {
			return nil, nil, invalidCall("invalid contact permission target")
		}
		switch req.Permission {
		case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
		case protocol.PermissionProject:
			req.Permission = protocol.PermissionSmart
		default:
			return nil, nil, invalidCall("invalid contact permission")
		}
		return nil, nil, invalidCall("update the contact permission in Bot or Group settings")

	default:
		return nil, nil, invalidCall(fmt.Sprintf("unsupported assistant action %q", call.Action))
	}
}

func normalizeBotPermission(perm protocol.Permission) protocol.Permission {
	switch perm {
	case protocol.PermissionAsk, protocol.PermissionSmart, protocol.PermissionFull:
		return perm
	default:
		return protocol.PermissionAsk
	}
}

func (s *BoardService) resolveContactPermission(host native.Host, target string) protocol.Permission {
	perm, _ := readTaskContactPermission(context.Background(), host, target)
	return perm // Dispatch defaults to Ask when no authority is available.
}

func readTaskContactPermission(ctx context.Context, host native.Host, target string) (protocol.Permission, error) {
	if target == assistant.LeadBot {
		target = "bot:" + bot.DefaultBotID
	}
	key := bot.NormalizeContactKey(target)
	if host == nil || key == "" {
		return protocol.PermissionAsk, permissionDenied("invalid task permission authority")
	}
	authority, ok := native.ServiceFor(host, bot.ModuleID)
	if !ok || authority == nil {
		return protocol.PermissionAsk, permissionDenied("task permission authority is unavailable")
	}
	// The scalar SDK getter returns Smart on storage failures. Only a readable
	// authority snapshot can distinguish an unset preference from loss of authority.
	raw, err := authority.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "get_state", ReadOnly: true})
	var state struct {
		Permissions map[string]protocol.Permission `json:"contact_permissions"`
	}
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Permissions == nil {
		return protocol.PermissionAsk, permissionDenied("task permission authority is unavailable")
	}
	if perm, ok := state.Permissions[key]; ok {
		if normalizeBotPermission(perm) != perm {
			return protocol.PermissionAsk, permissionDenied("invalid task execution permission")
		}
		return perm, nil
	}
	return protocol.PermissionSmart, nil
}

func (s *BoardService) executorPermissionForContact(host native.Host, target string) func(protocol.ProjectID) *protocol.Permission {
	if s == nil || s.store == nil {
		return nil
	}
	return func(protocol.ProjectID) *protocol.Permission {
		perm := s.resolveContactPermission(host, target)
		return &perm
	}
}

// resolveOwnerCatalog normalizes a work item owner supplied by a tool call:
// it preserves "self" as the canonical local human owner, accepts canonical
// "role:<uuid>" / "team:<uuid>", bare role/team UUIDs, or unambiguous
// case-insensitive display names while respecting Bot/Squad desk scope.
func resolveOwnerCatalog(ctx context.Context, host native.Host, inv *native.AgentInvocation, raw string) (string, error) {
	owner := strings.TrimSpace(raw)
	if owner == "" {
		return "", nil
	}
	if strings.EqualFold(owner, "self") {
		return "self", nil
	}
	roles, err := host.ListRoles(ctx)
	if err != nil {
		return "", err
	}
	teams, err := host.ListTeams(ctx)
	if err != nil {
		return "", err
	}
	inDeskScope := func(candidate string) error {
		if inv == nil || inv.Session.Association == nil {
			return nil
		}
		assoc := inv.Session.Association
		switch assoc.Kind {
		case assistant.BotDeskAssociation:
			if candidate != "role:"+assoc.ID {
				return permissionDenied("this Bot can only assign work to itself or the owner")
			}
		case assistant.SquadDeskAssociation:
			if candidate == "team:"+assoc.ID {
				return nil
			}
			for _, t := range teams {
				if t.ID.String() != assoc.ID {
					continue
				}
				for _, mid := range t.Members {
					if candidate == "role:"+mid.String() {
						return nil
					}
				}
				break
			}
			return permissionDenied("group triage items can only be assigned to this group, its members, or the owner")
		}
		return nil
	}
	if strings.HasPrefix(owner, "role:") || strings.HasPrefix(owner, "team:") {
		if err := validateOwnerCatalog(ctx, host, owner, ""); err != nil {
			return "", err
		}
		if err := inDeskScope(owner); err != nil {
			return "", err
		}
		return owner, nil
	}
	// Bare UUID lookup across roles and teams.
	for _, r := range roles {
		if r.ID.String() == owner {
			cand := "role:" + r.ID.String()
			if err := inDeskScope(cand); err != nil {
				return "", err
			}
			return cand, nil
		}
	}
	for _, t := range teams {
		if t.ID.String() == owner {
			cand := "team:" + t.ID.String()
			if err := inDeskScope(cand); err != nil {
				return "", err
			}
			return cand, nil
		}
	}
	matchName := func(candidate, target string) bool {
		name := strings.TrimSpace(target)
		if strings.EqualFold(name, candidate) {
			return true
		}
		if stripped, hasAt := strings.CutPrefix(candidate, "@"); hasAt {
			stripped = strings.TrimSpace(stripped)
			return stripped != "" && strings.EqualFold(name, stripped)
		}
		return false
	}
	// Restrict name resolution to the active desk's scope when in a Bot or Squad desk.
	if inv != nil && inv.Session.Association != nil {
		assoc := inv.Session.Association
		switch assoc.Kind {
		case assistant.BotDeskAssociation:
			for _, r := range roles {
				if r.ID.String() == assoc.ID && matchName(owner, r.Name) {
					return "role:" + r.ID.String(), nil
				}
			}
			return "", invalidCall("invalid work item owner")
		case assistant.SquadDeskAssociation:
			roleByID := make(map[protocol.RoleID]protocol.RoleProfile, len(roles))
			for _, r := range roles {
				roleByID[r.ID] = r
			}
			var matches []string
			for _, t := range teams {
				if t.ID.String() != assoc.ID {
					continue
				}
				if matchName(owner, t.Name) {
					matches = append(matches, "team:"+t.ID.String())
				}
				for _, mid := range t.Members {
					if r, ok := roleByID[mid]; ok && matchName(owner, r.Name) {
						matches = append(matches, "role:"+r.ID.String())
					}
				}
				break
			}
			if len(matches) == 1 {
				return matches[0], nil
			}
			if len(matches) > 1 {
				return "", invalidCall("ambiguous work item owner; pass the exact role:<id> or team:<id>")
			}
			return "", invalidCall("invalid work item owner")
		}
	}
	var matches []string
	for _, r := range roles {
		if matchName(owner, r.Name) {
			matches = append(matches, "role:"+r.ID.String())
		}
	}
	for _, t := range teams {
		if matchName(owner, t.Name) {
			matches = append(matches, "team:"+t.ID.String())
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return "", invalidCall("ambiguous work item owner; pass the exact role:<id> or team:<id>")
	}
	return "", invalidCall("invalid work item owner")
}

func validateOwnerCatalog(ctx context.Context, host native.Host, owner, previous string) error {
	owner = strings.TrimSpace(owner)
	if owner == "" || owner == "self" || owner == previous {
		return nil
	}
	kind, id, ok := strings.Cut(owner, ":")
	if !ok || id == "" {
		return invalidCall("invalid work item owner")
	}
	switch kind {
	case "team":
		if owner == assistant.LeadDefaultGroup {
			roles, err := host.ListRoles(ctx)
			if err != nil {
				return err
			}
			if len(roles) == 0 {
				return invalidCall("default group has no members")
			}
			return nil
		}
		teams, err := host.ListTeams(ctx)
		if err != nil {
			return err
		}
		for _, t := range teams {
			if t.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected team owner is unavailable")
	case "role":
		roles, err := host.ListRoles(ctx)
		if err != nil {
			return err
		}
		for _, r := range roles {
			if r.ID.String() == id {
				return nil
			}
		}
		return invalidCall("selected role owner is unavailable")
	default:
		return invalidCall("invalid work item owner")
	}
}
