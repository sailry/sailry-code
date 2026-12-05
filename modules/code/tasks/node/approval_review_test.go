package tasksnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type approvalReviewTestHost struct {
	preReviewTestHost
	botSvc   native.ModuleService
	started  []native.ModuleSessionStart
	hiddenID protocol.SessionID
	pending  map[protocol.SessionID][]native.PendingSessionApproval
	resolved []struct {
		Session  protocol.SessionID
		Approval protocol.ApprovalID
		Decision protocol.ConversationDecision
	}
}

func (h *approvalReviewTestHost) ModuleService(id string) (native.ModuleService, bool) {
	if id == bot.ModuleID {
		return h.botSvc, h.botSvc != nil
	}
	return nil, false
}

func (h *approvalReviewTestHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	h.started = append(h.started, req)
	if h.hiddenID == (protocol.SessionID{}) {
		h.hiddenID = protocol.SessionID{0x99, 0x01}
	}
	return h.hiddenID, nil
}

func (h *approvalReviewTestHost) ScopedTool(_ *native.AgentInvocation, cfg native.ScopedToolConfig) (native.Tool, error) {
	var tool native.Tool
	tool.Definition.Name = cfg.Spec.Name
	return tool, nil
}

func (h *approvalReviewTestHost) ListPendingSessionApprovals(_ context.Context, session protocol.SessionID) ([]native.PendingSessionApproval, error) {
	return append([]native.PendingSessionApproval(nil), h.pending[session]...), nil
}

func (h *approvalReviewTestHost) ResolveSessionApproval(_ context.Context, session protocol.SessionID, approval protocol.ApprovalID, decision protocol.ConversationDecision) (protocol.ConversationApproval, error) {
	h.resolved = append(h.resolved, struct {
		Session  protocol.SessionID
		Approval protocol.ApprovalID
		Decision protocol.ConversationDecision
	}{session, approval, decision})
	list := h.pending[session]
	filtered := list[:0]
	for _, entry := range list {
		if entry.Approval.ID != approval {
			filtered = append(filtered, entry)
		}
	}
	h.pending[session] = filtered
	return protocol.ConversationApproval{ID: approval}, nil
}

