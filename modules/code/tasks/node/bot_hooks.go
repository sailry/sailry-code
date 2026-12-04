package tasksnode

import (
	"context"
	"fmt"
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
	return isTriageHandoffTurn(inv) || isOwnerPreReviewTurn(inv) || isOwnerApprovalReviewTurn(inv)
}

func taskPromptContributor(ctx context.Context, host native.Host, inv *native.AgentInvocation, contact bot.ContactInfo) ([]string, error) {
	if host == nil || inv == nil {
		return nil, nil
	}
	svc, ok := boardServiceFor(host)
	if !ok || svc == nil || svc.store == nil {
		return nil, nil
	}
	var sections []string
	if projects := managerProjects(ctx, host, svc); projects != "" {
		sections = append(sections, projects)
	}
	title := inv.Turn.Roles.ReplySpeaker
	if contact.GroupObserver {
		sections = append(sections, fmt.Sprintf("You are %s. %s", title, groupObserverInstructions))
		return sections, nil
	}
	instructions := contactInstructions
	if contact.Kind == "group" {
		if contact.IsGroupLead {
			instructions = groupLeadInstructions
		} else {
			instructions = groupMemberInstructions
		}
	}
	modeCatalog := availableExecutionModesHint(ctx, host)
	sections = append(sections, fmt.Sprintf("%s%s", instructions, modeCatalog))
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
	handled, replyText, mutatedBoard, err := handleOwnerIMCommand(ctx, host, svc, src, session, text)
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
