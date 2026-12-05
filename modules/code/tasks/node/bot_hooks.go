package tasksnode

import (
	"context"
	"strings"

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
	if host == nil || ev.Turn == (protocol.TurnID{}) || strings.TrimSpace(ev.ReplyText) == "" {
		return
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return
	}
	svc.handleChannelTurnReply(ctx, host, ev)
}

func isTaskTurnOrigin(inv *native.AgentInvocation) bool {
	return isTriageHandoffTurn(inv) || isOwnerPreReviewTurn(inv) || isOwnerApprovalReviewTurn(inv) ||
		isMemberOpinionsTurn(inv) || isExternalChannelTurn(inv)
}

func taskPromptContributor(ctx context.Context, host native.Host, inv *native.AgentInvocation, contact bot.ContactInfo) ([]string, error) {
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
	if projects := managerProjects(ctx, host, svc); projects != "" {
		sections = append(sections, projects)
	}
	if part := triageHandoffTurnInstruction(ctx, host, svc, inv); part.Text != "" {
		sections = append(sections, part.Text)
	}
	if contact.GroupObserver {
		return sections, nil
	}
	executorFilter := ""
	if strings.HasPrefix(contact.Key, "team:") && !contact.IsGroupLead && contact.Speaker != "" {
		executorFilter = contact.Speaker
	}
	if openTasks := openContactTasksSummaryForExecutor(svc, contact.Key, executorFilter, protocol.ProjectID{}, 0); openTasks != "" {
		sections = append(sections, "Open project tasks:\n"+openTasks+"\nPass `resolves: [<id>]` (or `supersedes: <id>` to replace from scratch) on `dispatch_project_task` when closing out an earlier task.")
	}
	return sections, nil
}

type taskToolContributor struct{}

func (taskToolContributor) Catalog() []native.ToolMeta {
	return module{}.Catalog()
}

func (taskToolContributor) ToolsForContact(ctx context.Context, host native.Host, inv *native.AgentInvocation, _ bot.ContactInfo) ([]native.Tool, error) {
	return contactTools(ctx, host, inv)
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
