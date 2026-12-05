package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func imTaskStatusLabel(item assistant.Item) string {
	switch item.Status {
	case assistant.Todo:
		return "待办"
	case assistant.InProgress:
		return "进行中"
	case assistant.InReview:
		return "待验收"
	case assistant.Done:
		return "已完成"
	case assistant.Failed:
		return "异常"
	case assistant.Cancelled:
		return "已取消"
	default:
		return string(item.Status)
	}
}

type ownerIMActionKind string

const (
	imActionApprove         ownerIMActionKind = "approve"
	imActionDeny            ownerIMActionKind = "deny"
	imActionAccept          ownerIMActionKind = "accept"
	imActionReturn          ownerIMActionKind = "return"
	imActionOption          ownerIMActionKind = "option"
	imActionInvalidApproval ownerIMActionKind = "invalid_approval"
)

type ownerIMCommand struct {
	Kind       ownerIMActionKind
	TaskID     uint64 // non-zero when explicitly targeted (e.g. "同意 #T-3")
	ApprovalID protocol.ApprovalID
	OptionIdx  int // 1-based when numeric menu selection (e.g. "1", "2", "3")
	Reason     string
}

var (
	imBoundApprovalRe   = regexp.MustCompile(`(?i)^(1|同意|批准|允许|确认|approve|2|拒绝|取消|不通过|不同意|deny)\s+(?:#?(?:t-)?(\d+)\s+)?#a-(\S*)(?:\s+(.+))?$`)
	imExplicitAcceptRe  = regexp.MustCompile(`(?i)^(通过|验收|完成|合并|accept)\s+#?(?:t-)?(\d+)(?:\s+(.+))?$`)
	imExplicitReturnRe  = regexp.MustCompile(`(?i)^(打回|退回|重做|return|reject)\s+#?(?:t-)?(\d+)(?:\s+(.+))?$`)
	imExplicitApproveRe = regexp.MustCompile(`(?i)^(同意|批准|允许|确认|approve)\s+#?(?:t-)?(\d+)$`)
	imExplicitDenyRe    = regexp.MustCompile(`(?i)^(拒绝|取消|不通过|不同意|deny)\s+#?(?:t-)?(\d+)(?:\s+(.+))?$`)
	imShortDenyRe       = regexp.MustCompile(`(?i)^(2|拒绝|取消|不通过|不同意|打回|退回|no|deny|reject|return)(?:\s+(.+))?$`)
	imShortOptionRe     = regexp.MustCompile(`^([1-9])$`)
)

