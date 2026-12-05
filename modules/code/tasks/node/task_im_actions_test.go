package tasksnode

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type imActionTestHost struct {
	*pluginChannelTestHost
	botSvc    native.ModuleService
	pending   map[protocol.SessionID][]native.PendingSessionApproval
	resolved  []resolvedApprovalCall
	workNotif int
}

func (h *imActionTestHost) ModuleService(id string) (native.ModuleService, bool) {
	if id == bot.ModuleID && h.botSvc != nil {
		return h.botSvc, true
	}
	if id == assistantModuleID && h.svc != nil {
		return h.svc, true
	}
	return nil, false
}

type resolvedApprovalCall struct {
	Session  protocol.SessionID
	Approval protocol.ApprovalID
	Decision protocol.ConversationDecision
}

func (h *imActionTestHost) ListPendingSessionApprovals(_ context.Context, session protocol.SessionID) ([]native.PendingSessionApproval, error) {
	return append([]native.PendingSessionApproval(nil), h.pending[session]...), nil
}

func (h *imActionTestHost) ResolveSessionApproval(_ context.Context, session protocol.SessionID, approval protocol.ApprovalID, decision protocol.ConversationDecision) (protocol.ConversationApproval, error) {
	h.resolved = append(h.resolved, resolvedApprovalCall{Session: session, Approval: approval, Decision: decision})
	state := protocol.ConversationApprovalStateApproved
	if decision.Kind == "deny" || decision.Kind == "deny_with_reason" {
		state = protocol.ConversationApprovalStateDenied
	}
	h.pending[session] = slices.DeleteFunc(h.pending[session], func(p native.PendingSessionApproval) bool { return p.Approval.ID == approval })
	return protocol.ConversationApproval{ID: approval, Session: session, State: state}, nil
}

func (h *imActionTestHost) NotifyProjectTaskWorkChanged(context.Context) error {
	h.workNotif++
	return nil
}

func (h *imActionTestHost) QueueModuleTurnWithPermission(ctx context.Context, turn native.ModuleTurn, _ protocol.Permission) (protocol.TurnID, error) {
	return h.QueueModuleTurn(ctx, turn)
}

func TestParseOwnerIMCommand(t *testing.T) {
	cases := []struct {
		input  string
		wantOK bool
		kind   ownerIMActionKind
		taskID uint64
		reason string
	}{
		{"1", true, imActionApprove, 0, ""},
		{"同意", true, imActionApprove, 0, ""},
		{"2", true, imActionDeny, 0, ""},
		{"2 补单测", true, imActionDeny, 0, "补单测"},
		{"通过 #T-3", true, imActionAccept, 3, ""},
		{"验收 3", true, imActionAccept, 3, ""},
		{"打回 #T-4 需要加错误处理", true, imActionReturn, 4, "需要加错误处理"},
		{"同意 #T-5", true, imActionApprove, 5, ""},
		{"拒绝 T-5 不要删这个文件", true, imActionDeny, 5, "不要删这个文件"},
		{"1. 帮我优化一下列表", false, "", 0, ""},
		{"2. 看看这个日志", false, "", 0, ""},
		{"帮我查一下今天的报错", false, "", 0, ""},
	}
	for _, tc := range cases {
		cmd, ok := parseOwnerIMCommand(tc.input)
		if ok != tc.wantOK {
			t.Fatalf("parseOwnerIMCommand(%q) ok=%v, want %v (cmd=%+v)", tc.input, ok, tc.wantOK, cmd)
		}
		if !ok {
			continue
		}
		if cmd.Kind != tc.kind || cmd.TaskID != tc.taskID || cmd.Reason != tc.reason {
			t.Fatalf("parseOwnerIMCommand(%q) = %+v, want kind=%s task=%d reason=%q", tc.input, cmd, tc.kind, tc.taskID, tc.reason)
		}
	}
}

