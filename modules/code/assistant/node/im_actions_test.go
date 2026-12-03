package assistantnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type imActionTestHost struct {
	*pluginChannelTestHost
	pending   map[protocol.SessionID][]native.PendingSessionApproval
	resolved  []resolvedApprovalCall
	workNotif int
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
	delete(h.pending, session)
	return protocol.ConversationApproval{ID: approval, Session: session, State: state}, nil
}

func (h *imActionTestHost) NotifyProjectTaskWorkChanged(context.Context) error {
	h.workNotif++
	return nil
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

	// Create two active cards bound to execSession1 and execSession2 via node work import.
	execRole := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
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
	if !strings.Contains(eff.Summary, "#T-1") || !strings.Contains(eff.Summary, "run_command (rm -rf build)") || !strings.Contains(eff.Summary, "同意 #T-1") {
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

	// 3. Explicit "同意 #T-1" resolves approval1 cleanly.
	handled, reply, _, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "同意 #T-1")
	if err != nil || !handled || len(host.resolved) != 1 || host.resolved[0].Approval != approval1 || host.resolved[0].Decision.Kind != "approve" {
		t.Fatalf("explicit approve #T-1 = (handled=%v, resolved=%+v, err=%v) reply=%q", handled, host.resolved, err, reply)
	}

	// 4. Now only approval2 remains -> bare "2 暂不修改" resolves approval2 with deny_with_reason.
	handled, reply, _, err = handleOwnerIMCommand(t.Context(), host, svc, src, chatSession, "2 暂不修改")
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

func TestIMChannelCommandSecurityAndIdempotency(t *testing.T) {
	proj := protocol.ProjectID{2}
	baseHost, svc, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{proj: "Atlas"})
	nodeID := baseHost.LocalNodeID()
	chatSession := protocol.SessionID{20}
	execSession := protocol.SessionID{21}
	approvalID := protocol.ApprovalID{9}
	now := baseHost.Now()

	host := &imActionTestHost{
		pluginChannelTestHost: baseHost,
		pending: map[protocol.SessionID][]native.PendingSessionApproval{
			execSession: {{
				Approval: protocol.ConversationApproval{ID: approvalID, Session: execSession, State: protocol.ConversationApprovalStatePending},
				Tool:     "run_command",
			}},
		},
	}
	svc.host = host

	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Name: "Core", Revision: 1}}
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:            proj,
		Kind:               assistant.SourceKindChannel,
		Driver:             "slack",
		Target:             "room-1",
		TargetRecipient:    "team:" + team.String(),
		Enabled:            true,
		AllowOwnerCommands: true,
		OwnerExternalID:    "owner-u",
		Config:             map[string]string{"bot_token": "tok", "app_token": "app"},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, item, _, err := store.ImportNodeWorkDetailed(nodeID, protocol.ProjectTaskWork{
		ID:        protocol.RequestID{9},
		Project:   proj,
		Session:   &execSession,
		Source:    &chatSession,
		Title:     "Run migration",
		State:     protocol.ProjectTaskWorkInProgress,
		Revision:  1,
		CreatedAt: now.UnixMilli(),
		UpdatedAt: now.UnixMilli(),
	})
	if err != nil || item.ID == 0 {
		t.Fatalf("ImportNodeWorkDetailed = (%+v, %v)", item, err)
	}

	r := &sourceSupervisor{svc: svc}
	// Non-owner sending "同意 #T-1" must NEVER resolve the approval.
	guestMsg := imMessage{EventID: "evt-guest", MessageID: "m-guest", SenderID: "guest-u", Text: "同意 #T-1", Mentioned: true}
	if err := r.receiveIM(t.Context(), nil, src, src.Target, guestMsg); err != nil {
		t.Fatal(err)
	}
	if len(host.resolved) != 0 {
		t.Fatalf("non-owner resolved approval: %+v", host.resolved)
	}

	// Open group channel with no configured owner must NEVER resolve approvals or execute owner commands.
	openSrc, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:         proj,
		Kind:            assistant.SourceKindChannel,
		Driver:          "wecom",
		Target:          "open-room",
		TargetRecipient: "team:" + team.String(),
		Enabled:         true,
		Config:          map[string]string{"bot_id": "aibot_open", "secret": "sec_open"},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.receiveIM(t.Context(), nil, openSrc, openSrc.Target, imMessage{
		EventID: "evt-open-cmd", MessageID: "m-open-cmd", SenderID: "stranger-u", Text: "同意 #T-1", Mentioned: true,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.resolved) != 0 || len(host.turns) != 0 {
		t.Fatalf("open group channel unconfigured sender escalated privilege: resolved=%+v turns=%+v", host.resolved, host.turns)
	}

	// Owner sending "同意 #T-1" twice with same EventID resolves once, queues one reply, and queues zero LLM turns.
	ownerMsg := imMessage{EventID: "evt-owner-approve", MessageID: "m-owner", SenderID: "owner-u", Text: "同意 #T-1", Mentioned: true}
	for range 2 {
		if err := r.receiveIM(t.Context(), nil, src, src.Target, ownerMsg); err != nil {
			t.Fatal(err)
		}
	}
	if len(host.resolved) != 1 || host.resolved[0].Approval != approvalID || host.resolved[0].Decision.Kind != "approve" {
		t.Fatalf("owner approve calls = %+v, want 1 approve", host.resolved)
	}
	if len(host.turns) != 0 {
		t.Fatalf("owner IM command unexpectedly queued %d LLM turns", len(host.turns))
	}
	eff, ok, err := store.ClaimSourceEffect(src, "claim-confirm")
	if err != nil || !ok || eff == nil || !strings.Contains(eff.Summary, "已批准 #T-1") {
		t.Fatalf("confirmation effect = (%+v, %v, %v)", eff, ok, err)
	}
}