func parseOwnerIMCommand(raw string) (ownerIMCommand, bool) {
	body := strings.TrimSpace(raw)
	if body == "" || strings.ContainsRune(body, '\n') {
		return ownerIMCommand{}, false
	}
	if m := imBoundApprovalRe.FindStringSubmatch(body); m != nil {
		cmd := ownerIMCommand{Kind: imActionApprove, Reason: strings.TrimSpace(m[4])}
		switch strings.ToLower(m[1]) {
		case "2", "拒绝", "取消", "不通过", "不同意", "deny":
			cmd.Kind = imActionDeny
		}
		if m[2] != "" {
			id, err := strconv.ParseUint(m[2], 10, 64)
			if err != nil || id == 0 {
				return ownerIMCommand{Kind: imActionInvalidApproval}, true
			}
			cmd.TaskID = id
		}
		if err := cmd.ApprovalID.UnmarshalText([]byte(m[3])); err != nil || cmd.ApprovalID == (protocol.ApprovalID{}) || (cmd.Kind == imActionApprove && cmd.Reason != "") {
			return ownerIMCommand{Kind: imActionInvalidApproval}, true
		}
		return cmd, true
	}
	if m := imExplicitAcceptRe.FindStringSubmatch(body); len(m) >= 3 {
		if id, err := strconv.ParseUint(m[2], 10, 64); err == nil && id > 0 {
			return ownerIMCommand{Kind: imActionAccept, TaskID: id, Reason: strings.TrimSpace(m[3])}, true
		}
	}
	if m := imExplicitReturnRe.FindStringSubmatch(body); len(m) >= 3 {
		if id, err := strconv.ParseUint(m[2], 10, 64); err == nil && id > 0 {
			return ownerIMCommand{Kind: imActionReturn, TaskID: id, Reason: strings.TrimSpace(m[3])}, true
		}
	}
	if m := imExplicitApproveRe.FindStringSubmatch(body); len(m) >= 3 {
		if id, err := strconv.ParseUint(m[2], 10, 64); err == nil && id > 0 {
			return ownerIMCommand{Kind: imActionApprove, TaskID: id}, true
		}
	}
	if m := imExplicitDenyRe.FindStringSubmatch(body); len(m) >= 3 {
		if id, err := strconv.ParseUint(m[2], 10, 64); err == nil && id > 0 {
			return ownerIMCommand{Kind: imActionDeny, TaskID: id, Reason: strings.TrimSpace(m[3])}, true
		}
	}
	lower := strings.ToLower(body)
	switch lower {
	case "1", "同意", "批准", "允许", "通过", "验收", "确认", "yes", "ok", "approve", "accept":
		opt := 0
		if lower == "1" {
			opt = 1
		}
		return ownerIMCommand{Kind: imActionApprove, OptionIdx: opt}, true
	}
	if m := imShortDenyRe.FindStringSubmatch(body); len(m) >= 2 {
		token := strings.ToLower(strings.TrimSpace(m[1]))
		reason := strings.TrimSpace(m[2])
		// Avoid intercepting prose like "2. 帮我改一下" or "2 个问题".
		if token == "2" && reason != "" && (strings.HasPrefix(body, "2.") || strings.HasPrefix(body, "2、")) {
			return ownerIMCommand{}, false
		}
		opt := 0
		if token == "2" {
			opt = 2
		}
		kind := imActionDeny
		if token == "打回" || token == "退回" || token == "return" || token == "reject" {
			kind = imActionReturn
		}
		return ownerIMCommand{Kind: kind, OptionIdx: opt, Reason: reason}, true
	}
	if m := imShortOptionRe.FindStringSubmatch(body); len(m) == 2 {
		if idx, err := strconv.Atoi(m[1]); err == nil && idx >= 3 && idx <= 9 {
			return ownerIMCommand{Kind: imActionOption, OptionIdx: idx}, true
		}
	}
	return ownerIMCommand{}, false
}

type pendingIMCandidate struct {
	Kind     string // "approval", "review", "inbox"
	Task     assistant.Item
	Approval *native.PendingSessionApproval
	Inbox    *assistant.InboxItem
}

func (c pendingIMCandidate) label() string {
	switch c.Kind {
	case "approval":
		ref := "#A-" + c.Approval.Approval.ID.String()
		if c.Task.ID == 0 {
			return fmt.Sprintf("• %s [待审批] %s", ref, summarizeApprovalTool(c.Approval.Tool, c.Approval.Arguments))
		}
		return fmt.Sprintf("• #T-%d %s [待审批] %s（%s）", c.Task.ID, ref, compactLine(c.Task.Title, 50), summarizeApprovalTool(c.Approval.Tool, c.Approval.Arguments))
	case "review":
		return fmt.Sprintf("• #T-%d [待验收] %s", c.Task.ID, compactLine(c.Task.Title, 60))
	case "inbox":
		return fmt.Sprintf("• 决策 #%d %s", c.Inbox.ID, compactLine(c.Inbox.Title, 60))
	default:
		return ""
	}
}

