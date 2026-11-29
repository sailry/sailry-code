// Package assistantnode registers the project-work tools for Sailry Bot.
package assistantnode

import (
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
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

const assistantModuleID = "assistant"

var _ native.DiscussionToolProvider = module{}

func (module) ID() string                     { return assistantModuleID }
func (module) ReplacesPlugins() []string      { return nil }
func (module) ProvidesDiscussionTools() bool  { return true }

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
	if !botConversation(inv) {
		return nil, nil
	}
	localUser := true
	var callerUserID protocol.UserID
	if host != nil {
		user, userErr := host.CurrentUser(ctx)
		if userErr != nil {
			return nil, userErr
		}
		localUser = user.Local
		callerUserID = user.ID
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
		if err != nil || !hasCharter || charter.Lead == "" {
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
			if bound, bindErr := svc.store.BindCharterSession(leadProj, inv.Session.ID); bindErr == nil {
				charter = bound
			} else if latest, ok, readErr := svc.store.ReadCharter(leadProj); readErr == nil && ok && latest.Session == inv.Session.ID {
				charter = latest
			} else {
				return nil, nil
			}
		default:
			return nil, nil
		}

		observeOnly := charter.Autonomy == assistant.AutonomyObserve
		endMeeting := isEndMeetingTurn(inv)
		planMode := inv.Turn.Config.Mode == protocol.WorkModePlan
		roleReadOnly := turnRoleReadOnly(inv)
		leadWriteBlocked := !localUser || observeOnly || endMeeting || planMode || roleReadOnly
		customLeadWriteBlocked := !localUser || endMeeting
		leadContext := buildLeadTurnContext(ctx, host, svc, leadProj, projectName, charter, true)
		board := taskBoard{svc: svc, leadProject: leadProj, heartbeatTurn: isHeartbeatWakeTurn(inv)}
		tools := make([]native.Tool, 0, len(catalog.Tools))
		for _, spec := range catalog.Tools {
			switch spec.Name {
			case "list_project_reports", "message_project_lead", "propose_meeting_minutes":
				continue
			case "list_project_sessions":
				tool, err := buildListProjectSessionsTool(spec, host, svc, leadProj, nil)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "answer_task_question":
				if leadWriteBlocked {
					continue
				}
				tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, leadProj, nil, charter.Autonomy == assistant.AutonomyAct)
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
			case "list_triage_items":
				tool, err := buildListTriageItemsTool(spec, host, svc, leadProj, nil)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			case "triage_external_item":
				if leadWriteBlocked {
					continue
				}
				tool, err := buildTriageExternalItemTool(spec, host, svc, inv, leadProj, nil)
				if err != nil {
					return nil, err
				}
				tools = append(tools, tool)
				continue
			}
			if !spec.Available(inv) || (!spec.ReadOnly && leadWriteBlocked) {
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
				// L2: Opt into standing approvals ONLY for the verified current
				// lead session with autonomy == act and L1 scoping attached.
				cfg.AllowStandingApproval = charter.Autonomy == assistant.AutonomyAct
			}
			tool, err := host.ScopedTool(inv, cfg)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
		}
		return tools, nil
	}

	ownerContext := buildAssignedOwnerContext(ctx, host, svc, inv)
	botID, isBot := invocationBot(inv)
	if isBot && botID != assistant.DefaultBotID {
		if svc == nil || svc.store == nil {
			return nil, nil
		}
		bot, ok, botErr := svc.store.ReadBot(botID)
		if botErr != nil || !ok || (host != nil && !bot.VisibleTo(callerUserID)) {
			return nil, nil
		}
	}
	var scope projectScope
	if isBot {
		scope = botProjectScope(svc, botID)
	}
	if isBot {
		identity := strings.TrimSpace(botIdentity(svc, botID) + "\n" + botLedProjects(ctx, host, svc, botID))
		if identity != "" {
			ownerContext.Key = "assistant_bot"
			ownerContext.Text = strings.TrimSpace(identity + "\n" + ownerContext.Text)
		}
	}
	namedGroupChat := isNamedGroupChatAssociation(inv.Session.Association)
	endMeeting := isEndMeetingTurn(inv)
	planMode := inv.Turn.Config.Mode == protocol.WorkModePlan
	roleReadOnly := turnRoleReadOnly(inv)
	board := taskBoard{svc: svc, scope: scope}
	tools := make([]native.Tool, 0, len(catalog.Tools))
	for _, spec := range catalog.Tools {
		switch spec.Name {
		case "post_project_report", "escalate_to_owner", "resolve_escalation":
			continue
		case "propose_meeting_minutes":
			// Minutes end a meeting, which only a named group chat holds.
			if !localUser || !namedGroupChat {
				continue
			}
			tool, err := buildProposeMeetingMinutesTool(spec, host, svc, inv)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_project_reports":
			if !isBot {
				continue
			}
			tool, err := buildListProjectReportsTool(spec, host, svc, scope)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "message_project_lead":
			if !localUser || !isBot || endMeeting || planMode || roleReadOnly {
				continue
			}
			tool, err := buildMessageProjectLeadTool(spec, host, svc, inv, scope)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_project_sessions":
			if !isBot {
				continue
			}
			tool, err := buildListProjectSessionsTool(spec, host, svc, protocol.ProjectID{}, scope)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "answer_task_question":
			if !localUser || !isBot || endMeeting || planMode || roleReadOnly {
				continue
			}
			tool, err := buildAnswerTaskQuestionTool(spec, host, svc, inv, protocol.ProjectID{}, scope, false)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "list_triage_items":
			if !isBot {
				continue
			}
			tool, err := buildListTriageItemsTool(spec, host, svc, protocol.ProjectID{}, scope)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		case "triage_external_item":
			if !localUser || !isBot || endMeeting || planMode || roleReadOnly {
				continue
			}
			tool, err := buildTriageExternalItemTool(spec, host, svc, inv, protocol.ProjectID{}, scope)
			if err != nil {
				return nil, err
			}
			tools = append(tools, tool)
			continue
		}
		// During an End meeting turn, structurally withhold all board-mutating
		// and dispatch tools so todos are NEVER created without owner confirmation.
		if !spec.Available(inv) || (!spec.ReadOnly && (!localUser || endMeeting || planMode || roleReadOnly)) {
			continue
		}
		cfg := native.ScopedToolConfig{Spec: spec, ProjectTaskBoard: board}
		if spec.Operation == protocol.ToolOperationStartProjectTask {
			if svc != nil {
				cfg.ExecutorModel = svc.executorModel
			}
			if scope != nil {
				cfg.PrepareArgs = prepareScopeDispatchArgs(scope)
			}
		}
		if spec.Operation == protocol.ToolOperationReadProjectTask && ownerContext.Text != "" {
			cfg.TurnInstruction = ownerContext
		}
		tool, err := host.ScopedTool(inv, cfg)
		if err != nil {
			return nil, err
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func isBotAssociation(a *protocol.ConversationAssociation) bool {
	return a != nil && a.Namespace == "sailry-code" && a.Kind == "group_chat" && a.ID == "sailry" && a.Members == nil
}

// isNamedGroupChatAssociation is a meeting: a group chat the owner created
// with invited members, never the built-in or an owner Bot's own chat.
func isNamedGroupChatAssociation(a *protocol.ConversationAssociation) bool {
	return a != nil && a.Namespace == "sailry-code" && a.Kind == "named_group_chat" &&
		assistant.IsGroupKey(a.ID) && a.Members != nil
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

func isGroupChatAssociation(a *protocol.ConversationAssociation) bool {
	if a == nil || a.Namespace != "sailry-code" {
		return false
	}
	switch a.Kind {
	case "group_chat":
		return a.ID == "sailry" && a.Members == nil
	case "named_group_chat":
		return assistant.IsGroupKey(a.ID) && a.Members != nil
	default:
		return false
	}
}

func isBriefWakeTurn(inv *native.AgentInvocation) bool {
	if inv == nil || inv.Run.TurnOrigin == nil {
		return false
	}
	return inv.Run.TurnOrigin.Module == assistantModuleID && inv.Run.TurnOrigin.Label == dailyBriefOriginLabel
}

func extractBriefWakeEventID(inv *native.AgentInvocation) string {
	if !isBriefWakeTurn(inv) {
		return ""
	}
	for _, line := range strings.Split(inv.Message.Text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), briefWakeIDPrefix); ok {
			id := strings.TrimSpace(rest)
			if id != "" && len(id) <= 256 &&
				!strings.ContainsFunc(id, unicode.IsSpace) &&
				!strings.ContainsFunc(id, unicode.IsControl) {
				return id
			}
		}
	}
	return ""
}

func isHeartbeatWakeTurn(inv *native.AgentInvocation) bool {
	if inv == nil || inv.Run.TurnOrigin == nil {
		return false
	}
	return inv.Run.TurnOrigin.Module == assistantModuleID && inv.Run.TurnOrigin.Label == "Heartbeat"
}

func isEndMeetingTurn(inv *native.AgentInvocation) bool {
	if inv == nil || inv.Run.TurnOrigin == nil {
		return false
	}
	return inv.Run.TurnOrigin.Module == assistantModuleID && inv.Run.TurnOrigin.Label == endMeetingOriginLabel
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
	case strings.HasPrefix(lead, "team:"):
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team != nil && "team:"+session.Roles.Team.ID.String() == lead
	case strings.HasPrefix(lead, "role:"):
		return session.Roles.Execution == protocol.ConversationExecutionTeam &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 1 &&
			"role:"+session.Roles.Profiles[0].ID.String() == lead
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

func turnRoleReadOnly(inv *native.AgentInvocation) bool {
	if inv == nil {
		return false
	}
	if len(inv.Turn.Roles.Profiles) == 1 && inv.Turn.Roles.Team == nil {
		return inv.Turn.Roles.Profiles[0].ReadOnly
	}
	if len(inv.Session.Roles.Profiles) == 1 && inv.Session.Roles.Team == nil {
		return inv.Session.Roles.Profiles[0].ReadOnly
	}
	return false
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
	rawSvc, ok := native.ServiceFor(host, "assistant")
	if !ok {
		return nil, false
	}
	svc, ok := rawSvc.(*BoardService)
	return svc, ok && svc != nil
}

// addressedOwnerKey resolves the AI team or role speaking in this discussion
// turn so its assigned board tasks can be injected as read-only awareness.
func addressedOwnerKey(inv *native.AgentInvocation) string {
	if inv == nil {
		return ""
	}
	if inv.Turn.Roles.Team != nil {
		return "team:" + inv.Turn.Roles.Team.ID.String()
	}
	if len(inv.Turn.Roles.Profiles) == 1 {
		return "role:" + inv.Turn.Roles.Profiles[0].ID.String()
	}
	if a := inv.Session.Association; a != nil {
		if a.Kind == "assistant" && (strings.HasPrefix(a.ID, "team:") || strings.HasPrefix(a.ID, "role:")) {
			return a.ID
		}
		if a.Kind == protocol.ProjectLeadAssociationKind {
			if inv.Session.Roles.Team != nil {
				return "team:" + inv.Session.Roles.Team.ID.String()
			}
			if len(inv.Session.Roles.Profiles) == 1 {
				return "role:" + inv.Session.Roles.Profiles[0].ID.String()
			}
			if inv.Session.Roles.Execution == protocol.ConversationExecutionModel {
				return assistant.LeadBot
			}
		}
	}
	return ""
}

func buildAssignedOwnerContext(ctx context.Context, host native.Host, svc *BoardService, inv *native.AgentInvocation) native.PromptPart {
	owner := addressedOwnerKey(inv)
	if owner == "" || host == nil || svc == nil {
		return native.PromptPart{}
	}
	user, err := host.CurrentUser(ctx)
	if err != nil {
		return native.PromptPart{}
	}
	allowed, err := authorizedProjects(ctx, host)
	if err != nil {
		return native.PromptPart{}
	}
	summaries, total, err := svc.store.ReadOwnerTaskSummary(host.LocalNodeID(), owner, allowed, user.Local, 10)
	if err != nil || len(summaries) == 0 {
		return native.PromptPart{}
	}
	var b strings.Builder
	b.WriteString("Tasks currently assigned to you as primary owner (read-only context; assigning ownership is NOT authorization to start execution; report only confirmed facts and never invent progress or claim an executor's work as your own):\n")
	for _, s := range summaries {
		proj := s.ProjectName
		if proj == "" {
			proj = "No project"
		}
		state := "not started"
		if s.Started {
			state = "execution active"
			if s.Executor != "" && s.Executor != owner {
				state += " (executor: " + s.Executor + ")"
			}
		} else if s.PendingStart {
			state = "start pending confirmation"
		}
		fmt.Fprintf(&b, "- #T-%d (rev %d) [%s | %s | %s]: %s", s.Item, s.Revision, proj, s.Status, state, compactLine(s.Title, 120))
		if s.NeedsInput != "" {
			fmt.Fprintf(&b, " | waiting for reply: %s", compactLine(s.NeedsInput, 120))
		}
		if s.PendingDelivery != "" {
			fmt.Fprintf(&b, " | unaccepted late delivery: %s", compactLine(s.PendingDelivery, 120))
		} else if s.Status == assistant.InReview && s.Delivery != "" {
			fmt.Fprintf(&b, " | delivery: %s", compactLine(s.Delivery, 120))
		}
		if s.ReviewNote != "" {
			fmt.Fprintf(&b, " | review note: %s", compactLine(s.ReviewNote, 120))
		}
		if s.Progress != "" {
			fmt.Fprintf(&b, " | progress: %s", compactLine(s.Progress, 120))
		}
		b.WriteByte('\n')
	}
	if total > len(summaries) {
		fmt.Fprintf(&b, "... and %d more open tasks assigned to you.\n", total-len(summaries))
	}
	return native.PromptPart{Key: "assistant_owner_tasks", Text: strings.TrimSpace(b.String())}
}

func compactLine(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

func botConversation(inv *native.AgentInvocation) bool {
	session := inv.Session
	a := session.Association
	if a == nil || a.Namespace != "sailry-code" || session.Archived || session.Project != nil || session.Delegation != nil ||
		session.Config.Resource != nil || session.Config.Assistant != nil || inv.Turn.Config.Resource != nil || inv.Turn.Config.Assistant != nil {
		return false
	}
	switch a.Kind {
	case "group_chat":
		return a.ID == "sailry" && a.Members == nil
	case BotAssociationKind:
		_, ok := invocationBot(inv)
		return ok && session.Roles.Execution == protocol.ConversationExecutionModel &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 0
	case "named_group_chat":
		// Node validates the configured members and checks addressed turns against
		// that roster. The saved group is model-only, even when a member replies.
		return assistant.IsGroupKey(a.ID) && a.Members != nil && session.Roles.Execution == "model" &&
			session.Roles.Team == nil && len(session.Roles.Profiles) == 0
	case protocol.ProjectLeadAssociationKind:
		if _, ok := a.ProjectLeadID(); !ok {
			return false
		}
		switch session.Roles.Execution {
		case protocol.ConversationExecutionModel:
			return session.Roles.Team == nil && len(session.Roles.Profiles) == 0
		case protocol.ConversationExecutionTeam:
			return session.Roles.Team != nil || len(session.Roles.Profiles) == 1
		default:
			return false
		}
	case "assistant":
		if a.Members != nil {
			return false
		}
		if a.ID == "sailry" {
			return true
		}
		if session.Roles.Execution != "team" {
			return false
		}
		if session.Roles.Team != nil {
			return a.ID == "team:"+session.Roles.Team.ID.String()
		}
		return len(session.Roles.Profiles) == 1 && a.ID == "role:"+session.Roles.Profiles[0].ID.String()
	default:
		return false
	}
}
