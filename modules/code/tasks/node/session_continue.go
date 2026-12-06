package tasksnode

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const (
	sessionReuseMaxTokens       uint64 = 100_000
	sessionReuseMaxContextPct   uint64 = 40
	defaultHandoffContextWindow uint32 = 200_000
)

type continueTaskRequest struct {
	Message  string
	Role     *protocol.RoleReference
	Mode     protocol.WorkMode
	Worktree protocol.WorktreeID
}

type continueTaskResult struct {
	Item          assistant.Item
	Session       protocol.SessionID
	ReusedSession bool
	Steered       bool
	Turn          protocol.TurnID
	Worktree      protocol.WorktreeID
}

type validatedContinuePlan struct {
	profile      *protocol.RoleProfile
	roleRef      protocol.RoleReference
	stats        native.SessionContextStats
	newOwner     string
	newExecutor  string
	permission   protocol.Permission
	steerRunning bool
}

func shouldReuseSessionForContinue(stats native.SessionContextStats, targetWindow uint32, sameNode bool) bool {
	if !sameNode || stats.Archived || stats.Compacted {
		return false
	}
	w := targetWindow
	if w == 0 {
		w = stats.ContextLimit
	}
	if w == 0 {
		w = defaultHandoffContextWindow
	}
	limit := min(sessionReuseMaxTokens, uint64(w)*sessionReuseMaxContextPct/100)
	return stats.ContextTokens <= limit
}

func parseOptionalWorkMode(ctx context.Context, host native.Host, raw string) (protocol.WorkMode, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	switch mode := protocol.WorkMode(trimmed); mode {
	case protocol.WorkModePlan, protocol.WorkModeCode, protocol.WorkModeFlagship:
		return mode, nil
	}
	pkgName, modeID, ok := strings.Cut(trimmed, "/")
	if ok && pkgName != "" && modeID != "" {
		if modeHost, hasModes := host.(native.ConversationModeHost); hasModes && modeHost != nil {
			if list, err := modeHost.ListConversationModes(ctx); err == nil {
				for _, m := range list {
					if strings.EqualFold(strings.TrimSpace(m.Key), trimmed) {
						return protocol.WorkMode(strings.TrimSpace(m.Key)), nil
					}
				}
				return "", invalidCall(fmt.Sprintf("unsupported mode %q (not a registered conversation mode)", trimmed))
			}
		}
		return protocol.WorkMode(trimmed), nil
	}
	return "", invalidCall(fmt.Sprintf("unsupported mode %q (expected plan, code, flagship, or a registered plugin mode)", trimmed))
}

type projectTaskSessionHandoffHost interface {
	ReadRoleContextWindowInTeam(ctx context.Context, role protocol.RoleReference, team *protocol.TeamID) (uint32, error)
	RebindProjectTaskWorkSession(ctx context.Context, previousSession, nextSession protocol.SessionID, role *protocol.RoleReference, worktree protocol.WorktreeID) error
}

func parseSourceGroupTeamID(sourceGroup string) *protocol.TeamID {
	raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(sourceGroup), "team:"))
	if raw == "" {
		return nil
	}
	var id protocol.TeamID
	if id.UnmarshalText([]byte(raw)) != nil || id == (protocol.TeamID{}) {
		return nil
	}
	return &id
}

func parseOptionalWorktreeID(raw string) (protocol.WorktreeID, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return protocol.WorktreeID{}, nil
	}
	id, err := protocol.ParseWorktreeID(trimmed)
	if err != nil || id == (protocol.WorktreeID{}) {
		return protocol.WorktreeID{}, invalidCall("invalid worktree ID")
	}
	return id, nil
}

func findRoleByID(ctx context.Context, host native.Host, id protocol.RoleID) (*protocol.RoleProfile, error) {
	roles, err := host.ListRoles(ctx)
	if err != nil {
		return nil, err
	}
	for i := range roles {
		if roles[i].ID == id {
			return &roles[i], nil
		}
	}
	return nil, nil
}

