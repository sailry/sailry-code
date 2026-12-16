package tasksnode

import (
	"context"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// BotOptions returns the Harness sdk/native/bot options that mount Sailry Code's
// project-task domain (prompts, tools, task owner resolution, internal wake turn
// origins, and owner IM task commands) onto Harness modules/bot.
func BotOptions() []bot.Option {
	return []bot.Option{
		bot.WithAssociationNamespace("sailry-code"),
		bot.WithPromptContributor(taskPromptContributor),
		bot.WithToolContributor(taskToolContributor{}),
		bot.WithTaskOwnerResolver(contactAssignment, groupAssignment),
		bot.WithTurnOriginMatcher(isTaskTurnOrigin),
		bot.WithIMCommandHandler(taskIMCommandHandler),
		bot.WithIMReplyFormatter(formatTaskIMReply),
		bot.WithTurnCompletionObserver(onBotTurnCompleted),
	}
}

func onBotTurnCompleted(ctx context.Context, host native.Host, ev native.TurnCompletionEvent) {
	if ev.OriginModule == bot.ModuleID && ev.OriginLabel == projectReportOrigin {
		finishProjectReport(host, ev)
		return
	}
	if host == nil || ev.Turn == (protocol.TurnID{}) {
		return
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return
	}
	svc.finishSourceDispatch(ctx, host, ev)
	svc.handleChannelTurnReply(ctx, host, ev)
}

// Keep the Bot origin exception local to product-authored contact turns.
// Background project wakes must still originate from the task module.
func hasContactTurnOrigin(inv *native.AgentInvocation, label string) bool {
	return hasAssistantTurnOrigin(inv, label) || inv != nil && codeContact(inv.Session.Association) &&
		inv.Run.TurnOrigin != nil && inv.Run.TurnOrigin.Module == bot.ModuleID && inv.Run.TurnOrigin.Label == label
}

func isTaskTurnOrigin(inv *native.AgentInvocation) bool {
	return hasContactTurnOrigin(inv, projectReportOrigin) || isTriageHandoffTurn(inv) || isOwnerPreReviewTurn(inv) || isOwnerApprovalReviewTurn(inv) ||
		isMemberOpinionsTurn(inv) || isExternalChannelTurn(inv)
}

func taskPromptContributor(ctx context.Context, host native.Host, inv *native.AgentInvocation, contact bot.ContactInfo) ([]string, error) {
	if hasContactTurnOrigin(inv, projectReportOrigin) {
		return reportTurnContext(ctx, host, inv)
	}
	if host == nil || inv == nil {
		return nil, nil
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return nil, nil
	}
	// Keep ephemeral ModelContextForTurn strictly limited to compact per-turn
	// live state; static role/dispatcher instructions and mode catalogs live in
	// contactTools' TurnInstruction ("contact_discussion") so Harness persists
	// them once and preserves KV-cache prefix stability across turns.
	var sections []string
	projects, err := authorizedProjects(ctx, host)
	if err != nil {
		// Skip optional context if the user's project visibility is unknown.
		return nil, nil
	}
	if summary := managerProjectSummary(svc, projects); summary != "" {
		sections = append(sections, summary)
	}
	if part := triageHandoffTurnInstruction(ctx, host, svc, inv); part.Text != "" {
		sections = append(sections, part.Text)
	}
	if contact.GroupObserver {
		return sections, nil
	}
	identity := taskContact(contact)
	node := host.LocalNodeID()
	if openTasks := identity.openTasksSummary(svc, func(it assistant.Item) bool {
		_, allowed := projects[it.Project]
		return allowed && (it.Node == (protocol.NodeID{}) || it.Node == node)
	}); openTasks != "" {
		sections = append(sections, "Open project tasks:\n"+openTasks)
	}
	return sections, nil
}

type taskToolContributor struct{}

func (taskToolContributor) Catalog() []native.ToolMeta {
	return module{}.Catalog()
}

func (taskToolContributor) ToolsForContact(ctx context.Context, host native.Host, inv *native.AgentInvocation, contact bot.ContactInfo) ([]native.Tool, error) {
	if hasContactTurnOrigin(inv, projectReportOrigin) {
		return nil, nil
	}
	return toolsForContact(ctx, host, inv, taskContact(contact))
}

func taskIMCommandHandler(ctx context.Context, host native.Host, channel bot.ChannelConfig, session protocol.SessionID, text string) (bool, string, error) {
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return false, "", nil
	}
	src := assistant.ProjectSource{
		ID:                 channel.ID,
		TargetRecipient:    channel.TargetRecipient,
		AllowOwnerCommands: channel.AllowOwnerCommands,
	}
	taskHost := host
	if svc.host != nil {
		taskHost = svc.host
	}
	handled, replyText, mutatedBoard, err := handleOwnerIMCommand(ctx, taskHost, svc, src, session, text)
	if err != nil {
		return false, "", err
	}
	if handled && mutatedBoard {
		if pub, ok := host.(native.ProjectTaskWorkPublisher); ok {
			_ = pub.NotifyProjectTaskWorkChanged(ctx)
		}
	}
	return handled, replyText, nil
}

func formatTaskIMReply(_ context.Context, _ native.Host, replyText string) string {
	return bot.FormatIMPlainText(replyText)
}