// handleOwnerIMCommand intercepts authenticated owner IM text-menu commands
// (tool approvals, task acceptance/return, and decision escalations).
// Non-matching or non-actionable messages return handled=false so they flow
// naturally into the Bot conversation.
func handleOwnerIMCommand(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	src assistant.ProjectSource,
	sessionID protocol.SessionID,
	body string,
) (handled bool, replyText string, mutatedBoard bool, err error) {
	if svc == nil || svc.store == nil || host == nil {
		return false, "", false, nil
	}
	cmd, ok := parseOwnerIMCommand(body)
	if !ok {
		return false, "", false, nil
	}
	if cmd.Kind == imActionInvalidApproval {
		return true, "审批指令无效，请复制通知中的完整指令。", false, nil
	}
	allowedProjects, err := authorizedProjects(ctx, host)
	if err != nil {
		return false, "", false, err
	}
	projectAllowed := func(pid protocol.ProjectID) bool {
		if pid == (protocol.ProjectID{}) {
			return src.Project == (protocol.ProjectID{})
		}
		if src.Project != (protocol.ProjectID{}) && pid != src.Project {
			return false
		}
		_, ok := allowedProjects[pid]
		return ok
	}

	// Explicit #T-<id> target commands are always handled deterministically.
	if cmd.TaskID != 0 {
		item, found, err := svc.store.Item(cmd.TaskID)
		if err != nil {
			return false, "", false, err
		}
		if !found || !projectAllowed(item.Project) {
			return true, fmt.Sprintf("未找到可操作的任务 #T-%d。", cmd.TaskID), false, nil
		}
		return executeExplicitTaskIMCommand(ctx, host, svc, item, cmd)
	}
	if cmd.ApprovalID != (protocol.ApprovalID{}) {
		// A notice without a task was sent for the chat session itself.
		return executeExplicitTaskIMCommand(ctx, host, svc, assistant.Item{Assignment: sessionID}, cmd)
	}

	// Context-aware short replies (e.g. "1", "同意", "2 修改意见", "拒绝"):
	// only intercept when there is at least one pending owner action in scope.
	candidates := collectPendingIMCandidates(ctx, host, svc, src, sessionID, projectAllowed)
	if len(candidates) == 0 {
		return false, "", false, nil
	}
	if cmd.Kind == imActionOption {
		var inboxOnly []pendingIMCandidate
		for _, c := range candidates {
			if c.Kind == "inbox" && len(c.Inbox.Options) >= cmd.OptionIdx {
				inboxOnly = append(inboxOnly, c)
			}
		}
		if len(inboxOnly) != 1 {
			return false, "", false, nil
		}
		reply, mutated, err := resolveIMInboxOption(ctx, host, svc, *inboxOnly[0].Inbox, cmd.OptionIdx)
		return true, reply, mutated, err
	}
	if len(candidates) > 1 {
		var b strings.Builder
		b.WriteString("当前有多个待处理项，请复制审批通知中的完整指令，或用「通过 #T-编号」「打回 #T-编号 修改意见」处理验收：\n")
		for _, c := range candidates {
			b.WriteString(c.label())
			b.WriteByte('\n')
		}
		return true, strings.TrimSpace(b.String()), false, nil
	}
	cand := candidates[0]
	switch cand.Kind {
	case "approval":
		return true, imApprovalNeedsID, false, nil
	case "review":
		return true, fmt.Sprintf("请用「通过 #T-%d」验收，或用「打回 #T-%d 修改意见」退回。", cand.Task.ID, cand.Task.ID), false, nil
	case "inbox":
		if cmd.OptionIdx > 0 && cmd.OptionIdx <= len(cand.Inbox.Options) {
			reply, mutated, err := resolveIMInboxOption(ctx, host, svc, *cand.Inbox, cmd.OptionIdx)
			return true, reply, mutated, err
		}
		if cmd.Kind == imActionApprove && len(cand.Inbox.Options) >= 1 {
			reply, mutated, err := resolveIMInboxOption(ctx, host, svc, *cand.Inbox, 1)
			return true, reply, mutated, err
		}
		if (cmd.Kind == imActionDeny || cmd.Kind == imActionReturn) && len(cand.Inbox.Options) >= 2 {
			reply, mutated, err := resolveIMInboxOption(ctx, host, svc, *cand.Inbox, 2)
			return true, reply, mutated, err
		}
		return false, "", false, nil
	default:
		return false, "", false, nil
	}
}