// resolveTaskSwitchRole validates a requested Bot role switch using the exact
// same Bot assignment rules as dispatch_project_task.
func resolveTaskSwitchRole(ctx context.Context, host native.Host, inv *native.AgentInvocation, requested *protocol.RoleReference) (*protocol.RoleProfile, protocol.RoleReference, error) {
	if requested == nil {
		return nil, protocol.RoleReference{}, nil
	}
	if requested.ID == (protocol.RoleID{}) {
		return nil, protocol.RoleReference{}, invalidCall("role.id is required")
	}
	found, err := findRoleByID(ctx, host, requested.ID)
	if err != nil {
		return nil, protocol.RoleReference{}, err
	}
	if found == nil {
		return nil, protocol.RoleReference{}, invalidCall("requested role does not exist")
	}
	if requested.Revision != 0 && found.Revision != requested.Revision {
		return nil, protocol.RoleReference{}, &protocol.Fault{Code: protocol.ErrorCodeRevisionConflict, Message: "requested role revision is stale"}
	}
	resolved := protocol.RoleReference{ID: found.ID, Revision: found.Revision}

	if inv != nil && inv.Session.Association != nil {
		if codeContact(inv.Session.Association) && inv.Session.Association.Kind == assistant.BotDeskAssociation {
			if inv.Turn.Roles.SelectedRole != (protocol.RoleID{}) && inv.Turn.Roles.SelectedRole != found.ID {
				return nil, protocol.RoleReference{}, permissionDenied("this Bot can only assign work to itself")
			}
		} else if inv.Turn.Roles.Team != nil {
			teams, err := host.ListTeams(ctx)
			if err != nil {
				return nil, protocol.RoleReference{}, err
			}
			var team *protocol.TeamProfile
			for i := range teams {
				if teams[i].ID == inv.Turn.Roles.Team.ID {
					team = &teams[i]
					break
				}
			}
			if team == nil {
				return nil, protocol.RoleReference{}, permissionDenied("group roster is unavailable")
			}
			if !slices.Contains(team.Members, found.ID) {
				return nil, protocol.RoleReference{}, permissionDenied("group tasks must target the current group or one of its members")
			}
			isLead := inv.Turn.Roles.SelectedRole == (protocol.RoleID{}) || (team.Lead != nil && inv.Turn.Roles.SelectedRole == *team.Lead)
			if !isLead && inv.Turn.Roles.SelectedRole != found.ID {
				return nil, protocol.RoleReference{}, permissionDenied("this group member can only assign work to itself")
			}
		}
	}
	return found, resolved, nil
}

func (s *BoardService) validateContinueTaskSession(ctx context.Context, host native.Host, inv *native.AgentInvocation, item assistant.Item, req continueTaskRequest) (validatedContinuePlan, error) {
	if strings.TrimSpace(req.Message) == "" {
		return validatedContinuePlan{}, invalidCall("message is required")
	}
	if len(req.Message) > maxPreReviewTextBytes {
		return validatedContinuePlan{}, invalidCall(fmt.Sprintf("message exceeds %d bytes", maxPreReviewTextBytes))
	}
	if item.Status == assistant.Cancelled {
		return validatedContinuePlan{}, invalidCall(fmt.Sprintf("task #%d is cancelled", item.ID))
	}
	if item.ExecutionNode != (protocol.NodeID{}) && item.ExecutionNode != host.LocalNodeID() {
		return validatedContinuePlan{}, permissionDenied("open the task on its execution node")
	}
	handoffHost, ok := host.(native.SessionHandoffHost)
	if !ok {
		return validatedContinuePlan{}, permissionDenied("this Node does not support session Bot switching")
	}
	if _, ok := host.(permissionedTurnHost); !ok {
		return validatedContinuePlan{}, isolatedTaskTurnUnavailable()
	}
	if err := host.CheckProjectAccess(ctx, item.Project, true); err != nil {
		return validatedContinuePlan{}, err
	}
	profile, roleRef, err := resolveTaskSwitchRole(ctx, host, inv, req.Role)
	if err != nil {
		return validatedContinuePlan{}, err
	}
	plan := validatedContinuePlan{profile: profile, roleRef: roleRef}
	if roleRef.ID != (protocol.RoleID{}) {
		plan.newExecutor = "role:" + roleRef.ID.String()
		// Preserve Group Lead ownership when switching the executing member on
		// a group-coordinated task card; only update Owner when the card is not
		// owned by a separate group coordinator.
		if strings.TrimSpace(item.SourceGroup) == "" || (item.Owner == item.WorkExecutor && !strings.HasPrefix(item.Owner, "team:")) {
			plan.newOwner = plan.newExecutor
		}
	}
	// Resolve target permission BEFORE any session or card mutation (fail closed).
	permItem := item
	if plan.newOwner != "" {
		permItem.Owner = plan.newOwner
		permItem.WorkExecutor = plan.newExecutor
	}
	perm, err := s.reusedTaskPermission(ctx, host, permItem)
	if err != nil {
		return validatedContinuePlan{}, err
	}
	plan.permission = perm

	if item.Assignment != (protocol.SessionID{}) && executionNodeFor(item) == host.LocalNodeID() {
		if err := host.CheckSessionAccess(ctx, item.Assignment); err != nil {
			return validatedContinuePlan{}, err
		}
		stats, err := handoffHost.ReadSessionContextStats(ctx, item.Assignment)
		if err != nil {
			return validatedContinuePlan{}, err
		}
		if stats.Running {
			wantsSwitch := req.Role != nil || req.Mode != "" || (req.Worktree != (protocol.WorktreeID{}) && req.Worktree != item.Worktree)
			if !wantsSwitch {
				if _, canGuide := host.(native.TaskTurnGuidanceHost); canGuide {
					plan.stats = stats
					plan.steerRunning = true
					return plan, nil
				}
			}
			return validatedContinuePlan{}, &protocol.Fault{
				Code:    protocol.ErrorCodeBusy,
				Message: fmt.Sprintf("task #%d session is currently running; wait for it to finish or stop it first", item.ID),
			}
		}
		plan.stats = stats
	}
	return plan, nil
}

