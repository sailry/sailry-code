// Package assistantnode registers the project-work tools for Sailry Bot.
package tasksnode

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"sync"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

//go:embed tools.json
var catalogJSON []byte

var loadCatalog = sync.OnceValues(func() (native.CatalogSpec, error) {
	return native.LoadCatalog(catalogJSON)
})

type module struct {
	adapters []native.ChannelAdapter
}

// Module returns the Code Node contribution for Sailry Bot project work.
func Module() native.Module { return module{} }

// ModuleWithAdapters returns the Code Node contribution with initial external
// channel/issue adapters registered on the Node-canonical BoardService.
func ModuleWithAdapters(adapters ...native.ChannelAdapter) native.Module {
	return module{adapters: append([]native.ChannelAdapter(nil), adapters...)}
}

// ModuleID is the stable native Node module ID for Sailry Code's task domain.
const ModuleID = "tasks"

const assistantModuleID = ModuleID

var _ native.DiscussionToolProvider = module{}
var _ native.TurnCompletionObserver = module{}
var _ native.ApprovalPendingObserver = module{}
var _ native.ProjectWorkDefaultsProvider = module{}

func (module) ProjectWorkDefaults(_ context.Context, host native.Host, input protocol.StartProjectTaskInput) (*protocol.RoleModel, *protocol.Permission) {
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		ask := protocol.PermissionAsk
		return nil, &ask
	}
	model := svc.executorModel(input.Project)
	target := assistant.LeadBot
	switch {
	case input.SourceGroup != nil && *input.SourceGroup != (protocol.TeamID{}):
		target = "team:" + input.SourceGroup.String()
	case input.Team != nil && input.Team.ID != (protocol.TeamID{}):
		target = "team:" + input.Team.ID.String()
	case input.Role != nil && input.Role.ID != (protocol.RoleID{}):
		target = "role:" + input.Role.ID.String()
	default:
		charter, ok, err := svc.store.ReadCharter(input.Project)
		if err != nil {
			ask := protocol.PermissionAsk
			return model, &ask
		}
		if ok && strings.TrimSpace(charter.Lead) != "" {
			target = strings.TrimSpace(charter.Lead)
		}
	}
	perm := svc.resolveContactPermission(host, target)
	return model, &perm
}