func collectPendingIMCandidates(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	src assistant.ProjectSource,
	sessionID protocol.SessionID,
	projectAllowed func(protocol.ProjectID) bool,
) []pendingIMCandidate {
	items, err := svc.store.List()
	if err != nil {
		return nil
	}
	approvalHost, hasApprovalHost := host.(native.SessionApprovalHost)
	var approvals []pendingIMCandidate
	var reviews []pendingIMCandidate
	checkedSessions := make(map[protocol.SessionID]bool)
	for _, item := range items {
		if !projectAllowed(item.Project) || item.Status == assistant.Cancelled {
			continue
		}
		if src.Project == (protocol.ProjectID{}) && sessionID != (protocol.SessionID{}) {
			// When the IM channel is bound to a Bot/Squad rather than a single
			// project, scope short replies to tasks belonging to this chat or
			// recipient.
			if item.Session != sessionID && strings.TrimSpace(src.TargetRecipient) != "" &&
				item.ContactExecutor() != strings.TrimSpace(src.TargetRecipient) &&
				!item.BelongsToGroup(strings.TrimSpace(src.TargetRecipient)) {
				continue
			}
		}
		if hasApprovalHost && item.Assignment != (protocol.SessionID{}) && item.Status != assistant.Done {
			checkedSessions[item.Assignment] = true
			if pending, err := approvalHost.ListPendingSessionApprovals(ctx, item.Assignment); err == nil {
				for _, p := range pending {
					approvals = append(approvals, pendingIMCandidate{Kind: "approval", Task: item, Approval: &p})
				}
			}
		}
		if item.NeedsOwnerReview() {
			reviews = append(reviews, pendingIMCandidate{Kind: "review", Task: item})
		}
	}
	if hasApprovalHost && sessionID != (protocol.SessionID{}) && !checkedSessions[sessionID] {
		if pending, err := approvalHost.ListPendingSessionApprovals(ctx, sessionID); err == nil {
			for _, p := range pending {
				approvals = append(approvals, pendingIMCandidate{Kind: "approval", Task: assistant.Item{Assignment: sessionID}, Approval: &p})
			}
		}
	}
	var inboxCands []pendingIMCandidate
	if openInbox, err := svc.store.ListInbox(src.Project, false); err == nil {
		for _, it := range openInbox {
			if it.State == assistant.InboxOpen && it.Kind == assistant.InboxDecision && len(it.Options) > 0 && projectAllowed(it.Project) {
				copied := it
				inboxCands = append(inboxCands, pendingIMCandidate{Kind: "inbox", Inbox: &copied})
			}
		}
	}
	out := make([]pendingIMCandidate, 0, len(approvals)+len(reviews)+len(inboxCands))
	out = append(out, approvals...)
	out = append(out, reviews...)
	out = append(out, inboxCands...)
	return out
}

const imApprovalNeedsID = "请复制审批通知中的完整指令，审批必须带原审批编号 #A-…。"
const imApprovalUnavailable = "此审批已处理、已过期或不在当前范围内。"

