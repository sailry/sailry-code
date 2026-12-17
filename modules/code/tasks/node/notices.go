package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

const assistantNoticePage = "page:bot"

// inboxNoticeKey returns the stable Harness notification key for an inbox item.
func inboxNoticeKey(item assistant.InboxItem) string {
	if key := strings.TrimSpace(item.Key); key != "" {
		return key
	}
	if item.ID != 0 {
		return fmt.Sprintf("inbox:%d", item.ID)
	}
	return ""
}

func publishInboxNotice(ctx context.Context, host native.Host, item assistant.InboxItem) {
	publishInboxNoticeWithOverride(ctx, host, item, "", "", "")
}

// Only the notification link follows a contact switch. Approval actions and
// the stored inbox entry must still identify the requesting execution.
func inboxNoticeSession(ctx context.Context, host native.Host, item assistant.InboxItem) protocol.SessionID {
	if item.Kind == assistant.InboxApproval {
		return item.Session
	}
	if item.Item != 0 {
		if svc, ok := boardServiceFor(host); ok && svc.store != nil && svc.host != nil {
			if task, found, err := svc.store.Item(item.Item); err == nil && found && task.Project == item.Project {
				if targets := svc.resolveDeskDeliveryTargets(ctx, task); len(targets) > 0 {
					return targets[0]
				}
			}
		}
	}
	if item.Session != (protocol.SessionID{}) {
		if session, err := host.ReadSession(ctx, item.Session); err == nil {
			if a := session.Association; codeContact(a) && a.Channel == nil {
				current, _ := bot.DefaultDirectorySession(ctx, host, a.Namespace, a.Kind, a.ID)
				return current
			}
		}
	}
	return item.Session
}

func publishInboxNoticeWithOverride(
	ctx context.Context,
	host native.Host,
	item assistant.InboxItem,
	overrideKind protocol.NotificationKind,
	overrideHeading, overrideZhHeading string,
) {
	if host == nil {
		return
	}
	key := inboxNoticeKey(item)
	if key == "" {
		return
	}

	kind, heading, zhHeading, tab := inboxNoticePresentation(item.Kind)
	if overrideKind != "" {
		kind = overrideKind
	}
	if overrideHeading != "" {
		heading = overrideHeading
	}
	if overrideZhHeading != "" {
		zhHeading = overrideZhHeading
	}

	item.Session = inboxNoticeSession(ctx, host, item)
	payload := assistant.NoticePayload{
		Kind:    string(item.Kind),
		Item:    item.Item,
		InboxID: item.ID,
		Tab:     tab,
	}
	if item.Project != (protocol.ProjectID{}) {
		payload.Project = item.Project.String()
	}
	if item.Session != (protocol.SessionID{}) {
		payload.Session = item.Session.String()
	}
	encodedPayload, err := json.Marshal(payload)
	if err != nil {
		return
	}

	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = heading
	}
	title = assistant.TruncateUTF8Bytes(title, 512)
	if title == "" {
		title = heading
	}

	msg := strings.TrimSpace(item.Body)
	if msg != "" {
		msg = compactLine(bot.FormatIMPlainText(msg), 90)
	}
	if msg == "" {
		msg = title
	}
	msg = assistant.TruncateUTF8Bytes(msg, 512)

	draft := protocol.NotificationDraft{
		Title:   title,
		Message: msg,
		Kind:    kind,
		Presentation: &protocol.NotificationPresentation{
			Heading:    heading,
			Locales:    map[string]string{"zh-CN": zhHeading},
			Persistent: true,
		},
		Target: &protocol.NotificationTarget{
			Page:    assistantNoticePage,
			Payload: encodedPayload,
		},
		Key: key,
	}
	if item.Session != (protocol.SessionID{}) {
		sess := item.Session
		draft.Session = &sess
	}

	if _, err := host.PublishNotification(ctx, draft); err != nil && draft.Session != nil {
		// Retry without the session pointer when a linked session was deleted
		// or is inaccessible, while keeping the page deep-link target intact.
		draft.Session = nil
		_, _ = host.PublishNotification(ctx, draft)
	}
}

func inboxNoticePresentation(kind assistant.InboxKind) (protocol.NotificationKind, string, string, string) {
	switch kind {
	case assistant.InboxDecision:
		return protocol.NotificationKindWarning, "Decision needed", "需要决策", "lead"
	case assistant.InboxBlocked:
		return protocol.NotificationKindWarning, "Waiting for reply", "等你回复", "lead"
	case assistant.InboxApproval:
		return protocol.NotificationKindWarning, "Approval needed", "等待审批", "lead"
	case assistant.InboxReview:
		return protocol.NotificationKindSuccess, "Ready for review", "待你验收", ""
	case assistant.InboxBrief:
		return protocol.NotificationKindInfo, "Project brief", "项目简报", "reports"
	default:
		return protocol.NotificationKindInfo, "Assistant", "助手", ""
	}
}

func resolveInboxNotices(ctx context.Context, host native.Host, items ...assistant.InboxItem) {
	if host == nil || len(items) == 0 {
		return
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		key := inboxNoticeKey(item)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		_ = host.ResolveNotification(ctx, key)
	}
}

// reconcileInboxTransitionNotices resolves closed review/blocked notifications
// and publishes notifications for newly opened/updated review items emitted by
// an atomic store mutation.
func reconcileInboxTransitionNotices(
	ctx context.Context,
	host native.Host,
	delta assistant.InboxTransition,
	lateDelivery bool,
) {
	if host == nil {
		return
	}
	if len(delta.ClosedReviews) > 0 {
		resolveInboxNotices(ctx, host, delta.ClosedReviews...)
	}
	if len(delta.ClosedBlocked) > 0 {
		resolveInboxNotices(ctx, host, delta.ClosedBlocked...)
	}
	if len(delta.ClosedApprovals) > 0 {
		resolveInboxNotices(ctx, host, delta.ClosedApprovals...)
	}
	for _, it := range delta.OpenedReviews {
		if lateDelivery {
			publishInboxNoticeWithOverride(ctx, host, it, protocol.NotificationKindWarning, "New delivery, not yet accepted", "有新交付，尚未验收")
		} else {
			publishInboxNotice(ctx, host, it)
		}
	}
}