func (s *BoardService) continueTaskSession(ctx context.Context, host native.Host, inv *native.AgentInvocation, item assistant.Item, req continueTaskRequest) (continueTaskResult, error) {
	plan, err := s.validateContinueTaskSession(ctx, host, inv, item, req)
	if err != nil {
		return continueTaskResult{}, err
	}
	if plan.steerRunning {
		input := protocol.DefaultConversationInput()
		input.Text = strings.TrimSpace(req.Message)
		sum := sha256.Sum256([]byte(input.Text))
		turn, _, err := s.guideTaskSessionTurn(ctx, host, item, native.ModuleTurn{
			Session:        item.Assignment,
			Message:        input,
			Origin:         taskFollowUpOrigin(),
			IdempotencyKey: fmt.Sprintf("task-steer:%d:rev%d:%x", item.ID, item.Revision, sum[:8]),
			AutoStart:      true,
		})
		if err != nil {
			return continueTaskResult{}, err
		}
		return continueTaskResult{
			Item:          item,
			Session:       item.Assignment,
			ReusedSession: true,
			Steered:       true,
			Turn:          turn,
			Worktree:      item.Worktree,
		}, nil
	}
	handoffHost := host.(native.SessionHandoffHost)

	var targetWindow uint32
	if plan.roleRef.ID != (protocol.RoleID{}) {
		if teamID := parseSourceGroupTeamID(item.SourceGroup); teamID != nil {
			if extHost, ok := host.(projectTaskSessionHandoffHost); ok {
				targetWindow, _ = extHost.ReadRoleContextWindowInTeam(ctx, plan.roleRef, teamID)
			}
		}
		if targetWindow == 0 {
			targetWindow, _ = handoffHost.ReadRoleContextWindow(ctx, plan.roleRef)
		}
	}
	reuse := item.Assignment != (protocol.SessionID{}) && shouldReuseSessionForContinue(plan.stats, targetWindow, executionNodeFor(item) == host.LocalNodeID())

	if reuse {
		targetWorktree := item.Worktree
		if req.Worktree != (protocol.WorktreeID{}) {
			targetWorktree = req.Worktree
		}
		if plan.roleRef.ID != (protocol.RoleID{}) || req.Mode != "" || (req.Worktree != (protocol.WorktreeID{}) && req.Worktree != item.Worktree) {
			switched, err := handoffHost.SwitchModuleSessionBot(ctx, native.SessionBotSwitch{
				Session:  item.Assignment,
				Role:     plan.roleRef,
				Mode:     req.Mode,
				Worktree: req.Worktree,
			})
			if err != nil {
				return continueTaskResult{}, err
			}
			targetWorktree = switched.Worktree
		}
		updated, delta, err := s.store.ContinueTaskWithDelta(item.ID, item.Revision, plan.newOwner, plan.newExecutor, item.Assignment, targetWorktree, "", req.Message)
		if err != nil {
			return continueTaskResult{}, mapStoreErr(err)
		}
		reconcileInboxTransitionNotices(ctx, host, delta, false)
		removeNeedsInputSchedulesForItem(ctx, host, updated.ID, "")
		s.emitFeedback(ctx, updated, protocol.TaskFeedbackStarted, "Task continued", updated.ReviewNote, false)

		input := protocol.DefaultConversationInput()
		input.Text = strings.TrimSpace(req.Message)
		turn, err := s.queueTaskSessionTurn(ctx, host, updated, native.ModuleTurn{
			Session:        updated.Assignment,
			Message:        input,
			Origin:         taskFollowUpOrigin(),
			IdempotencyKey: fmt.Sprintf("task-continue:%d:rev%d", updated.ID, updated.Revision),
			AutoStart:      true,
		})
		if err != nil {
			_, _, _ = s.store.MoveWithDelta(updated.ID, updated.Revision, assistant.Failed)
			return continueTaskResult{}, err
		}
		return continueTaskResult{
			Item:          updated,
			Session:       updated.Assignment,
			ReusedSession: true,
			Turn:          turn,
			Worktree:      updated.Worktree,
		}, nil
	}

	// Context too large / compacted / archived / remote: open a fresh session on
	// the same task card following the existing worktree (or requested worktree).
	wt := item.Worktree
	if req.Worktree != (protocol.WorktreeID{}) {
		wt = req.Worktree
	}
	if wt == (protocol.WorktreeID{}) {
		if wsHost, ok := host.(native.WorkspaceCommandHost); ok {
			if mainWT, err := wsHost.MainWorktreeID(ctx, item.Project); err == nil {
				wt = mainWT
			}
		}
	}
	profile, effectiveRole := plan.profile, plan.roleRef
	if effectiveRole.ID == (protocol.RoleID{}) {
		if rawID, ok := strings.CutPrefix(item.WorkExecutor, "role:"); ok {
			var parsed protocol.RoleID
			if parsed.UnmarshalText([]byte(rawID)) == nil {
				if found, err := findRoleByID(ctx, host, parsed); err == nil && found != nil {
					profile = found
					effectiveRole = protocol.RoleReference{ID: found.ID, Revision: found.Revision}
				}
			}
		}
	}

	msgText := strings.TrimSpace(req.Message)
	if d := strings.TrimSpace(item.Delivery); d != "" {
		if len(d) > 1200 {
			d = d[:1200] + "..."
		}
		msgText = fmt.Sprintf("Continuing task #T-%d\nPrior summary:\n%s\n\n%s", item.ID, d, msgText)
	}

	cfg := protocol.SessionConfig{Permission: plan.permission}
	cfg.Effort.Kind = "default"
	if item.Assignment != (protocol.SessionID{}) {
		if prior, rerr := host.ReadSession(ctx, item.Assignment); rerr == nil && prior.Config.Provider != (protocol.ProviderID{}) && prior.Config.Model != "" {
			cfg.Provider = prior.Config.Provider
			cfg.Model = prior.Config.Model
			cfg.Credential = prior.Config.Credential
			cfg.Effort = prior.Config.Effort
			cfg.Features = prior.Config.Features
			cfg.Mode = prior.Config.Mode
			cfg.Options = prior.Config.Options
		}
	}
	if profile != nil && profile.ReadOnly {
		cfg.Mode = protocol.WorkModePlan
		cfg.Options = nil
	} else if req.Mode != "" {
		switch req.Mode {
		case protocol.WorkModePlan, protocol.WorkModeCode, protocol.WorkModeFlagship:
			cfg.Mode = req.Mode
			cfg.Options = nil
		default:
			cfg.Mode = protocol.WorkModeCode
			cfg.Options = nil
		}
	} else if cfg.Mode == "" || cfg.Mode == protocol.WorkModePlan {
		cfg.Mode = protocol.WorkModeCode
	}
	start := protocol.ConversationStart{
		Project: &item.Project,
		Title:   item.Title,
		Message: protocol.ConversationInput{Text: msgText},
		Config:  &cfg,
	}
	if wt != (protocol.WorktreeID{}) {
		start.Worktree = &wt
	}
	applyModel := func(m *protocol.RoleModel) {
		if !validRoleModel(m) {
			return
		}
		if cfg.Provider != m.Provider || cfg.Model != m.Model {
			cfg.Provider = m.Provider
			cfg.Model = m.Model
			cfg.Credential = nil
			cfg.Effort = (protocol.SessionConfig{}).Effort
			cfg.Effort.Kind = "default"
			cfg.Features = nil
		}
		if m.Effort != nil {
			cfg.Effort = *m.Effort
		}
		if m.Features != nil {
			cfg.Features = *m.Features
		}
	}
	if effectiveRole.ID != (protocol.RoleID{}) {
		start.Execution = protocol.ConversationExecutionTeam
		start.Role = &effectiveRole
		if strings.TrimSpace(item.SourceGroup) != "" {
			if resolved := resolveSourceGroupRoleModel(ctx, host, item.SourceGroup, effectiveRole.ID, profile); resolved != nil {
				start.Models = map[protocol.RoleID]protocol.RoleModel{effectiveRole.ID: *resolved}
				applyModel(resolved)
			}
		} else if profile != nil && validRoleModel(profile.Model) {
			applyModel(profile.Model)
		}
	} else if rawTeam, ok := strings.CutPrefix(item.WorkExecutor, "team:"); ok {
		var teamID protocol.TeamID
		if teamID.UnmarshalText([]byte(rawTeam)) == nil && teamID != (protocol.TeamID{}) {
			start.Execution = protocol.ConversationExecutionTeam
			start.Team = &protocol.TeamSelection{ID: teamID}
		}
	}

	if cfg.Effort.Kind == "" {
		cfg.Effort.Kind = "default"
	}
	newSessionID, err := host.StartModuleSession(ctx, native.ModuleSessionStart{
		Start:          start,
		IdempotencyKey: fmt.Sprintf("task-continue-fresh:%d:rev%d", item.ID, item.Revision),
	})
	if err != nil {
		return continueTaskResult{}, err
	}
	if item.Assignment != (protocol.SessionID{}) {
		if extHost, ok := host.(projectTaskSessionHandoffHost); ok {
			var rolePtr *protocol.RoleReference
			if effectiveRole.ID != (protocol.RoleID{}) {
				ref := effectiveRole
				rolePtr = &ref
			}
			_ = extHost.RebindProjectTaskWorkSession(ctx, item.Assignment, newSessionID, rolePtr, wt)
		}
	}
	updated, delta, err := s.store.ContinueTaskWithDelta(item.ID, item.Revision, plan.newOwner, plan.newExecutor, newSessionID, wt, "", req.Message)
	if err != nil {
		return continueTaskResult{}, mapStoreErr(err)
	}
	reconcileInboxTransitionNotices(ctx, host, delta, false)
	removeNeedsInputSchedulesForItem(ctx, host, updated.ID, "")
	s.emitFeedback(ctx, updated, protocol.TaskFeedbackStarted, "Task continued in new session", updated.ReviewNote, false)

	return continueTaskResult{
		Item:          updated,
		Session:       newSessionID,
		ReusedSession: false,
		Worktree:      updated.Worktree,
	}, nil
}