func executeExplicitTaskIMCommand(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	item assistant.Item,
	cmd ownerIMCommand,
) (bool, string, bool, error) {
	switch cmd.Kind {
	case imActionApprove, imActionDeny:
		if cmd.ApprovalID == (protocol.ApprovalID{}) {
			return true, imApprovalNeedsID, false, nil
		}
		if h, ok := host.(native.SessionApprovalHost); ok && item.Assignment != (protocol.SessionID{}) {
			pending, err := h.ListPendingSessionApprovals(ctx, item.Assignment)
			if err != nil {
				return true, fmt.Sprintf("审批查询失败：%s", sanitizeExternalError(err)), false, nil
			}
			for _, p := range pending {
				if p.Approval.ID == cmd.ApprovalID {
					return executeIMApprovalCandidate(ctx, host, item, p, cmd)
				}
			}
		}
		return true, imApprovalUnavailable, false, nil
	case imActionAccept, imActionReturn:
		if !item.NeedsOwnerReview() {
			return true, fmt.Sprintf("#T-%d 当前状态为「%s」，仅待验收任务可执行此操作。", item.ID, imTaskStatusLabel(item)), false, nil
		}
		return executeIMReviewCandidate(ctx, host, svc, item, cmd)
	default:
		return false, "", false, nil
	}
}

func executeIMApprovalCandidate(
	ctx context.Context,
	host native.Host,
	item assistant.Item,
	pending native.PendingSessionApproval,
	cmd ownerIMCommand,
) (bool, string, bool, error) {
	approvalHost, ok := host.(native.SessionApprovalHost)
	if !ok {
		return true, "当前节点暂不支持远程审批操作。", false, nil
	}
	var decision protocol.ConversationDecision
	switch cmd.Kind {
	case imActionApprove:
		decision = protocol.ConversationDecision{Kind: "approve"}
	case imActionDeny:
		if reason := strings.TrimSpace(cmd.Reason); reason != "" {
			decision = protocol.ConversationDecision{Kind: "deny_with_reason", Data: &reason}
		} else {
			decision = protocol.ConversationDecision{Kind: "deny"}
		}
	default:
		return false, "", false, nil
	}
	if cmd.ApprovalID == (protocol.ApprovalID{}) || pending.Approval.ID != cmd.ApprovalID {
		return true, imApprovalUnavailable, false, nil
	}
	resolved, err := approvalHost.ResolveSessionApproval(ctx, item.Assignment, cmd.ApprovalID, decision)
	if err != nil {
		if item.ID == 0 {
			return true, fmt.Sprintf("审批处理失败：%s", sanitizeExternalError(err)), false, nil
		}
		return true, fmt.Sprintf("#T-%d 审批处理失败：%s", item.ID, sanitizeExternalError(err)), false, nil
	}
	if svc, ok := boardServiceFor(host); ok && svc.store != nil {
		if closed, _ := svc.store.ResolveSessionApprovalInbox(item.Assignment, pending.Approval.ID, nowOrWall(host).UnixMilli()); len(closed) > 0 {
			resolveInboxNotices(ctx, host, closed...)
		}
	}
	toolSummary := summarizeApprovalTool(pending.Tool, pending.Arguments)
	if resolved.State == protocol.ConversationApprovalStateApproved {
		if item.ID == 0 {
			return true, fmt.Sprintf("已批准执行：%s", toolSummary), false, nil
		}
		return true, fmt.Sprintf("已批准 #T-%d 执行：%s", item.ID, toolSummary), false, nil
	}
	if item.ID == 0 {
		return true, fmt.Sprintf("已拒绝执行请求：%s", toolSummary), false, nil
	}
	return true, fmt.Sprintf("已拒绝 #T-%d 的执行请求：%s", item.ID, toolSummary), false, nil
}