func TestSmartPermissionOwnerApprovalReviewLifecycle(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0x11, 0x01}
	teamID := protocol.TeamID{0x21, 0x01}
	leadID := protocol.RoleID{0x31, 0x01}
	workerID := protocol.RoleID{0x31, 0x02}
	deskSess := protocol.SessionID{0x41, 0x01}
	execSess := protocol.SessionID{0x41, 0x02}
	approvalApprove := protocol.ApprovalID{0x61, 0x01}
	approvalDeny := protocol.ApprovalID{0x61, 0x02}
	approvalFallback := protocol.ApprovalID{0x61, 0x03}

	teamKey := "team:" + teamID.String()
	now := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)

	deskSession := protocol.Session{
		ID: deskSess,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      assistant.SquadDeskAssociation,
			ID:        teamID.String(),
		},
	}
	deskSession.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	deskSession.Roles.SelectedRole = leadID

	host := &approvalReviewTestHost{
		preReviewTestHost: preReviewTestHost{
			p2FakeHost: p2FakeHost{
				fakeCommandCenterHost: fakeCommandCenterHost{
					projects: map[protocol.ProjectID]string{project: "sailry-go"},
					roles: []protocol.RoleProfile{
						{ID: leadID, Revision: 1, Key: "lead", Name: "通用助手"},
						{ID: workerID, Revision: 1, Key: "worker", Name: "全栈工程师"},
					},
					teams: []protocol.TeamProfile{
						{ID: teamID, Revision: 1, Name: "开发小队", Lead: &leadID, Members: []protocol.RoleID{leadID, workerID}},
					},
				},
			},
			sessionsByID: map[protocol.SessionID]protocol.Session{deskSess: deskSession},
			latestDesk:   map[string]protocol.SessionID{assistant.SquadDeskAssociation + ":" + teamID.String(): deskSess},
		},
		pending: map[protocol.SessionID][]native.PendingSessionApproval{
			execSess: {
				{
					Approval:  protocol.ConversationApproval{ID: approvalApprove},
					Tool:      "run_command",
					Arguments: json.RawMessage(`{"CommandLine":"go test ./..."}`),
				},
				{
					Approval:  protocol.ConversationApproval{ID: approvalDeny},
					Tool:      "run_command",
					Arguments: json.RawMessage(`{"CommandLine":"rm -rf /"}`),
				},
				{
					Approval:  protocol.ConversationApproval{ID: approvalFallback},
					Tool:      "run_command",
					Arguments: json.RawMessage(`{"CommandLine":"git push origin main"}`),
				},
			},
		},
	}
	host.now = now

	svc := &BoardService{store: store, host: host}
	host.svc = svc
	ctx := t.Context()

	authority, err := bot.Module().(native.ModuleServiceProvider).OpenModuleService(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = authority.Close() })
	host.botSvc = authority
	setPermission := func(p protocol.Permission) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"target": teamKey, "permission": p})
		_, err := authority.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "set_permission", Input: raw})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The live Bot authority defaults to Smart; legacy mirrors do not grant it.
	if err := store.SetContactPermission(teamKey, protocol.PermissionProject); err != nil {
		t.Fatal(err)
	}
	if perm := svc.resolveContactPermission(host, teamKey); perm != protocol.PermissionSmart {
		t.Fatalf("effectiveContactPermission(project) = %q, want %q", perm, protocol.PermissionSmart)
	}

	// Create a group-owned task with execSess linked.
	svc.OnProjectTaskWorkReported(ctx, protocol.ProjectTaskWork{
		ID:          protocol.RequestID{2},
		Project:     project,
		Role:        &protocol.RoleReference{ID: workerID, Revision: 1},
		Session:     &execSess,
		Source:      &deskSess,
		SourceGroup: &teamID,
		Title:       "Investigate Sentry busy error",
		State:       protocol.ProjectTaskWorkInProgress,
		Detail:      "Run targeted tests and verify fix",
		Revision:    1,
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
	})
	item, found, err := store.ItemByAssignment(execSess)
	if err != nil || !found {
		t.Fatalf("ItemByAssignment = (%+v, %v, %v)", item, found, err)
	}

	// Clear initial progress delivery before testing approval review & escalation.
	host.deliveries = nil

	// 1. Smart permission intercepts approval pending and publishes wake instead of spamming inbox.
	ev1 := native.ApprovalPendingEvent{
		Session:   execSess,
		Approval:  protocol.ConversationApproval{ID: approvalApprove},
		Tool:      "run_command",
		Arguments: json.RawMessage(`{"CommandLine":"go test ./..."}`),
	}
	svc.handleTaskApprovalPending(ctx, host, ev1)
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicOwnerApprovalReview {
		t.Fatalf("published wakes = %+v, want 1 %s", host.published, wakeTopicOwnerApprovalReview)
	}
	inboxItems, err := store.ListInbox(project, true)
	if err != nil || len(inboxItems) != 0 {
		t.Fatalf("expected zero inbox items while owner is reviewing, got %+v (err=%v)", inboxItems, err)
	}

	// 2. Wake creates/reuses a hidden silent owner_approval session (NEVER polluting the visible group desk).
	if err := (module{}).OnWake(ctx, host, host.published[0]); err != nil {
		t.Fatalf("OnWake approval review failed: %v", err)
	}
	if len(host.started) != 1 || !host.started[0].Start.Silent || host.started[0].Start.Association == nil || host.started[0].Start.Association.Kind != ownerApprovalAssociationKind {
		t.Fatalf("started hidden approval sessions = %+v, want 1 Silent owner_approval session", host.started)
	}
	if len(host.turns) != 1 || host.turns[0].Session != host.hiddenID || host.turns[0].Session == deskSess || host.turns[0].Origin.Label != ownerApprovalReviewOriginLabel {
		t.Fatalf("queued turns = %+v, want 1 turn on hidden session %s (not deskSess %s)", host.turns, host.hiddenID, deskSess)
	}
	if !strings.Contains(host.turns[0].Message.Text, "sailry-session://"+execSess.String()) {
		t.Fatalf("approval review prompt missing sailry-session link: %q", host.turns[0].Message.Text)
	}

	// 3. Hidden owner_approval session receives ONLY review_task_approval during the approval review turn.
	hiddenSession := protocol.Session{
		ID: host.hiddenID,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      ownerApprovalAssociationKind,
			ID:        teamKey,
		},
	}
	inv := &native.AgentInvocation{Session: hiddenSession}
	inv.Turn.Config.Permission = protocol.PermissionSmart
	inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerApprovalReviewOriginLabel}
	inv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	inv.Turn.Roles.SelectedRole = leadID
	tools, err := (module{}).ToolsForTurn(ctx, host, inv)
	if err != nil {
		t.Fatalf("ToolsForTurn failed: %v", err)
	}
	if len(tools) != 1 || tools[0].Definition.Name != "review_task_approval" {
		t.Fatalf("expected ONLY review_task_approval in hidden approval session, got %d tools", len(tools))
	}
	reviewTool := &tools[0]

	// 4. Owner approves safe command -> ResolveSessionApproval called with "approve".
	approveArgs, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalApprove.String(),
		"decision":    "approve",
	})
	setPermission(protocol.PermissionAsk)
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: approveArgs}); res.Failure == nil || len(host.resolved) != 0 {
		t.Fatal("approved after live downgrade")
	}
	setPermission(protocol.PermissionSmart)
	inv.Turn.Config.Permission = protocol.PermissionAsk
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: approveArgs}); res.Failure == nil || len(host.resolved) != 0 {
		t.Fatal("captured Ask was promoted to Smart")
	}
	inv.Turn.Config.Permission = protocol.PermissionSmart
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: approveArgs}); res.Failure != nil {
		t.Fatalf("review_task_approval approve failed: %+v", res.Failure)
	}
	if len(host.resolved) != 1 || host.resolved[0].Approval != approvalApprove || host.resolved[0].Decision.Kind != "approve" {
		t.Fatalf("resolved approvals = %+v, want approve for %s", host.resolved, approvalApprove)
	}

	// 5. Owner denies unsafe command -> requires reason and resolves with deny_with_reason.
	denyMissingReason, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalDeny.String(),
		"decision":    "deny",
	})
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: denyMissingReason}); res.Failure == nil {
		t.Fatal("expected deny without reason to fail")
	}
	denyArgs, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalDeny.String(),
		"decision":    "deny",
		"reason":      "Destructive command outside task scope",
	})
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: denyArgs}); res.Failure != nil {
		t.Fatalf("review_task_approval deny failed: %+v", res.Failure)
	}
	gotReason, _ := host.resolved[1].Decision.Data.(*string)
	if len(host.resolved) != 2 || host.resolved[1].Decision.Kind != "deny_with_reason" || gotReason == nil || *gotReason != "Destructive command outside task scope" {
		t.Fatalf("resolved deny = %+v", host.resolved[1])
	}

	// 6. Liveness fallback: if owner finishes turn without resolving, OnTurnCompleted escalates to inbox.
	evFallback := native.ApprovalPendingEvent{
		Session:   execSess,
		Approval:  protocol.ConversationApproval{ID: approvalFallback},
		Tool:      "run_command",
		Arguments: json.RawMessage(`{"CommandLine":"git push origin main"}`),
	}
	svc.handleTaskApprovalPending(ctx, host, evFallback)
	if len(host.published) != 2 {
		t.Fatalf("expected 2nd approval wake, got %d", len(host.published))
	}
	if err := (module{}).OnWake(ctx, host, host.published[1]); err != nil {
		t.Fatalf("OnWake fallback failed: %v", err)
	}
	fallbackTurn := protocol.TurnID{0x77, host.nextTurnSeq}
	svc.handleOwnerApprovalReviewTurnCompleted(ctx, host, native.TurnCompletionEvent{Turn: fallbackTurn})
	inboxAfter, err := store.ListInbox(project, true)
	if err != nil || len(inboxAfter) != 1 || inboxAfter[0].Kind != assistant.InboxApproval || inboxAfter[0].Item != item.ID {
		t.Fatalf("expected liveness fallback to create 1 InboxApproval for item #%d, got %+v (err=%v)", item.ID, inboxAfter, err)
	}

	// 7. Explicit escalate decision creates an InboxApproval for the human owner.
	approvalEscalate := protocol.ApprovalID{0x61, 0x04}
	host.pending[execSess] = append(host.pending[execSess], native.PendingSessionApproval{
		Approval:  protocol.ConversationApproval{ID: approvalEscalate},
		Tool:      "run_command",
		Arguments: json.RawMessage(`{"CommandLine":"deploy prod"}`),
	})
	escalateArgs, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalEscalate.String(),
		"decision":    "escalate",
		"reason":      "Requires human confirmation for production deploy",
	})
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: escalateArgs}); res.Failure != nil {
		t.Fatalf("review_task_approval escalate failed: %+v", res.Failure)
	}
	inboxEscalated, err := store.ListInbox(project, true)
	if err != nil || len(inboxEscalated) != 2 {
		t.Fatalf("expected 2 InboxApproval items after escalate, got %+v (err=%v)", inboxEscalated, err)
	}
	if len(host.deliveries) != 0 {
		t.Fatalf("approval escalation must NEVER post approval reports to the group chat, got %+v", host.deliveries)
	}

	// 7b. Resolving already-escalated approvals via review_task_approval (approve & deny)
	// closes their InboxApproval records and resolves their H3 notifications.
	noticesResolvedBefore := len(host.fakeCommandCenterHost.resolved)
	approveFallbackArgs, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalFallback.String(),
		"decision":    "approve",
	})
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: approveFallbackArgs}); res.Failure != nil {
		t.Fatalf("review_task_approval approve escalated fallback failed: %+v", res.Failure)
	}
	denyEscalatedArgs, _ := json.Marshal(map[string]any{
		"session":     execSess.String(),
		"approval_id": approvalEscalate.String(),
		"decision":    "deny",
		"reason":      "Prod deploy denied during freeze",
	})
	if res := reviewTool.Execute(ctx, native.ToolRequest{Arguments: denyEscalatedArgs}); res.Failure != nil {
		t.Fatalf("review_task_approval deny escalated approval failed: %+v", res.Failure)
	}
	openInboxAfterResolve, err := store.ListInbox(project, false)
	if err != nil || len(openInboxAfterResolve) != 0 {
		t.Fatalf("expected 0 open InboxApproval items after review_task_approval approve/deny, got %+v (err=%v)", openInboxAfterResolve, err)
	}
	if got := len(host.fakeCommandCenterHost.resolved) - noticesResolvedBefore; got != 2 {
		t.Fatalf("expected 2 H3 inbox notifications resolved on review_task_approval approve/deny, got %d (%+v)", got, host.fakeCommandCenterHost.resolved)
	}

	// A legacy Full mirror cannot disable the authority's default Smart review.
	if err := store.SetContactPermission(teamKey, protocol.PermissionFull); err != nil {
		t.Fatal(err)
	}
	wakesBefore := len(host.published)
	approvalFull := protocol.ApprovalID{0x61, 0x05}
	svc.handleTaskApprovalPending(ctx, host, native.ApprovalPendingEvent{
		Session:   execSess,
		Approval:  protocol.ConversationApproval{ID: approvalFull},
		Tool:      "run_command",
		Arguments: json.RawMessage(`{"CommandLine":"echo ok"}`),
	})
	if len(host.published) != wakesBefore+1 || host.published[wakesBefore].Topic != wakeTopicOwnerApprovalReview {
		t.Fatalf("legacy Full mirror disabled Smart approval review: %+v", host.published[wakesBefore:])
	}
	host.pending[execSess] = append(host.pending[execSess], native.PendingSessionApproval{Approval: protocol.ConversationApproval{ID: approvalFull}})
	setPermission(protocol.PermissionAsk)
	turns := len(host.turns)
	if err := (module{}).OnWake(ctx, host, host.published[wakesBefore]); err != nil || len(host.turns) != turns {
		t.Fatal("wake started an autonomous review after downgrade", err)
	}
	for i, p := range []protocol.Permission{protocol.PermissionAsk, protocol.PermissionFull, ""} {
		if p == "" {
			host.botSvc = nil
		} else {
			setPermission(p)
		}
		n := len(host.published)
		svc.handleTaskApprovalPending(ctx, host, native.ApprovalPendingEvent{Session: execSess, Approval: protocol.ConversationApproval{ID: protocol.ApprovalID{0x71, byte(i + 1)}}, Tool: "test_tool"})
		if len(host.published) != n {
			t.Fatalf("queued automatic review without Smart authority: %q", p)
		}
	}
}