func validRoleModel(m *protocol.RoleModel) bool {
	return m != nil && m.Provider != (protocol.ProviderID{}) && strings.TrimSpace(m.Model) != ""
}

// resolveSourceGroupRoleModel resolves a Group-dispatched role's effective model
// using the unified chain: Team.MemberModels[role] > Role.Model > Team Lead model.
func resolveSourceGroupRoleModel(ctx context.Context, host native.Host, sourceGroup string, roleID protocol.RoleID, profile *protocol.RoleProfile) *protocol.RoleModel {
	raw := strings.TrimSpace(sourceGroup)
	if raw == "" || host == nil || roleID == (protocol.RoleID{}) {
		return nil
	}
	raw = strings.TrimPrefix(raw, "team:")
	var teamID protocol.TeamID
	if teamID.UnmarshalText([]byte(raw)) != nil || teamID == (protocol.TeamID{}) {
		return nil
	}
	teams, err := host.ListTeams(ctx)
	if err != nil {
		return nil
	}
	var team *protocol.TeamProfile
	for i := range teams {
		if teams[i].ID == teamID {
			team = &teams[i]
			break
		}
	}
	if team == nil {
		return nil
	}
	if mm, ok := team.MemberModels[roleID]; ok && validRoleModel(&mm) {
		cp := mm
		return &cp
	}
	if profile != nil && validRoleModel(profile.Model) {
		cp := *profile.Model
		return &cp
	}
	roles, _ := host.ListRoles(ctx)
	roleModel := func(id protocol.RoleID) *protocol.RoleModel {
		if mm, ok := team.MemberModels[id]; ok && validRoleModel(&mm) {
			cp := mm
			return &cp
		}
		for i := range roles {
			if roles[i].ID == id && validRoleModel(roles[i].Model) {
				cp := *roles[i].Model
				return &cp
			}
		}
		return nil
	}
	if team.Lead != nil {
		if m := roleModel(*team.Lead); m != nil {
			return m
		}
	}
	if validRoleModel(team.Model) {
		cp := *team.Model
		return &cp
	}
	if team.Lead == nil && len(team.Members) == 1 {
		if m := roleModel(team.Members[0]); m != nil {
			return m
		}
	}
	return nil
}