func executeIMReviewCandidate(
	ctx context.Context,
	host native.Host,
	svc *BoardService,
	item assistant.Item,
	cmd ownerIMCommand,
) (bool, string, bool, error) {
	switch cmd.Kind {
	case imActionAccept:
		accepted, err := svc.acceptReviewedTask(ctx, host, item, item.Revision, cmd.Reason)
		if err != nil {
			return true, fmt.Sprintf("#T-%d 验收失败：%s", item.ID, sanitizeExternalError(err)), false, nil
		}
		return true, fmt.Sprintf("已验收完成 #T-%d：%s", accepted.ID, compactLine(accepted.Title, 80)), true, nil
	case imActionReturn:
		reason := strings.TrimSpace(cmd.Reason)
		if reason == "" {
			return true, fmt.Sprintf("请补充退回原因，例如：打回 #T-%d 补充单元测试", item.ID), false, nil
		}
		returned, _, err := svc.returnTaskForRework(ctx, host, item, reason, false)
		if err != nil {
			if returned.ID != 0 {
				return true, fmt.Sprintf("已退回 #T-%d（唤醒执行会话失败：%s）：%s", returned.ID, sanitizeExternalError(err), compactLine(reason, 100)), true, nil
			}
			return true, fmt.Sprintf("#T-%d 退回失败：%s", item.ID, sanitizeExternalError(err)), false, nil
		}
		return true, fmt.Sprintf("已退回 #T-%d 继续修改：%s", returned.ID, compactLine(reason, 100)), true, nil
	default:
		return false, "", false, nil
	}
}

func resolveIMInboxOption(ctx context.Context, host native.Host, svc *BoardService, item assistant.InboxItem, optionIdx int) (string, bool, error) {
	chosen := strings.TrimSpace(item.Options[optionIdx-1])
	resolved, err := svc.store.ResolveInboxItem(item.ID, assistant.InboxResolved)
	if err != nil {
		return fmt.Sprintf("决策 #%d 处理失败：%s", item.ID, sanitizeExternalError(err)), false, nil
	}
	resolveInboxNotices(ctx, host, resolved)
	return fmt.Sprintf("已确认决策 #%d（%s）：选择「%d. %s」", item.ID, compactLine(item.Title, 60), optionIdx, chosen), true, nil
}

func summarizeApprovalTool(tool string, args json.RawMessage) string {
	tool = strings.TrimSpace(tool)
	if tool == "" {
		tool = "tool"
	}
	var obj map[string]any
	if len(args) > 0 && json.Unmarshal(args, &obj) == nil {
		for _, key := range []string{"command", "cmd", "path", "file", "target", "url", "title"} {
			if raw, ok := obj[key].(string); ok && strings.TrimSpace(raw) != "" {
				return fmt.Sprintf("%s (%s)", tool, compactLine(raw, 80))
			}
		}
	}
	return tool
}

func summarizeApprovalRisk(tool string, args json.RawMessage) (string, string) {
	lowerTool := strings.ToLower(strings.TrimSpace(tool))
	var cmdText string
	var obj map[string]any
	if len(args) > 0 && json.Unmarshal(args, &obj) == nil {
		for _, key := range []string{"command", "cmd", "path", "file", "target", "url"} {
			if raw, ok := obj[key].(string); ok && strings.TrimSpace(raw) != "" {
				cmdText = strings.ToLower(strings.TrimSpace(raw))
				break
			}
		}
	}
	if strings.Contains(lowerTool, "read") || strings.Contains(lowerTool, "list") || strings.Contains(lowerTool, "search") || strings.Contains(lowerTool, "query") {
		return "低风险", "只读查询操作，通常可安全放行"
	}
	if strings.Contains(lowerTool, "command") || strings.Contains(lowerTool, "shell") || strings.Contains(lowerTool, "exec") {
		for _, safe := range []string{"go test", "go vet", "git status", "git diff", "git log", "npm test", "pytest", "cargo test"} {
			if strings.HasPrefix(cmdText, safe) {
				return "低风险", "本地测试或只读检查命令，通常可放行"
			}
		}
		for _, danger := range []string{"rm -rf", "git push", "git reset --hard", "sudo ", "curl ", "wget ", "chmod ", "chown "} {
			if strings.Contains(cmdText, danger) {
				return "高风险", "涉及破坏性、提权或外部网络操作，请仔细核对后再决定"
			}
		}
		return "中风险", "将执行本地命令，请确认命令范围符合预期"
	}
	if strings.Contains(lowerTool, "edit") || strings.Contains(lowerTool, "write") || strings.Contains(lowerTool, "file") {
		if strings.HasPrefix(cmdText, "/etc/") || strings.HasPrefix(cmdText, "/usr/") || strings.Contains(cmdText, "..") {
			return "高风险", "涉及项目外或敏感路径写入，建议谨慎核对"
		}
		return "中风险", "将修改文件内容，请确认在任务范围内"
	}
	return "中风险", "需要你确认后继续执行"
}