func TestOwnerIMApprovalAndReviewFlow(t *testing.T) {
	proj := protocol.ProjectID{2}
	baseHost, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{proj: "Atlas"})
	nodeID := baseHost.LocalNodeID()
	chatSession := protocol.SessionID{10}
	execSession1 := protocol.SessionID{11}
	execSession2 := protocol.SessionID{12}
	approval1 := protocol.ApprovalID{1}
	approval2 := protocol.ApprovalID{2}
	now := baseHost.Now()

	host := &imActionTestHost{
		pluginChannelTestHost: baseHost,
		pending:               map[protocol.SessionID][]native.PendingSessionApproval{},
	}
	svc.host = host

	// Configure a WeChat owner channel source.
	team := protocol.NewTeamID()
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:            proj,
		Kind:               assistant.SourceKindChannel,
		Driver:             "weixin",
		Target:             "owner-wx",
		TargetRecipient:    "team:" + team.String(),
		Enabled:            true,
		AllowOwnerCommands: true,
		OwnerExternalID:    "owner-wx",
		Config:             map[string]string{"bot_token": "tok_fixture", "bot_id": "bot@im.bot"},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Seed an initial owner receipt so OwnerChannelRoutes knows the owner's thread/target.
	if _, err := store.IngestSourceReport(nodeID, src, assistant.SourceReport{
		Role:       assistant.ExternalMemberOwner,
		SourceID:   src.ID,
		EventID:    "evt-init",
		ExternalID: "msg-init",
		Target:     "owner-wx",
		Title:      "init",
		Body:       "hello",
	}, true, now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordSourceTurn(src, "evt-init", protocol.TurnID{1}, chatSession); err != nil {
		t.Fatal(err)
	}
	t.Run("standalone chat notice round-trip", func(t *testing.T) {
		id := protocol.ApprovalID{4}
		event := native.ApprovalPendingEvent{Session: chatSession, Approval: protocol.ConversationApproval{ID: id, Session: chatSession}, Tool: "test_tool"}
		svc.notifyOwnerIMApprovalPending(t.Context(), host, event)
		eff, ok, err := store.ClaimSourceEffect(src, "chat-notice")
		if err != nil || !ok || eff == nil {
			t.Fatalf("missing chat approval notice: %+v, %v", eff, err)
		}
		ref := "#A-" + id.String()
		for _, verb := range []string{"同意", "拒绝"} {
			if !strings.Contains(eff.Summary, "「"+verb+" "+ref+"」") {
				t.Fatalf("chat notice lacks bound %s: %s", verb, eff.Summary)
			}
		}
		if _, err := store.AckSourceEffect(src, "chat-notice", eff.ID, "succeeded", "chat-receipt"); err != nil {
			t.Fatal(err)
		}
		replacement := native.PendingSessionApproval{Approval: protocol.ConversationApproval{ID: protocol.ApprovalID{5}, Session: chatSession}}
		host.pending[chatSession] = []native.PendingSessionApproval{replacement, {Approval: event.Approval}}
		body := "拒绝 " + ref
		for i := range 2 {
			handled, reply, mutated, err := handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, body)
			if err != nil || !handled || mutated || len(host.resolved) != 1 || host.resolved[0].Approval != id || host.resolved[0].Decision.Kind != "deny" || (i == 1 && reply != imApprovalUnavailable) {
				t.Fatalf("chat reply %d: %q, resolved=%+v err=%v", i, reply, host.resolved, err)
			}
		}
		delete(host.pending, chatSession)
		host.resolved = nil
	})

	// Create two active cards bound to execSession1 and execSession2 via node work import.
	execRole := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	authority, err := bot.Module().(native.ModuleServiceProvider).OpenModuleService(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = authority.Close() })
	host.botSvc = authority
	raw, err := json.Marshal(map[string]any{"target": "role:" + execRole.ID.String(), "permission": protocol.PermissionSmart})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authority.Call(t.Context(), nodeID, protocol.NewRequestID(), protocol.NativeModuleCall{
		Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "set_permission", Input: raw,
	}); err != nil {
		t.Fatal(err)
	}
	_, item1, _, err := store.ImportNodeWorkDetailed(nodeID, protocol.ProjectTaskWork{
		ID:        protocol.RequestID{1},
		Project:   proj,
		Role:      &execRole,
		Session:   &execSession1,
		Source:    &chatSession,
		Title:     "Fix retry",
		State:     protocol.ProjectTaskWorkInProgress,
		Revision:  1,
		CreatedAt: now.UnixMilli(),
		UpdatedAt: now.UnixMilli(),
	})
	if err != nil || item1.ID == 0 {
		t.Fatalf("ImportNodeWorkDetailed item1 = (%+v, %v)", item1, err)
	}
	_, item2, _, err := store.ImportNodeWorkDetailed(nodeID, protocol.ProjectTaskWork{
		ID:        protocol.RequestID{2},
		Project:   proj,
		Role:      &execRole,
		Session:   &execSession2,
		Source:    &chatSession,
		Title:     "Add button",
		State:     protocol.ProjectTaskWorkInProgress,
		Revision:  1,
		CreatedAt: now.UnixMilli(),
		UpdatedAt: now.UnixMilli(),
	})
	if err != nil || item2.ID == 0 {
		t.Fatalf("ImportNodeWorkDetailed item2 = (%+v, %v)", item2, err)
	}

	// 1. Trigger OnApprovalPending for item1 -> outbound plain-text menu queued.
	argsJSON, _ := json.Marshal(map[string]any{"command": "rm -rf build"})
	ev1 := native.ApprovalPendingEvent{
		Session:   execSession1,
		Turn:      protocol.TurnID{2},
		Approval:  protocol.ConversationApproval{ID: approval1, Session: execSession1, State: protocol.ConversationApprovalStatePending},
		Tool:      "run_command",
		Arguments: argsJSON,
	}
	host.pending[execSession1] = []native.PendingSessionApproval{{Approval: ev1.Approval, Tool: ev1.Tool, Arguments: ev1.Arguments}}
	(module{}).OnApprovalPending(t.Context(), host, ev1)
	// Under Smart Permission, AI-owned tasks wake the owner desk first; when no
	// desk session can be resolved for execRole, OnWake escalates to the IM owner.
	if len(host.publishedWakes) != 1 || host.publishedWakes[0].Topic != wakeTopicOwnerApprovalReview {
		t.Fatalf("publishedWakes after OnApprovalPending = %+v, want 1 %s", host.publishedWakes, wakeTopicOwnerApprovalReview)
	}
	if err := (module{}).OnWake(t.Context(), host, native.WakeEvent{
		ID:      testEventID(),
		Topic:   host.publishedWakes[0].Topic,
		Payload: host.publishedWakes[0].Payload,
	}); err != nil {
		t.Fatalf("OnWake approval fallback failed: %v", err)
	}

	eff, ok, err := store.ClaimSourceEffect(src, "claim-1")
	if err != nil || !ok || eff == nil {
		t.Fatalf("ClaimSourceEffect after OnApprovalPending = (%+v, %v, %v)", eff, ok, err)
	}
	ref1 := "#T-1 #A-" + approval1.String()
	ref2 := "#T-2 #A-" + approval2.String()
	if !strings.Contains(eff.Summary, "run_command (rm -rf build)") || !strings.Contains(eff.Summary, "「同意 "+ref1+"」") || !strings.Contains(eff.Summary, "「拒绝 "+ref1+"」") || strings.Contains(eff.Summary, "「1」") {
		t.Fatalf("unexpected approval prompt:\n%s", eff.Summary)
	}
	if _, err := store.AckSourceEffect(src, "claim-1", eff.ID, "succeeded", "r1"); err != nil {
		t.Fatal(err)
	}

	// 2. When 2 approvals are pending, bare "1" must NOT guess; it returns a disambiguation menu.
	host.pending[execSession2] = []native.PendingSessionApproval{{
		Approval: protocol.ConversationApproval{ID: approval2, Session: execSession2, State: protocol.ConversationApprovalStatePending},
		Tool:     "write_file",
	}}
	handled, reply, _, err := handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "1")
	if err != nil || !handled || len(host.resolved) != 0 || !strings.Contains(reply, "多个待处理项") || !strings.Contains(reply, "#T-1") || !strings.Contains(reply, "#T-2") {
		t.Fatalf("ambiguous bare 1 = (handled=%v, resolved=%d, err=%v) reply=%q", handled, len(host.resolved), err, reply)
	}

	assertNoAction := func(body string) {
		t.Helper()
		before := len(host.resolved)
		handled, reply, mutated, err := handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, body)
		if err != nil || !handled || mutated || reply == "" || len(host.resolved) != before {
			t.Fatalf("unsafe result for %q: handled=%t reply=%q mutated=%t resolved=%+v err=%v", body, handled, reply, mutated, host.resolved, err)
		}
	}
	// Select the exact ID, even when it is not the first pending approval.
	replacement := native.PendingSessionApproval{Approval: protocol.ConversationApproval{ID: protocol.ApprovalID{3}, Session: execSession1}, Tool: "new_tool"}
	host.pending[execSession1] = append([]native.PendingSessionApproval{replacement}, host.pending[execSession1]...)
	assertNoAction("同意 #T-1 #A-" + approval2.String())
	assertNoAction("同意 #A-" + approval1.String()) // task approval is not a chat approval
	handled, reply, _, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "同意 "+ref1)
	if err != nil || !handled || len(host.resolved) != 1 || host.resolved[0].Approval != approval1 || host.resolved[0].Decision.Kind != "approve" {
		t.Fatalf("explicit approve #T-1 = (handled=%v, resolved=%+v, err=%v) reply=%q", handled, host.resolved, err, reply)
	}

	for _, body := range []string{"同意 " + ref1, "2 " + ref1 + " 不允许", "同意 #T-1", "拒绝 #T-1 不允许"} {
		assertNoAction(body)
	}
	delete(host.pending, execSession1)
	// A single candidate still requires its original ID, including numeric shorthand.
	for _, body := range []string{"1", "2 暂不修改", "同意", "拒绝", "同意 #T-2", "拒绝 #T-2", "1 #A-", "拒绝 #T-2 #A-不完整"} {
		assertNoAction(body)
	}
	handled, reply, _, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "2 "+ref2+" 暂不修改")
	if err != nil || !handled || len(host.resolved) != 2 || host.resolved[1].Approval != approval2 || host.resolved[1].Decision.Kind != "deny_with_reason" {
		t.Fatalf("short deny with reason = (handled=%v, resolved=%+v, err=%v) reply=%q", handled, host.resolved, err, reply)
	}

	// 5. Deliver item2 into InReview via OnProjectTaskWorkReported -> outbound delivery menu queued,
	// then "打回 #T-2 补单测" returns it, and re-deliver + "通过 #T-2" accepts it to Done.
	work2Sub := protocol.ProjectTaskWork{
		ID:        protocol.RequestID{2},
		Project:   proj,
		Role:      &execRole,
		Session:   &execSession2,
		Source:    &chatSession,
		Title:     "Add button",
		State:     protocol.ProjectTaskWorkSubmitted,
		Detail:    "Added reopen button",
		Revision:  2,
		CreatedAt: now.UnixMilli(),
		UpdatedAt: now.UnixMilli() + 1000,
	}
	svc.OnProjectTaskWorkReported(t.Context(), work2Sub)
	// AI owner completes pre-review before the human-facing IM review menu is sent.
	item2, _, _ = store.Item(item2.ID)
	if item2.PreReviewStatus == assistant.PreReviewPending {
		if updated, err := store.CompletePreReviewWithAsk(item2.ID, item2.Revision, item2.Delivery, "请确认按钮样式"); err == nil {
			svc.notifyOwnerIMTaskEvent(t.Context(), updated, protocol.TaskFeedbackDelivered, updated.Delivery)
		}
	}
	eff, ok, err = store.ClaimSourceEffect(src, "claim-2")
	if err != nil || !ok || eff == nil || !strings.Contains(eff.Summary, "通过 #T-2") || !strings.Contains(eff.Summary, "打回 #T-2") {
		t.Fatalf("ClaimSourceEffect after InReview = (%+v, %v, %v)", eff, ok, err)
	}
	_, _ = store.AckSourceEffect(src, "claim-2", eff.ID, "succeeded", "r2")
	// Stale approvals and old ID-less menus cannot be reinterpreted as acceptance/return.
	beforeReview, _, _ := store.Item(item2.ID)
	for _, body := range []string{"同意 " + ref2, "拒绝 " + ref2 + " 不允许", "同意 #T-2", "拒绝 #T-2 不允许", "1", "2 暂不修改", "同意", "拒绝"} {
		assertNoAction(body)
	}
	afterReview, _, _ := store.Item(item2.ID)
	if afterReview.Revision != beforeReview.Revision || !afterReview.NeedsOwnerReview() {
		t.Fatalf("stale approval changed review: before=%+v after=%+v", beforeReview, afterReview)
	}

	turnsBeforeReturn := len(host.turns)
	handled, reply, mutated, err := handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "打回 #T-2 补单测")
	if err != nil || !handled || !mutated || !strings.Contains(reply, "已退回 #T-2") {
		t.Fatalf("return #T-2 = (handled=%v, mutated=%v, err=%v) reply=%q", handled, mutated, err, reply)
	}
	if len(host.turns) != turnsBeforeReturn+1 || host.turns[len(host.turns)-1].Session != execSession2 || !strings.Contains(host.turns[len(host.turns)-1].Message.Text, "补单测") {
		t.Fatalf("expected IM return to dispatch rework turn on execSession2, turns=%+v", host.turns)
	}
	item2, _, _ = store.Item(item2.ID)
	if item2.Status != assistant.InProgress && item2.Status != assistant.Todo {
		t.Fatalf("returned item2 status = %s, want todo/in_progress", item2.Status)
	}
	item2, err = store.Deliver(item2.ID, item2.Revision, "Added unit tests too")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CompletePreReviewWithAsk(item2.ID, item2.Revision, "Added unit tests too", "请确认单测覆盖"); err != nil {
		t.Fatal(err)
	}
	handled, reply, mutated, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "通过 #T-2")
	if err != nil || !handled || !mutated || !strings.Contains(reply, "已验收完成 #T-2") {
		t.Fatalf("accept #T-2 = (handled=%v, mutated=%v, err=%v) reply=%q", handled, mutated, err, reply)
	}
	item2, _, _ = store.Item(item2.ID)
	if item2.Status != assistant.Done {
		t.Fatalf("accepted item2 status = %s, want done", item2.Status)
	}
	// Completed task IM notification renders [已完成] without 1 / 2 action menu.
	doneNotify := item2
	doneNotify.WorkRevision = 99
	svc.notifyOwnerIMTaskEvent(t.Context(), doneNotify, protocol.TaskFeedbackDelivered, "全部验证通过")
	doneEff, ok, err := store.ClaimSourceEffect(src, "claim-done")
	if err != nil || !ok || doneEff == nil || !strings.Contains(doneEff.Summary, "[已完成]") || strings.Contains(doneEff.Summary, "回复「1」") {
		t.Fatalf("expected [已完成] without 1/2 menu for Done item, got (%+v, %v, %v)", doneEff, ok, err)
	}
	_, _ = store.AckSourceEffect(src, "claim-done", doneEff.ID, "succeeded", "r-done")

	// 6. With no pending approvals/reviews/inbox decisions, bare "1" or prose falls through (handled=false).
	handled, _, _, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "1")
	if err != nil || handled {
		t.Fatalf("bare 1 with no pending items should fall through, got handled=%v err=%v", handled, err)
	}

	// 7. InboxDecision option resolution resolves H3 notice and reports mutated=true; error reports mutated=false.
	decisionInbox, _, _, err := store.UpsertEscalation(assistant.InboxItem{
		Key:       "im-decision-1",
		Kind:      assistant.InboxDecision,
		Project:   proj,
		Recipient: src.TargetRecipient,
		Title:     "选择发布窗口",
		Body:      "何时发布？",
		Options:   []string{"今晚发布", "明日发布"},
		CreatedAt: now.UnixMilli(),
	})
	if err != nil {
		t.Fatal(err)
	}
	resolvedNoticesBefore := len(host.fakeCommandCenterHost.resolved)
	handled, reply, mutated, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "1")
	if err != nil || !handled || !mutated || !strings.Contains(reply, "今晚发布") {
		t.Fatalf("IM inbox option resolve = (handled=%v, mutated=%v, err=%v) reply=%q", handled, mutated, err, reply)
	}
	if len(host.fakeCommandCenterHost.resolved) != resolvedNoticesBefore+1 || host.fakeCommandCenterHost.resolved[resolvedNoticesBefore] != inboxNoticeKey(decisionInbox) {
		t.Fatalf("expected H3 notice %q resolved on IM inbox option, got %+v", inboxNoticeKey(decisionInbox), host.fakeCommandCenterHost.resolved)
	}
	missingInbox := decisionInbox
	missingInbox.ID = 999999
	errReply, errMutated, err := resolveIMInboxOption(t.Context(), host, svc, missingInbox, 1)
	if err != nil || errMutated || !strings.Contains(errReply, "处理失败") {
		t.Fatalf("expected missing inbox option to return mutated=false without error, got mutated=%v err=%v reply=%q", errMutated, err, errReply)
	}
	_ = item1
}
