package tasksnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDispatchResolvesDoesNotAcceptPendingOwnerReview(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0x71}
	botRole := protocol.RoleID{0x72}
	otherRole := protocol.RoleID{0x73}
	deskSess := protocol.SessionID{0x74}
	botKey := "role:" + botRole.String()
	otherKey := "role:" + otherRole.String()

	oldCard, err := store.Create(assistant.Draft{Project: project, Title: "修复复审核实的七项桌面端问题", Owner: botKey})
	if err != nil {
		t.Fatalf("create oldCard: %v", err)
	}
	oldCard, err = store.Move(oldCard.ID, oldCard.Revision, assistant.InProgress)
	if err != nil {
		t.Fatalf("move oldCard InProgress: %v", err)
	}
	oldCard, err = store.Move(oldCard.ID, oldCard.Revision, assistant.InReview)
	if err != nil {
		t.Fatalf("move oldCard InReview: %v", err)
	}
	oldCard, _, err = store.CompletePreReviewStructuredWithDelta(oldCard.ID, oldCard.Revision, "Ready", assistant.OwnerActionConfirm, "确认合并？", nil)
	if err != nil {
		t.Fatalf("pre-review oldCard: %v", err)
	}

	otherCard, err := store.Create(assistant.Draft{Project: project, Title: "Other bot task", Owner: otherKey})
	if err != nil {
		t.Fatalf("create otherCard: %v", err)
	}
	doneCard, err := store.Create(assistant.Draft{Project: project, Title: "Already done", Owner: botKey})
	if err != nil {
		t.Fatalf("create doneCard: %v", err)
	}
	doneCard, err = store.Move(doneCard.ID, doneCard.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("move doneCard Done: %v", err)
	}

	deskSession := protocol.Session{
		ID: deskSess,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      assistant.BotDeskAssociation,
			ID:        botRole.String(),
		},
	}
	deskSession.Roles.SelectedRole = botRole

	host := &preReviewTestHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				projects: map[protocol.ProjectID]string{project: "sailry-code-product"},
				roles: []protocol.RoleProfile{
					{ID: botRole, Revision: 1, Key: "dev", Name: "全栈工程师"},
					{ID: otherRole, Revision: 1, Key: "other", Name: "其他"},
				},
			},
		},
		sessionsByID: map[protocol.SessionID]protocol.Session{deskSess: deskSession},
		latestDesk:   map[string]protocol.SessionID{assistant.BotDeskAssociation + ":" + botRole.String(): deskSess},
	}
	svc := &BoardService{store: store}
	dmInv := &native.AgentInvocation{Session: deskSession}
	dmInv.Turn.Roles.SelectedRole = botRole
	dmInv.Turn.Roles.Profiles = host.roles[:1]

	var innerArgs map[string]any
	var followUpID uint64
	baseTool := native.Tool{
		SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"title":{"type":"string"},"message":{"type":"string"},"item":{"type":"integer"}},"required":["project","title","message"],"additionalProperties":false}`),
		Execute: func(_ context.Context, call native.ToolRequest) native.ToolResult {
			_ = json.Unmarshal(call.Arguments, &innerArgs)
			card, cerr := store.Create(assistant.Draft{Project: project, Title: "核对手动合并并清理原任务工作区", Owner: botKey})
			if cerr != nil {
				return native.ToolResult{Error: true}
			}
			followUpID = card.ID
			return native.ToolResult{Value: map[string]any{"item": card.ID}}
		},
	}
	wrapped := wrapOrchestratedDispatchTool(baseTool, host, svc, dmInv, false)
	if !strings.Contains(string(wrapped.SchemaJSON), `"resolves"`) {
		t.Fatalf("dispatch schema missing resolves: %s", string(wrapped.SchemaJSON))
	}

	// Reject unauthorized owner, finished task, self-resolve, and background wake.
	for name, args := range map[string]map[string]any{
		"other_owner": {"project": project.String(), "title": "f", "message": "m", "resolves": []uint64{otherCard.ID}},
		"finished":    {"project": project.String(), "title": "f", "message": "m", "resolves": []uint64{doneCard.ID}},
		"self":        {"project": project.String(), "title": "f", "message": "m", "item": oldCard.ID, "resolves": []uint64{oldCard.ID}},
	} {
		raw, _ := json.Marshal(args)
		if res := wrapped.Execute(t.Context(), native.ToolRequest{ID: name, Name: "dispatch_project_task", Arguments: raw}); !res.Error && res.Failure == nil {
			t.Fatalf("%s: expected validation error, got %+v", name, res)
		}
	}
	bgInv := *dmInv
	bgInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	bgWrapped := wrapOrchestratedDispatchTool(baseTool, host, svc, &bgInv, false)
	okArgs, _ := json.Marshal(map[string]any{
		"project": project.String(), "title": "核对手动合并并清理原任务工作区", "message": "核对并清理", "resolves": []uint64{oldCard.ID},
	})
	if res := bgWrapped.Execute(t.Context(), native.ToolRequest{ID: "bg", Name: "dispatch_project_task", Arguments: okArgs}); !res.Error && res.Failure == nil {
		t.Fatalf("expected error using resolves from background wake, got %+v", res)
	}

	// Interactive dispatch strips resolves and attaches it to the new follow-up card.
	res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "ok", Name: "dispatch_project_task", Arguments: okArgs})
	if res.Error || res.Failure != nil {
		t.Fatalf("dispatch with resolves failed: %+v", res)
	}
	if _, leaked := innerArgs["resolves"]; leaked {
		t.Fatalf("resolves leaked to inner Harness tool: %+v", innerArgs)
	}
	followUp, found, err := store.Item(followUpID)
	if err != nil || !found || followUp.Resolves.Len() != 1 || followUp.Resolves.Slice()[0] != oldCard.ID {
		t.Fatalf("followUp.Resolves = %+v (found=%v, err=%v), want [%d]", followUp.Resolves.Slice(), found, err, oldCard.ID)
	}

	// Move follow-up into InReview and complete via complete_task_pre_review(outcome="done").
	followUp, err = store.Move(followUp.ID, followUp.Revision, assistant.InProgress)
	if err != nil {
		t.Fatalf("move followUp InProgress: %v", err)
	}
	followUp, err = store.Move(followUp.ID, followUp.Revision, assistant.InReview)
	if err != nil {
		t.Fatalf("move followUp InReview: %v", err)
	}
	completeTool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, &bgInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildCompletePreReviewTool: %v", err)
	}
	compArgs, _ := json.Marshal(map[string]any{
		"item":    followUp.ID,
		"outcome": "done",
		"summary": "已核对手动合并并清理原任务工作区。",
	})
	compRes := completeTool.Execute(t.Context(), native.ToolRequest{ID: "comp", Name: "complete_task_pre_review", Arguments: compArgs})
	if compRes.Error || compRes.Failure != nil {
		t.Fatalf("complete_task_pre_review failed: %+v", compRes)
	}

	afterOld, found, err := store.Item(oldCard.ID)
	if err != nil || !found || afterOld != oldCard {
		t.Fatalf("changed owner review: %+v, %v", afterOld, err)
	}
}

func TestMergeTaskWorktreeIdempotentWhenWorktreeAndBranchGone(t *testing.T) {
	project, mainWT, taskWT := protocol.ProjectID{0x81}, protocol.WorktreeID{0x82}, protocol.WorktreeID{0x83}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	mainBranch, mainHead := "main", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: new("stable-index")}
	host.removed = true // Both worktree and branch already gone externally.

	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{10}, Revision: 1, Project: project,
		Worktree: taskWT, Branch: "task/4ae65e59", ManagedWorktree: true, Title: "Manual merge test",
		State: protocol.ProjectTaskWorkSubmitted, DeliveryCommit: "reviewed",
		Session: new(protocol.SessionID{11}), Turn: new(protocol.TurnID{12}), Detail: "Ready", CreatedAt: 100, UpdatedAt: 100,
	}, assistant.LeadBot)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}
	item, _, err = store.CompletePreReviewStructuredWithDelta(item.ID, item.Revision, "Ready", assistant.OwnerActionMerge, "Approve merge?", nil)
	if err != nil {
		t.Fatalf("pre-review: %v", err)
	}

	if _, err := svc.acceptReviewedTask(t.Context(), host, item, item.Revision, ""); err == nil {
		t.Fatal("accepted missing unmerged branch")
	}
	host.ancestors = []string{"reviewed"}
	accepted, err := svc.acceptReviewedTask(t.Context(), host, item, item.Revision, "")
	if err != nil {
		t.Fatalf("acceptReviewedTask failed when worktree+branch already gone: %v", err)
	}
	if accepted.Status != assistant.Done || accepted.ManagedWorktree || accepted.OwnerAsk != "" {
		t.Fatalf("expected Done with cleared ManagedWorktree & OwnerAsk, got %+v", accepted)
	}
}

func TestFinalizeCompletedTaskLeavesSiblingMergeTaskUnchanged(t *testing.T) {
	project, mainWT, taskWT := protocol.ProjectID{0x91}, protocol.WorktreeID{0x92}, protocol.WorktreeID{0x93}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	mainBranch, mainHead := "main", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: new("stable-index")}
	host.removed = true

	roleOwner := "role:" + (protocol.RoleID{0x94}).String()
	_, oldItem, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{20}, Revision: 1, Project: project,
		Worktree: taskWT, Branch: "task/4ae65e59", ManagedWorktree: true, Title: "Old merge task",
		State: protocol.ProjectTaskWorkSubmitted, DeliveryCommit: "reviewed",
		Session: new(protocol.SessionID{21}), Turn: new(protocol.TurnID{22}), Detail: "Ready", CreatedAt: 100, UpdatedAt: 100,
	}, roleOwner)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}
	oldItem, _, err = store.CompletePreReviewStructuredWithDelta(oldItem.ID, oldItem.Revision, "Ready", assistant.OwnerActionMerge, "Approve?", nil)
	if err != nil {
		t.Fatalf("pre-review oldItem: %v", err)
	}

	newItem, err := store.Create(assistant.Draft{Project: project, Title: "Cleanup task", Owner: roleOwner})
	if err != nil {
		t.Fatalf("create newItem: %v", err)
	}
	newItem, err = store.Move(newItem.ID, newItem.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("move newItem Done: %v", err)
	}

	resolved := svc.finalizeCompletedTaskFollowUps(t.Context(), host, newItem)
	if len(resolved) != 0 {
		t.Fatalf("accepted unrelated sibling: %v", resolved)
	}
	afterOld, found, err := store.Item(oldItem.ID)
	if err != nil || !found || afterOld != oldItem {
		t.Fatalf("sibling changed: %+v, %v", afterOld, err)
	}
}

func TestOpenContactTasksSummaryListsOpenAndOmitsFinished(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0xa1}
	roleOwner := "role:" + (protocol.RoleID{0xa2}).String()
	waiting, err := store.Create(assistant.Draft{Project: project, Title: "Waiting review", Owner: roleOwner})
	if err != nil {
		t.Fatalf("create waiting: %v", err)
	}
	waiting, _ = store.Move(waiting.ID, waiting.Revision, assistant.InProgress)
	waiting, _ = store.Move(waiting.ID, waiting.Revision, assistant.InReview)
	waiting, _, _ = store.CompletePreReviewStructuredWithDelta(waiting.ID, waiting.Revision, "Ready", assistant.OwnerActionConfirm, "Confirm?", nil)

	active, err := store.Create(assistant.Draft{Project: project, Title: "Active coding", Owner: roleOwner})
	if err != nil {
		t.Fatalf("create active: %v", err)
	}
	active, _ = store.Move(active.ID, active.Revision, assistant.InProgress)

	done, err := store.Create(assistant.Draft{Project: project, Title: "Finished card", Owner: roleOwner})
	if err != nil {
		t.Fatalf("create done: %v", err)
	}
	_, _ = store.Move(done.ID, done.Revision, assistant.Done)

	svc := &BoardService{store: store}
	summary := openContactTasksSummary(svc, roleOwner, project, active.ID)
	if !strings.Contains(summary, "Waiting review") {
		t.Fatalf("expected waiting task in summary: %q", summary)
	}
	if strings.Contains(summary, "Active coding") {
		t.Fatalf("excluded task should not appear in summary: %q", summary)
	}
	if strings.Contains(summary, "Finished card") {
		t.Fatalf("finished task should not appear in summary: %q", summary)
	}
}

func seedAutoMergePreReviewFixture(t *testing.T) (*fakeWorktreeCommandHost, *BoardService, *assistant.Store, assistant.Item, *native.AgentInvocation) {
	t.Helper()
	project, mainWT, taskWT := protocol.ProjectID{0xb1}, protocol.WorktreeID{0xb2}, protocol.WorktreeID{0xb3}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	mainBranch, mainHead, mainIdx := "main", "base111111111111111111111111111111111111", "idx-1"
	taskBranch, taskHead := "task/auto-merge", "rev2222222222222222222222222222222222222"
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: &mainIdx}
	host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &taskBranch, Head: &taskHead}

	botRole := protocol.RoleID{0xb4}
	host.roles = []protocol.RoleProfile{{ID: botRole, Revision: 1, Key: "dev", Name: "Dev"}}
	roleOwner := "role:" + botRole.String()
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0xb5}, Revision: 1, Project: project,
		Role:     &protocol.RoleReference{ID: botRole, Revision: 1},
		Worktree: taskWT, Branch: taskBranch, ManagedWorktree: true, Title: "Auto merge feature",
		State: protocol.ProjectTaskWorkSubmitted, DeliveryCommit: taskHead,
		Session: new(protocol.SessionID{0xb6}), Turn: new(protocol.TurnID{0xb7}), Detail: "Implemented and tested", CreatedAt: 100, UpdatedAt: 100,
	}, roleOwner)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}
	if _, err := store.StartTurnReviewAtCommit(item.ID, item.Revision, "Implemented and tested", taskHead); err != nil {
		t.Fatalf("StartTurnReviewAtCommit: %v", err)
	}
	item, _, _ = store.Item(item.ID)

	deskSess := protocol.Session{
		ID: protocol.SessionID{0xb8},
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      assistant.BotDeskAssociation,
			ID:        botRole.String(),
		},
	}
	deskSess.Roles.SelectedRole = botRole
	bgInv := &native.AgentInvocation{Session: deskSess}
	bgInv.Turn.Config.Permission = protocol.PermissionAsk // Even under Ask permission, Bot decides merge!
	bgInv.Turn.Roles.SelectedRole = botRole
	bgInv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: botRole, Revision: 1, Key: "dev", Name: "Dev"}}
	bgInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	return host, svc, store, item, bgInv
}

func TestCompletePreReviewAutoMergesAndCleansWorktreeWithoutAskingBoss(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, bgInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildCompleteTaskPreReviewTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"item":    item.ID,
		"outcome": "done",
		"summary": "功能已实现并通过单测，已合入主分支。",
	})
	res := tool.Execute(t.Context(), native.ToolRequest{ID: "am-ok", Name: "complete_task_pre_review", Arguments: args})
	if res.Error || res.Failure != nil {
		t.Fatalf("auto-merge complete_task_pre_review failed: %+v", res)
	}
	raw, _ := json.Marshal(res.Value)
	if !strings.Contains(string(raw), `"merged":true`) || !strings.Contains(string(raw), `"worktree_removed":true`) {
		t.Fatalf("expected merged+worktree_removed in response, got %s", string(raw))
	}
	after, found, err := store.Item(item.ID)
	if err != nil || !found || after.Status != assistant.Done || after.ManagedWorktree || after.OwnerAsk != "" {
		t.Fatalf("expected Done with cleaned worktree & empty OwnerAsk, got %+v (found=%v err=%v)", after, found, err)
	}
	if !host.removed {
		t.Fatal("expected temporary worktree to be removed")
	}
}

func TestCompletePreReviewAutoMergeConflictPromptsRework(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "merge conflict in main.go"}
	tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, bgInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildCompleteTaskPreReviewTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"item":    item.ID,
		"outcome": "done",
		"summary": "验收通过",
	})
	res := tool.Execute(t.Context(), native.ToolRequest{ID: "am-conflict", Name: "complete_task_pre_review", Arguments: args})
	if res.Failure == nil || !strings.Contains(res.Failure.Message, "return_task_for_rework") {
		t.Fatalf("expected conflict fault guiding return_task_for_rework, got %+v", res)
	}
	after, found, err := store.Item(item.ID)
	if err != nil || !found || after.Status != assistant.InReview {
		t.Fatalf("conflicted task must stay InReview for rework, got %+v (found=%v err=%v)", after, found, err)
	}
}

func TestCompletePreReviewAutoMergeDirtyMainGracefullyDefers(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	host.mainStatus.IndexRevision = nil // Simulate uncommitted edits on main worktree.
	tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, bgInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildCompleteTaskPreReviewTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"item":    item.ID,
		"outcome": "done",
		"summary": "验收通过",
	})
	res := tool.Execute(t.Context(), native.ToolRequest{ID: "am-dirty", Name: "complete_task_pre_review", Arguments: args})
	if res.Error || res.Failure != nil {
		t.Fatalf("dirty main should gracefully defer instead of failing tool: %+v", res)
	}
	after, found, err := store.Item(item.ID)
	if err != nil || !found || after.Status != assistant.InReview || after.OwnerAction != assistant.OwnerActionMerge || !strings.Contains(after.OwnerAsk, item.Branch) {
		t.Fatalf("expected graceful InReview(merge) with branch in OwnerAsk, got %+v", after)
	}
}

func TestCompletePreReviewExplicitMergeStillWaitsForBoss(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, bgInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildCompleteTaskPreReviewTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"item":      item.ID,
		"outcome":   "merge",
		"summary":   "方案有风险，请老板确认后再合并",
		"owner_ask": "是否批准合并此高风险变更？",
	})
	res := tool.Execute(t.Context(), native.ToolRequest{ID: "am-explicit", Name: "complete_task_pre_review", Arguments: args})
	if res.Error || res.Failure != nil {
		t.Fatalf("explicit merge failed: %+v", res)
	}
	after, found, err := store.Item(item.ID)
	if err != nil || !found || after.Status != assistant.InReview || after.OwnerAction != assistant.OwnerActionMerge || host.removed {
		t.Fatalf("explicit outcome=merge must wait for boss without auto-merging: %+v removed=%v", after, host.removed)
	}
}

func TestFinalizeCompletedTaskCleansLingeringDoneWorktree(t *testing.T) {
	project, mainWT, taskWT := protocol.ProjectID{0xc1}, protocol.WorktreeID{0xc2}, protocol.WorktreeID{0xc3}
	host, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	mainBranch, mainHead, mainIdx := "main", "head333333333333333333333333333333333333", "idx-3"
	taskBranch := "task/lingering"
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: &mainIdx}
	host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &taskBranch, Head: &mainHead}

	roleOwner := "role:" + (protocol.RoleID{0xc4}).String()
	_, oldItem, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0xc5}, Revision: 1, Project: project,
		Worktree: taskWT, Branch: taskBranch, ManagedWorktree: true, Title: "Done with lingering WT",
		State: protocol.ProjectTaskWorkSubmitted, DeliveryCommit: mainHead,
		Session: new(protocol.SessionID{0xc6}), Turn: new(protocol.TurnID{0xc7}), Detail: "Done", CreatedAt: 100, UpdatedAt: 100,
	}, roleOwner)
	if err != nil {
		t.Fatalf("import oldItem: %v", err)
	}
	if _, _, err := store.CompletePreReviewStructuredWithDelta(oldItem.ID, oldItem.Revision, "Done", "done", "", nil); err != nil {
		t.Fatalf("mark oldItem Done: %v", err)
	}
	sibling, err := store.Create(assistant.Draft{Project: project, Title: "Sibling done", Owner: roleOwner})
	if err != nil {
		t.Fatalf("create sibling: %v", err)
	}
	sibling, err = store.Move(sibling.ID, sibling.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("move sibling Done: %v", err)
	}

	svc.finalizeCompletedTaskFollowUps(t.Context(), host, sibling)
	if !host.removed {
		t.Fatal("expected lingering Done worktree to be cleaned up on sibling completion")
	}
	after, found, err := store.Item(oldItem.ID)
	if err != nil || !found || after.ManagedWorktree {
		t.Fatalf("expected ManagedWorktree cleared on lingering Done item, got %+v", after)
	}
}