func (module) OnTurnCompleted(ctx context.Context, host native.Host, ev native.TurnCompletionEvent) {
	if host == nil || ev.Turn == (protocol.TurnID{}) {
		return
	}
	if ev.OriginModule == assistantModuleID && ev.OriginLabel == projectReportOrigin {
		finishProjectReport(host, ev)
		return
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc.store == nil {
		return
	}
	// A fast completion may arrive before QueueModuleTurn returns to the channel.
	svc.finishSourceDispatch(ctx, host, ev)
	svc.handleTaskExecutionTurnCompleted(ctx, host, ev)
	if pending, ok := svc.batchSynthesis.pop(ev.Turn); ok {
		svc.finishBatchSynthesis(ctx, host, pending)
	}
	svc.handleOwnerPreReviewTurnCompleted(ctx, host, ev)
	svc.handleOwnerApprovalReviewTurnCompleted(ctx, host, ev)
	svc.handleChannelTurnReply(ctx, host, ev)
}

func (svc *BoardService) handleChannelTurnReply(ctx context.Context, host native.Host, ev native.TurnCompletionEvent) {
	switch ev.Status {
	case protocol.ConversationStatusFailed, protocol.ConversationStatusCancelled, protocol.ConversationStatusInterrupted:
		return
	}
	if strings.TrimSpace(ev.ReplyText) == "" {
		return
	}
	svc.channelAdmission.Lock()
	src, receipt, found, err := svc.store.FindSourceReceiptByTurn(ev.Turn)
	svc.channelAdmission.Unlock()
	if err != nil || !found {
		return
	}
	formatted := bot.FormatIMPlainText(ev.ReplyText)
	if formatted == "" {
		return
	}
	eff, queued, err := svc.store.QueueTurnReplyEffect(src, receipt, ev.Turn, formatted)
	if err != nil || !queued {
		return
	}
	_ = emitPluginWorkDelivery(ctx, host, src.PackageID, src.ID, eff.Event, eff.ExternalID)
}

func (module) OnApprovalPending(ctx context.Context, host native.Host, ev native.ApprovalPendingEvent) {
	if host == nil || ev.Session == (protocol.SessionID{}) {
		return
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return
	}
	svc.handleTaskApprovalPending(ctx, host, ev)
}

func emitPluginWorkDelivery(ctx context.Context, host native.Host, pkg, sourceID, event, externalID string) error {
	wsHost, ok := host.(native.WorkSourcePluginHost)
	if !ok || pkg == "" || sourceID == "" {
		return nil
	}
	if bus := wsHost.Events(); bus != nil {
		return bus.Emit(ctx, native.EventWorkDeliveryQueued, native.WorkDeliveryEvent{
			Package:    pkg,
			SourceID:   sourceID,
			Event:      event,
			ExternalID: externalID,
		})
	}
	return wsHost.NotifyPluginWorkSourceDelivery(ctx, pkg, sourceID)
}

func (module) ID() string                    { return assistantModuleID }
func (module) ReplacesPlugins() []string     { return []string{"assistant", "tasks"} }
func (module) ProvidesDiscussionTools() bool { return true }

func (m module) OpenModuleService(ctx context.Context, profilePath string) (native.ModuleService, error) {
	svc, err := openBoardService(ctx, profilePath)
	if err != nil {
		return nil, err
	}
	for _, adapter := range m.adapters {
		svc.RegisterChannelAdapter(adapter)
	}
	return svc, nil
}

func (module) Catalog() []native.ToolMeta {
	catalog, err := loadCatalog()
	if err != nil {
		return nil
	}
	metas := make([]native.ToolMeta, 0, len(catalog.Tools))
	for _, spec := range catalog.Tools {
		metas = append(metas, spec.Meta())
	}
	return metas
}

func (module) ToolsForTurn(ctx context.Context, host native.Host, inv *native.AgentInvocation) ([]native.Tool, error) {
	if inv == nil {
		return nil, nil
	}
	if codeContact(inv.Session.Association) {
		// When Harness modules/bot is registered on host, BotOptions() mounts
		// taskToolContributor directly on modules/bot; avoid duplicate tools.
		if _, hasBot := native.ServiceFor(host, bot.ModuleID); hasBot {
			return nil, nil
		}
		return contactTools(ctx, host, inv)
	}
	if isOwnerApprovalSession(inv.Session) {
		if !isOwnerApprovalReviewTurn(inv) {
			return nil, nil
		}
		if host != nil {
			user, userErr := host.CurrentUser(ctx)
			if userErr != nil || !user.Local {
				return nil, userErr
			}
		}
		catalog, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		svc, _ := boardServiceFor(host)
		for _, spec := range catalog.Tools {
			if spec.Name == "review_task_approval" {
				tool, err := buildReviewTaskApprovalTool(spec, host, svc, inv, protocol.ProjectID{})
				if err != nil {
					return nil, err
				}
				return []native.Tool{tool}, nil
			}
		}
		return nil, nil
	}
	if isOwnerPreReviewSession(inv.Session) {
		batchSynth := isBatchSynthesisTurn(inv)
		if !isOwnerPreReviewTurn(inv) && !batchSynth {
			return nil, nil
		}
		if host != nil {
			user, userErr := host.CurrentUser(ctx)
			if userErr != nil || !user.Local {
				return nil, userErr
			}
		}
		catalog, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		svc, _ := boardServiceFor(host)
		var tools []native.Tool
		for _, spec := range catalog.Tools {
			switch spec.Name {
			case "read_task_session":
				tool, err := buildReadTaskSessionTool(spec, host, svc, inv, protocol.ProjectID{})
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
			case "request_task_input":
				if batchSynth {
					continue
				}
				tool, err := buildRequestTaskInputTool(spec, host, svc, inv, protocol.ProjectID{})
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
			case "complete_task_pre_review":
				if batchSynth {
					continue
				}
				tool, err := buildCompleteTaskPreReviewTool(spec, host, svc, inv, protocol.ProjectID{})
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
			case "complete_batch_synthesis":
				if !batchSynth {
					continue
				}
				tool, err := buildCompleteBatchSynthesisTool(spec, host, svc, inv)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
			}
		}
		return tools, nil
	}
	if inv.ProjectTask != nil && inv.Session.Project != nil && *inv.Session.Project != (protocol.ProjectID{}) && inv.Session.Delegation == nil {
		svc, ok := boardServiceFor(host)
		if !ok || svc == nil || svc.store == nil {
			return nil, nil
		}
		catalog, err := loadCatalog()
		if err != nil {
			return nil, err
		}
		for _, spec := range catalog.Tools {
			if spec.Name != "read_project_task" {
				continue
			}
			tool, err := buildReadProjectTaskTool(spec, host, svc, *inv.Session.Project)
			if err != nil {
				return nil, err
			}
			return []native.Tool{tool}, nil
		}
		return nil, nil
	}
	if !botConversation(inv) {
		return projectInboxTools(host, inv)
	}
	localUser := true
	if host != nil {
		user, userErr := host.CurrentUser(ctx)
		if userErr != nil {
			return nil, userErr
		}
		localUser = user.Local
	}
	catalog, err := loadCatalog()
	if err != nil {
		return nil, err
	}
	svc, _ := boardServiceFor(host)

	if leadProj, isLead := leadProjectID(inv); isLead {
		var projectName string
		if host != nil {
			allowed, err := authorizedProjects(ctx, host)
			if err != nil {
				return nil, nil
			}
			name, ok := allowed[leadProj]
			if !ok {
				return nil, nil
			}
			projectName = name
		}
		if svc == nil || svc.store == nil {
			return nil, nil
		}
		charter, hasCharter, err := svc.store.ReadCharter(leadProj)
		expectedLead := assistant.LeadBot
		if team := inv.Turn.Roles.Team; team != nil {
			expectedLead = "team:" + team.ID.String()
		} else if inv.Turn.Roles.Execution == protocol.ConversationExecutionTeam {
			expectedLead = assistant.LeadDefaultGroup
			if role := inv.Turn.Roles.SelectedRole; role != (protocol.RoleID{}) {
				expectedLead = "role:" + role.String()
			}
		}
		if err != nil || !hasCharter || charter.Lead != expectedLead {
			// No active charter for this project: treat project_lead session as
			// read-only history with no command-center tools.
			return nil, nil
		}
		// L5: Only the current lead session receives lead tools and lead turn
		// instructions. Either inv.Session.ID == charter.Session, or
		// charter.Session is empty and this session matches charter.Lead and
		// was created after the last lead change. Every other project_lead
		// session is history with zero command-center tools.
		switch {
		case inv.Session.ID != (protocol.SessionID{}) && inv.Session.ID == charter.Session:
			// Current bound lead session must still match charter.Lead before
			// receiving lead tools or standing approvals.
			if !sessionMatchesLeadRoster(inv.Session, charter.Lead) {
				return nil, nil
			}
		case charter.Session == (protocol.SessionID{}) && inv.Session.ID != (protocol.SessionID{}):
			if !localUser {
				return nil, nil
			}
			if err := sessionEligibleForCharterBind(inv.Session, charter); err != nil {
				return nil, nil
			}
			bound, err := svc.store.BindCharterSession(leadProj, inv.Session.ID, charter.LeadGeneration)
			if err != nil {
				return nil, nil
			}
			charter = bound
		default:
			return nil, nil
		}

		observeOnly := charter.Autonomy == assistant.AutonomyObserve
		endMeeting := isEndMeetingTurn(inv)
		planMode := inv.Turn.Config.Mode == protocol.WorkModePlan
		triage := hasAssistantTurnOrigin(inv, leadEventOrigin().Label)
		leadWriteBlocked := !localUser || observeOnly || endMeeting || planMode || triage
		customLeadWriteBlocked := !localUser || endMeeting
		leadContext := buildLeadTurnContext(ctx, host, svc, leadProj, projectName, charter, true)
		pollGuard := newTurnTaskPollGuard(inv)
		board := taskBoard{svc: svc, leadProject: leadProj, leadContact: charter.Lead}
		tools := make([]native.Tool, 0, len(catalog.Tools))
		for _, spec := range catalog.Tools {
			if triage {
				switch spec.Name {
				case "list_project_tasks", "post_project_report", "escalate_to_owner":
				default:
					continue
				}
			}
			switch spec.Name {
			case "list_project_reports", "cancel_task", "read_project_task":
				continue
			case "list_project_sessions":
				tool, err := buildListProjectSessionsTool(spec, host, svc, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "answer_task_question":
				if leadWriteBlocked {
					continue
				}
				tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, leadProj, charter.Autonomy == assistant.AutonomyAct)
				if err != nil {
					return nil, err
				}
				tools = append(tools, wrapAsyncResumeTool(tool, pollGuard))
				continue
			case "return_task_for_rework":
				if leadWriteBlocked || !ownerConfirmationTurn(inv) {
					continue
				}
				tool, err := buildReturnTaskForReworkTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, wrapAsyncResumeTool(tool, pollGuard))
				continue
			case "complete_task_pre_review":
				// Only a tracked hidden delivery may settle a card.
				continue
			case "review_task_approval":
				if leadWriteBlocked {
					continue
				}
				tool, err := buildReviewTaskApprovalTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "post_project_report":
				if customLeadWriteBlocked {
					continue
				}
				tool, err := buildPostProjectReportTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "escalate_to_owner":
				if customLeadWriteBlocked {
					continue
				}
				tool, err := buildEscalateToOwnerTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "resolve_escalation":
				if customLeadWriteBlocked {
					continue
				}
				tool, err := buildResolveEscalationTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "list_inbox_items", "read_inbox_detail":
				if inv.Run.TurnOrigin != nil || inv.ChildRole != nil {
					continue
				}
				tool, err := buildInboxTool(spec, host, svc, inboxScope{project: leadProj, lead: true})
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "list_triage_items":
				tool, err := buildListTriageItemsTool(spec, host, svc, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "read_triage_detail":
				tool, err := buildReadTriageDetailTool(spec, host, svc, leadProj)
				if err != nil {
					return nil, err
				}
				if part := triageHandoffTurnInstruction(ctx, host, svc, inv); part.Text != "" {
					tool.TurnInstruction = part
				}
				tools = append(tools, tool)
				continue
			case "triage_external_item":
				if leadWriteBlocked {
					continue
				}
				tool, err := buildTriageExternalItemTool(spec, host, svc, inv, leadProj)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			}
			if spec.Operation == "" || !spec.Available(inv) || (!spec.ReadOnly && leadWriteBlocked) {
				continue
			}
			cfg := native.ScopedToolConfig{Spec: spec, ProjectTaskBoard: board}
			switch spec.Operation {
			case protocol.ToolOperationReadProjectTask:
				cfg.PrepareArgs = prepareLeadBoardArgs(leadProj, true)
				if leadContext.Text != "" {
					cfg.TurnInstruction = leadContext
				}
			case protocol.ToolOperationCreateProjectTodo, protocol.ToolOperationAssignProjectTaskOwner:
				cfg.Spec = leadOptionalProjectSpec(spec)
				cfg.PrepareArgs = prepareLeadBoardArgs(leadProj, false)
			case protocol.ToolOperationStartProjectTask:
				// L1: Validate project strictly without rewriting raw args so
				// Harness PrepareProjectTaskApproval verification still holds.
				cfg.PrepareArgs = prepareLeadDispatchArgs(leadProj)
				cfg.ExecutorModel = svc.executorModel
				cfg.ExecutorPermission = svc.executorPermissionForContact(host, charter.Lead)
				// L2: Opt into standing approvals ONLY for the verified current
				// lead session with autonomy == act and L1 scoping attached.
				cfg.AllowStandingApproval = charter.Autonomy == assistant.AutonomyAct
			}
			tool, err := host.ScopedTool(inv, cfg)
			if err != nil {
				return nil, err
			}
			switch spec.Operation {
			case protocol.ToolOperationStartProjectTask:
				tool = wrapAsyncDispatchTool(tool, pollGuard)
			case protocol.ToolOperationReadProjectTask:
				tool = wrapBoardReadPollGuard(tool, pollGuard)
			}
			tools = append(tools, tool)
		}
		return tools, nil
	}

	if localUser && svc != nil && svc.store != nil && inv.Run.TurnOrigin == nil && inv.Session.ID != (protocol.SessionID{}) {
		chat, err := svc.store.ReadSailryChat()
		if err != nil {
			return nil, err
		}
		if chat.Session != inv.Session.ID {
			if _, err := svc.store.BindSailryChat(chat.Session, inv.Session.ID); err != nil && !errors.Is(err, assistant.ErrRevisionConflict) {
				return nil, err
			}
		}
	}
	ownerContext := native.PromptPart{Key: "assistant_manager", Text: managerInstructions}
	if projects := managerProjects(ctx, host, svc); projects != "" {
		ownerContext.Text += "\n" + projects
	}
	if instructions := botIdentity(svc, assistant.DefaultBotID); instructions != "" {
		ownerContext.Text += "\n" + instructions
	}
	planMode := inv.Turn.Config.Mode == protocol.WorkModePlan
	pollGuard := newTurnTaskPollGuard(inv)
	board := taskBoard{svc: svc}
	tools := make([]native.Tool, 0, len(catalog.Tools))
	for _, spec := range catalog.Tools {
		switch spec.Name {
		case "post_project_report", "escalate_to_owner", "resolve_escalation", "complete_task_pre_review", "complete_batch_synthesis", "request_task_input", "read_project_task":
			continue
		case "read_task_session":
			if !localUser || inv.ChildRole != nil || inv.Run.TurnOrigin != nil {
				continue
			}
			tool, err := buildReadTaskSessionToolWithGuard(spec, host, svc, inv, protocol.ProjectID{}, pollGuard)
			if err != nil {
				return nil, err
			}
			tool.Deferred = true
			tools = append(tools, tool)
			continue
		case "list_project_reports":
			tool, err := buildListProjectReportsTool(spec, host, svc)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_project_sessions":
			tool, err := buildListProjectSessionsTool(spec, host, svc, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "answer_task_question":
			if !localUser || planMode {
				continue
			}
			tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, protocol.ProjectID{}, false)
			if err != nil {
				return nil, err
			}
			tools = append(tools, wrapAsyncResumeTool(tool, pollGuard))
			continue
		case "return_task_for_rework":
			if !localUser || planMode || !ownerConfirmationTurn(inv) {
				continue
			}
			tool, err := buildReturnTaskForReworkTool(spec, host, svc, inv, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, wrapAsyncResumeTool(tool, pollGuard))
			continue
		case "accept_task":
			if !localUser || planMode || !ownerConfirmationTurn(inv) {
				continue
			}
			tool, err := buildAcceptTaskTool(spec, host, svc, inv, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "cancel_task":
			if !localUser || planMode || !ownerConfirmationTurn(inv) {
				continue
			}
			tool, err := buildCancelTaskTool(spec, host, svc, inv, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "review_task_approval":
			if !localUser || planMode {
				continue
			}
			tool, err := buildReviewTaskApprovalTool(spec, host, svc, inv, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "update_inbox_notice":
			if !localUser || planMode || inv.Run.TurnOrigin != nil || inv.ChildRole != nil {
				continue
			}
			tool, err := (inboxScope{}).noticeTool(spec, host, svc, inv)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_inbox_items", "read_inbox_detail":
			if inv.Run.TurnOrigin != nil || inv.ChildRole != nil {
				continue
			}
			tool, err := buildInboxTool(spec, host, svc, inboxScope{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_triage_items":
			tool, err := buildListTriageItemsTool(spec, host, svc, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "read_triage_detail":
			tool, err := buildReadTriageDetailTool(spec, host, svc, protocol.ProjectID{})
			if err != nil {
				return nil, err
			}
			if part := triageHandoffTurnInstruction(ctx, host, svc, inv); part.Text != "" {
				tool.TurnInstruction = part
			}
			tools = append(tools, tool)
			continue
		case "triage_external_item":
			if !localUser || planMode {
				continue
			}
			tool, err := buildTriageExternalItemToolWithLeadKey(spec, host, svc, inv, protocol.ProjectID{}, assistant.LeadBot)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		}
		if spec.Operation == "" || !spec.Available(inv) || (!spec.ReadOnly && (!localUser || planMode)) {
			continue
		}
		cfg := native.ScopedToolConfig{Spec: spec, ProjectTaskBoard: board}
		if svc != nil {
			cfg.ProjectTaskAutonomy = svc.directProjectTasks
			cfg.ExecutorModel = svc.executorModel
			if spec.Operation == protocol.ToolOperationStartProjectTask {
				cfg.ExecutorPermission = svc.executorPermissionForContact(host, assistant.LeadBot)
			}
		}
		if spec.Operation == protocol.ToolOperationReadProjectTask && ownerContext.Text != "" {
			cfg.TurnInstruction = ownerContext
		}
		tool, err := host.ScopedTool(inv, cfg)
		if err != nil {
			return nil, err
		}
		switch spec.Operation {
		case protocol.ToolOperationStartProjectTask:
			tool = wrapOrchestratedDispatchTool(tool, host, svc, inv, false)
			tool = wrapAsyncDispatchTool(tool, pollGuard)
		case protocol.ToolOperationReadProjectTask:
			tool = wrapBoardReadPollGuard(tool, pollGuard)
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

// executorModel is the project's default executor model for dispatch.
func (s *BoardService) executorModel(project protocol.ProjectID) *protocol.RoleModel {
	if s == nil || s.store == nil {
		return nil
	}
	charter, ok, err := s.store.ReadCharter(project)
	if err != nil || !ok {
		return nil
	}
	return charter.ExecutorModel
}

func hasAssistantTurnOrigin(inv *native.AgentInvocation, label string) bool {
	return inv != nil && inv.Run.TurnOrigin != nil &&
		inv.Run.TurnOrigin.Module == assistantModuleID && inv.Run.TurnOrigin.Label == label
}

func isEndMeetingTurn(inv *native.AgentInvocation) bool {
	return hasAssistantTurnOrigin(inv, endMeetingOriginLabel)
}

func sessionMatchesLeadRoster(session protocol.Session, lead string) bool {
	lead = strings.TrimSpace(lead)
	if lead == "" {
		return false
	}
	if _, ok := assistant.LeadBotID(lead); ok {
		return session.Roles.Execution == protocol.ConversationExecutionModel &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 0
	}
	switch {
	case lead == assistant.LeadDefaultGroup:
		return session.Roles.Execution == protocol.ConversationExecutionTeam && session.Roles.Team == nil &&
			session.Roles.SelectedRole == (protocol.RoleID{}) && len(session.Roles.Profiles) > 0
	case strings.HasPrefix(lead, "team:"):
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team != nil && "team:"+session.Roles.Team.ID.String() == lead
	case strings.HasPrefix(lead, "role:"):
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team == nil && session.Roles.SelectedRole != (protocol.RoleID{}) &&
			"role:"+session.Roles.SelectedRole.String() == lead &&
			slices.ContainsFunc(session.Roles.Profiles, func(p protocol.RoleProfile) bool { return p.ID == session.Roles.SelectedRole })
	default:
		return false
	}
}

func sessionMatchesBoundCharter(session protocol.Session, charter assistant.Charter) error {
	if session.ID == (protocol.SessionID{}) {
		return invalidCall("session ID is required")
	}
	if session.Archived || session.Project != nil || session.Delegation != nil ||
		session.Config.Resource != nil || session.Config.Assistant != nil {
		return permissionDenied("session is not eligible to serve as a project lead")
	}
	if session.Association == nil || session.Association.Namespace != "sailry-code" ||
		session.Association.Kind != protocol.ProjectLeadAssociationKind || session.Association.Members != nil {
		return permissionDenied("session is not a project lead conversation")
	}
	pid, ok := session.Association.ProjectLeadID()
	if !ok || pid != charter.Project {
		return permissionDenied("session project does not match charter project")
	}
	if !sessionMatchesLeadRoster(session, charter.Lead) {
		return permissionDenied("session roster does not match project lead")
	}
	return nil
}

func sessionEligibleForCharterBind(session protocol.Session, charter assistant.Charter) error {
	if err := sessionMatchesBoundCharter(session, charter); err != nil {
		return err
	}
	if slices.Contains(charter.RetiredSessions, session.ID) {
		return permissionDenied("session belongs to a retired project lead")
	}
	if charter.LeadMinCreationOrder > 0 && session.CreationOrder <= charter.LeadMinCreationOrder {
		return permissionDenied("session predates the current project lead")
	}
	return nil
}

type boardServiceLookup interface {
	boardService() *BoardService
}

func boardServiceFor(host native.Host) (*BoardService, bool) {
	if host == nil {
		return nil, false
	}
	if lookup, ok := host.(boardServiceLookup); ok {
		svc := lookup.boardService()
		return svc, svc != nil
	}
	rawSvc, ok := native.ServiceFor(host, assistantModuleID)
	if !ok {
		return nil, false
	}
	svc, ok := rawSvc.(*BoardService)
	return svc, ok && svc != nil
}

func compactLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

// ReadOnlyConversation keeps Work discussions opened by old clients as
// transcripts while allowing other products to keep their own group chats.
func (module) ReadOnlyConversation(a protocol.ConversationAssociation) bool {
	if a.Namespace != "sailry-code" {
		return false
	}
	switch a.Kind {
	case BotAssociationKind, protocol.NamedGroupChatAssociationKind:
		return true
	case "assistant":
		return strings.HasPrefix(a.ID, "team:") || strings.HasPrefix(a.ID, "role:") || strings.HasPrefix(a.ID, "bot:") || assistant.IsGroupKey(a.ID)
	}
	return false
}

func botConversation(inv *native.AgentInvocation) bool {
	if inv == nil || inv.ProjectTask != nil {
		return false
	}
	s := inv.Session
	a := s.Association
	if a == nil || a.Namespace != "sailry-code" || s.Archived || s.Project != nil || s.ProjectTask != nil || s.Delegation != nil ||
		s.Config.Resource != nil || s.Config.Assistant != nil || inv.Turn.Config.Resource != nil || inv.Turn.Config.Assistant != nil {
		return false
	}
	roles := inv.Turn.Roles
	_, lead := a.ProjectLeadID()
	// A solo lead or the default group can only inherit the exact bound roster
	// on a trusted project wake. An addressed group member never acts as lead.
	if lead && s.Roles.Execution == protocol.ConversationExecutionTeam && s.Roles.Team == nil {
		if roles.Execution != s.Roles.Execution || roles.Team != nil || roles.SelectedRole != s.Roles.SelectedRole ||
			!hasAssistantTurnOrigin(inv, leadEventOrigin().Label) {
			return false
		}
		if role := roles.SelectedRole; role != (protocol.RoleID{}) {
			return len(s.Roles.Profiles) == 1 && len(roles.Profiles) == 1 && roles.Profiles[0].ID == role &&
				roles.Profiles[0].Revision == s.Roles.Profiles[0].Revision && sessionMatchesLeadRoster(s, "role:"+role.String())
		}
		return roles.ReplySpeaker == "" && sessionMatchesLeadRoster(s, assistant.LeadDefaultGroup) && slices.EqualFunc(s.Roles.Profiles, roles.Profiles, func(a, b protocol.RoleProfile) bool { return a.ID == b.ID && a.Revision == b.Revision })
	}
	if roles.ReplySpeaker != "" || roles.SelectedRole != (protocol.RoleID{}) {
		return false
	}
	if lead && s.Roles.Team != nil {
		return s.Roles.Execution == protocol.ConversationExecutionTeam &&
			roles.Execution == protocol.ConversationExecutionTeam && roles.Team != nil && *roles.Team == *s.Roles.Team
	}
	if roles.Team != nil || len(roles.Profiles) > 0 {
		return false
	}
	if lead {
		return sessionMatchesLeadRoster(s, assistant.LeadBot)
	}
	return activeSailryDiscussion(s)
}

const managerInstructions = "You manage work across the user's projects. In this conversation, a mentioned Bot or Squad is an executor. For each requested task, look up the exact target project and the selected Bot or Squad ID and revision with list_project_tasks. Use dispatch_project_task once per independent assignment, omitting team and role to use the default model. Use the project's structured reference when selecting it. " + coordinatorRules