func taskChannelOwnerKey(item assistant.Item) string {
	if group := strings.TrimSpace(item.SourceGroup); group != "" {
		return group
	}
	return item.ContactExecutor()
}

func (s *BoardService) notifyOwnerIMApprovalPending(ctx context.Context, host native.Host, ev native.ApprovalPendingEvent) {
	if s == nil || s.store == nil || ev.Session == (protocol.SessionID{}) || ev.Approval.ID == (protocol.ApprovalID{}) {
		return
	}
	matched, found, err := s.store.ItemByAssignment(ev.Session)
	if err != nil {
		return
	}
	var routes []assistant.OwnerChannelRoute
	if found {
		routes, err = s.store.OwnerChannelRoutes(matched.Session, matched.Project, taskChannelOwnerKey(matched))
	} else {
		routes, err = s.store.OwnerChannelRoutes(ev.Session, protocol.ProjectID{}, "")
	}
	if err != nil || len(routes) == 0 {
		return
	}
	summary := summarizeApprovalTool(ev.Tool, ev.Arguments)
	riskLevel, riskAdvice := summarizeApprovalRisk(ev.Tool, ev.Arguments)
	prefix := ""
	if found {
		prefix = fmt.Sprintf("#T-%d ", matched.ID)
	}
	ref := prefix + "#A-" + ev.Approval.ID.String()
	body := fmt.Sprintf("⚠️ %s等待权限审批：%s\n风险评估：%s（%s）\n\n回复「同意 %s」批准本次执行\n回复「拒绝 %s」拒绝执行", prefix, summary, riskLevel, riskAdvice, ref, ref)
	dedupeKey := "approval:" + ev.Approval.ID.String()
	for _, route := range routes {
		eff, queued, qerr := s.store.QueueChannelEffect(route.Source, route.Target, route.ThreadID, route.ReplyTo, dedupeKey, "turn_reply", "Approval required", body)
		if qerr != nil || !queued {
			continue
		}
		_ = emitPluginWorkDelivery(ctx, host, route.Source.PackageID, route.Source.ID, eff.Event, eff.ExternalID)
	}
}

func (s *BoardService) notifyOwnerIMTaskEvent(ctx context.Context, item assistant.Item, kind protocol.TaskFeedbackKind, detail string) {
	if s == nil || s.store == nil || item.ID == 0 {
		return
	}
	routes, err := s.store.OwnerChannelRoutes(item.Session, item.Project, taskChannelOwnerKey(item))
	if err != nil || len(routes) == 0 {
		return
	}
	cleanDetail := bot.FormatIMPlainText(detail)
	var body, title string
	switch kind {
	case protocol.TaskFeedbackDelivered, protocol.TaskFeedbackLateDelivery:
		if item.Status == assistant.Done && strings.TrimSpace(item.PendingDelivery) == "" {
			title = fmt.Sprintf("#T-%d Completed", item.ID)
			body = fmt.Sprintf("✅ #T-%d %s [已完成]", item.ID, compactLine(item.Title, 80))
			if cleanDetail != "" {
				body += "\n" + assistant.TruncateUTF8Bytes(cleanDetail, 800)
			}
		} else if item.Status == assistant.Failed {
			title = fmt.Sprintf("#T-%d Failed", item.ID)
			body = fmt.Sprintf("❌ #T-%d %s [异常]", item.ID, compactLine(item.Title, 80))
			if cleanDetail != "" {
				body += "\n" + assistant.TruncateUTF8Bytes(cleanDetail, 800)
			}
		} else {
			title = fmt.Sprintf("#T-%d Ready for review", item.ID)
			body = fmt.Sprintf("📋 #T-%d %s [待验收]", item.ID, compactLine(item.Title, 80))
			if cleanDetail != "" {
				body += "\n" + assistant.TruncateUTF8Bytes(cleanDetail, 800)
			}
			body += fmt.Sprintf("\n\n回复「通过 #T-%d」验收完成\n回复「打回 #T-%d 修改意见」退回修改", item.ID, item.ID)
		}
	case protocol.TaskFeedbackProgress:
		if cleanDetail == "" {
			return
		}
		title = fmt.Sprintf("#T-%d Progress", item.ID)
		body = fmt.Sprintf("🔄 #T-%d %s [进展更新]\n%s", item.ID, compactLine(item.Title, 80), assistant.TruncateUTF8Bytes(cleanDetail, 600))
	case protocol.TaskFeedbackNeedsInput:
		title = fmt.Sprintf("#T-%d Needs reply", item.ID)
		body = fmt.Sprintf("❓ #T-%d %s 需要你确认", item.ID, compactLine(item.Title, 80))
		if cleanDetail != "" {
			body += "\n" + assistant.TruncateUTF8Bytes(cleanDetail, 800)
		}
		body += "\n\n直接回复内容即可转达处理"
	default:
		return
	}
	workRev := item.WorkRevision
	if workRev == 0 {
		workRev = item.Revision
	}
	dedupeKey := fmt.Sprintf("task:%d:%s:w%d:r%d", item.ID, kind, workRev, item.Revision)
	for _, route := range routes {
		// Avoid duplicating a ticket already notified via non-owner request two-way feedback.
		if kind == protocol.TaskFeedbackDelivered && route.Source.TwoWay.CommentOnDelivered &&
			slices.ContainsFunc(item.ExternalRefs.Slice(), func(r protocol.ExternalRef) bool {
				return r.Provider == string(route.Source.Kind) && r.Kind == "request" && strings.HasPrefix(r.ID, route.Source.Binding+":")
			}) {
			continue
		}
		eff, queued, qerr := s.store.QueueChannelEffect(route.Source, route.Target, route.ThreadID, route.ReplyTo, dedupeKey, "turn_reply", title, body)
		if qerr != nil || !queued {
			continue
		}
		_ = emitPluginWorkDelivery(ctx, s.host, route.Source.PackageID, route.Source.ID, eff.Event, eff.ExternalID)
	}
}

func (s *BoardService) notifyOwnerIMTaskAlert(ctx context.Context, item assistant.Item, dedupeSuffix, title, detail string) {
	if s == nil || s.store == nil || item.ID == 0 {
		return
	}
	routes, err := s.store.OwnerChannelRoutes(item.Session, item.Project, taskChannelOwnerKey(item))
	if err != nil || len(routes) == 0 {
		return
	}
	cleanDetail := bot.FormatIMPlainText(detail)
	body := fmt.Sprintf("⚠️ #T-%d %s", item.ID, compactLine(item.Title, 80))
	if cleanDetail != "" {
		body += "\n" + assistant.TruncateUTF8Bytes(cleanDetail, 800)
	}
	dedupeKey := fmt.Sprintf("task-alert:%d:%s", item.ID, dedupeSuffix)
	for _, route := range routes {
		eff, queued, qerr := s.store.QueueChannelEffect(route.Source, route.Target, route.ThreadID, route.ReplyTo, dedupeKey, "turn_reply", title, body)
		if qerr != nil || !queued {
			continue
		}
		_ = emitPluginWorkDelivery(ctx, s.host, route.Source.PackageID, route.Source.ID, eff.Event, eff.ExternalID)
	}
}
