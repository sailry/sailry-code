package tasksnode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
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
	if _, err = store.StartTurnReview(followUp.ID, followUp.Revision, "Verified"); err != nil {
		t.Fatal(err)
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

type mergePermissionHost struct {
	*fakeWorktreeCommandHost
	authority native.ModuleService
	checkRoot string
}

func (h *mergePermissionHost) ReadProjectCatalog(ctx context.Context) (protocol.ProjectsCatalog, error) {
	page, err := h.fakeWorktreeCommandHost.ReadProjectCatalog(ctx)
	page.Projects = []protocol.Project{{ID: h.project, Path: h.checkRoot}}
	for i := range page.Worktrees {
		page.Worktrees[i].Path = h.checkRoot
	}
	return page, err
}

func (h *mergePermissionHost) ModuleService(id string) (native.ModuleService, bool) {
	if id == bot.ModuleID && h.authority != nil {
		return h.authority, true
	}
	return nil, false
}

func (h *mergePermissionHost) setPermission(t *testing.T, target string, permission protocol.Permission) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"target": target, "permission": permission})
	if _, err := h.authority.Call(t.Context(), h.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "set_permission", Input: raw}); err != nil {
		t.Fatal(err)
	}
}

func seedAutoMergePreReviewFixture(t *testing.T) (*mergePermissionHost, *BoardService, *assistant.Store, assistant.Item, *native.AgentInvocation) {
	t.Helper()
	return seedAutoMergePreReviewState(t, false)
}

func seedAutoMergePreReviewState(t *testing.T, interrupted bool) (*mergePermissionHost, *BoardService, *assistant.Store, assistant.Item, *native.AgentInvocation) {
	t.Helper()
	project, mainWT, taskWT := protocol.ProjectID{0xb1}, protocol.WorktreeID{0xb2}, protocol.WorktreeID{0xb3}
	base, svc, store := newWorktreeTestHost(t, project, mainWT, taskWT)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	host := &mergePermissionHost{base, openTaskBotAuthority(t), root}
	if err := os.Mkdir(filepath.Join(host.checkRoot, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host.checkRoot, ".git", "HEAD"), []byte("ref: refs/heads/task/auto-merge\n"), 0600); err != nil {
		t.Fatal(err)
	}
	mainBranch, mainHead, mainIdx := "main", "base111111111111111111111111111111111111", "idx-1"
	taskBranch, taskHead := "task/auto-merge", "rev2222222222222222222222222222222222222"
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &mainBranch, Head: &mainHead, IndexRevision: &mainIdx}
	host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: &taskBranch, Head: &taskHead}

	botRole := protocol.RoleID{0xb4}
	host.roles = []protocol.RoleProfile{{ID: botRole, Revision: 1, Key: "dev", Name: "Dev"}}
	roleOwner := "role:" + botRole.String()
	state := protocol.ProjectTaskWorkSubmitted
	if interrupted {
		state = protocol.ProjectTaskWorkInProgress
	}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0xb5}, Revision: 1, Project: project,
		Role:     &protocol.RoleReference{ID: botRole, Revision: 1},
		Worktree: taskWT, Branch: taskBranch, ManagedWorktree: true, Title: "Auto merge feature",
		State: state, DeliveryCommit: taskHead,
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
	host.setPermission(t, roleOwner, protocol.PermissionFull)
	execution := protocol.Session{ID: item.Assignment}
	execution.Config.Permission = protocol.PermissionFull
	host.storedSessions = map[protocol.SessionID]protocol.Session{item.Assignment: execution}
	bgInv.Turn.Config.Permission = protocol.PermissionFull
	bgInv.Turn.Roles.SelectedRole = botRole
	bgInv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: botRole, Revision: 1, Key: "dev", Name: "Dev"}}
	bgInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	return host, svc, store, item, bgInv
}

func TestCompletePreReviewAutoMergesAndCleansWorktreeWithoutAskingBoss(t *testing.T) {
	for _, scenario := range []string{"submitted", "lost reply"} {
		t.Run(scenario, func(t *testing.T) {
			host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
			item = checkedMergeDelivery(t, store, item)
			if scenario == "lost reply" {
				host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "reply lost"}
				host.commitOnError = true
			}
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
			if err != nil || !found || after.Status != assistant.Done || after.ManagedWorktree || after.OwnerAsk != "" || !strings.Contains(after.PreReviewNote, "功能已实现并通过单测") {
				t.Fatalf("expected Done with cleaned worktree & empty OwnerAsk, got %+v (found=%v err=%v)", after, found, err)
			}
			if !host.removed {
				t.Fatal("expected temporary worktree to be removed")
			}
		})
	}
}

func TestInterruptedPreReviewRequiresDeliveryCommit(t *testing.T) {
	host, svc, store, item, _ := seedAutoMergePreReviewState(t, true)
	item, err := store.StartTurnReview(item.ID, item.Revision, "Work interrupted")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), host, item, item.Revision, false, true); err == nil || slices.Contains(host.commands, "merge_git_branch") {
		t.Fatalf("merged an uncommitted delivery: %v %v", err, host.commands)
	}
	if receipt, err := store.TaskMerge(item.ID); err != nil || receipt != (assistant.TaskMerge{}) {
		t.Fatalf("unexpected receipt: %+v %v", receipt, err)
	}
}

func TestInterruptedPreReviewWaitsForReworkAdmission(t *testing.T) {
	host, svc, store, item, _ := seedAutoMergePreReviewFixture(t)
	returned, err := store.Return(item.ID, item.Revision, "Please add tests")
	if err != nil {
		t.Fatal(err)
	}
	pending, err := store.StartTurnReviewAtCommit(item.ID, returned.Revision, "Interrupted", item.ReviewCommit)
	if err != nil || pending.LocalReworkRevision == 0 {
		t.Fatalf("expected pending rework: %v, %v", pending.LocalReworkRevision, err)
	}
	if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), host, pending, pending.Revision, false, true); err == nil || slices.Contains(host.commands, "merge_git_branch") {
		t.Fatalf("submitted a merge before rework admission: %v %v", host.commands, err)
	}
	if _, _, err := store.CompletePreReviewOutcomeWithDelta(item.ID, pending.Revision, "Interrupted", assistant.OwnerActionMerge, "Merge it"); err == nil {
		t.Fatal("fallback bypassed rework admission")
	}
	if receipt, err := store.TaskMerge(item.ID); err != nil || receipt.Pending() {
		t.Fatalf("left receipt: %+v %v", receipt, err)
	}
}

func TestPreReviewDefersBlockedTargetWithoutRework(t *testing.T) {
	for _, reason := range []string{"not admitted", "active merge"} {
		t.Run(reason, func(t *testing.T) {
			host, svc, store, item, inv := seedAutoMergePreReviewFixture(t)
			item = checkedMergeDelivery(t, store, item)
			host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeConflict, Message: "finish the current Git operation before merging"}
			if reason == "not admitted" {
				host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "reply lost"}
				host.ancestryErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "offline"}
				if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), host, item, item.Revision, false, true); err == nil {
					t.Fatal("expected unknown outcome")
				}
				host.ancestryErr = nil
				host.outcome.Kind = "not_admitted"
			} else {
				host.gitOperation = new("merge")
			}
			tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, inv, protocol.ProjectID{})
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(map[string]any{"item": item.ID, "outcome": "done", "summary": "Delivery checked"})
			res := tool.Execute(t.Context(), native.ToolRequest{ID: "defer", Name: "complete_task_pre_review", Arguments: args})
			if res.Error || res.Failure != nil {
				t.Fatalf("requested rework for unchanged source: %+v", res.Failure)
			}
			after, _, err := store.Item(item.ID)
			receipt, rerr := store.TaskMerge(item.ID)
			if err != nil || rerr != nil || after.RequestedReviewAction() != assistant.OwnerActionMerge || receipt != (assistant.TaskMerge{}) || host.removed {
				t.Fatalf("missing owner merge: %q %+v %v %v", after.RequestedReviewAction(), receipt, err, rerr)
			}
			if strings.Count(strings.Join(host.commands, ","), "merge_git_branch") != 1 || slices.Contains(host.commands, "run_git_action") {
				t.Fatalf("replayed or aborted a merge: %v", host.commands)
			}
		})
	}
}

func TestPreReviewRecoveryCannotSubmitAfterReceiptRelease(t *testing.T) {
	host, svc, store, item, _ := seedAutoMergePreReviewFixture(t)
	item = checkedMergeDelivery(t, store, item)
	host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "lost"}
	host.ancestryErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "offline"}
	if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), host, item, item.Revision, false, true); err == nil {
		t.Fatal("expected unknown outcome")
	}
	original, err := store.TaskMerge(item.ID)
	if err != nil || !original.Pending() {
		t.Fatalf("missing pending receipt: %v %v", original, err)
	}
	host.ancestryErr = nil
	host.outcome.Kind = "not_admitted"
	if _, err := svc.mergeTaskWorktreePinned(t.Context(), host, item, item.Revision, false, true, &original); err == nil {
		t.Fatal("accepted a request that was never admitted")
	}
	host.commands = nil
	host.mergeErr = nil
	if _, err := svc.mergeTaskWorktreePinned(t.Context(), host, item, item.Revision, false, true, &original); err == nil || len(host.commands) != 0 {
		t.Fatalf("stale recovery submitted a new request: %v %v", err, host.commands)
	}
}

func TestPreReviewMergeRecovery(t *testing.T) {
	for _, scenario := range []string{"completed", "not_admitted", "admitted", "unrecorded"} {
		t.Run(scenario, func(t *testing.T) {
			host, svc, store, item, _ := seedAutoMergePreReviewState(t, scenario != "completed")
			item = checkedMergeDelivery(t, store, item)
			turn := protocol.TurnID{0x88}
			if err := store.RecordPreReviewTurn(item.ID, item.Revision, turn); err != nil {
				t.Fatal(err)
			}
			host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "reply lost"}
			host.commitOnError = scenario == "completed"
			host.ancestryErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "offline"}
			if _, err := svc.mergeTaskWorktreeWithOptions(t.Context(), host, item, item.Revision, false, true); err == nil {
				t.Fatal("expected unknown outcome")
			}
			// A later downgrade must not suppress recovery of the original request.
			host.setPermission(t, item.Owner, protocol.PermissionAsk)
			host.ancestryErr = nil
			host.outcome.Kind = scenario
			host.commands = nil
			fresh := BoardService{store: store, host: host}
			fresh.recoverPendingPreReviews(t.Context())
			after, _, err := store.Item(item.ID)
			receipt, rerr := store.TaskMerge(item.ID)
			if err != nil || rerr != nil || slices.Contains(host.commands, "merge_git_branch") {
				t.Fatalf("replayed merge: %v %v %v", err, rerr, host.commands)
			}
			switch scenario {
			case "completed":
				if after.Status != assistant.Done || !receipt.Accepted || after.PreReviewNote != item.Delivery {
					t.Fatalf("merged delivery left pending: %+v", after)
				}
			case "not_admitted":
				if !after.NeedsOwnerReview() || after.RequestedReviewAction() != assistant.OwnerActionMerge || receipt != (assistant.TaskMerge{}) {
					t.Fatalf("missing owner decision: %+v", after)
				}
			default:
				if after.PreReviewStatus != assistant.PreReviewPending || receipt.RequestID != host.request.ID || receipt.Accepted || host.removed {
					t.Fatalf("unconfirmed receipt lost: %+v", receipt)
				}
			}
		})
	}
}

func TestCompletePreReviewAutoMergeConflictPauses(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	item = checkedMergeDelivery(t, store, item)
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
	if res.Failure != nil || res.Error {
		t.Fatalf("merge conflict must not trigger a retry: %+v", res)
	}
	after, found, err := store.Item(item.ID)
	if err != nil || !found || !after.NeedsOwnerReview() || after.OwnerAction != assistant.OwnerActionMerge || !strings.Contains(after.OwnerAsk, "merge conflict") || host.removed || after.ReviewCommit != item.ReviewCommit {
		t.Fatalf("conflict must preserve the pinned delivery: %+v (%v)", after, err)
	}
}

func TestAutomaticMergeRequiresSubmittedAuthorizedDelivery(t *testing.T) {
	for _, scenario := range []string{"unconfigured", "checks removed", "checks changed", "interrupted", "revoked", "missing authority", "ask session", "open question", "implicit outcome", "moved head"} {
		t.Run(scenario, func(t *testing.T) {
			host, svc, store, item, inv := seedAutoMergePreReviewState(t, scenario == "interrupted")
			if scenario != "unconfigured" {
				item = checkedMergeDelivery(t, store, item)
			}
			req := map[string]any{"item": item.ID, "outcome": "done", "summary": "Delivery reported"}
			switch scenario {
			case "checks removed", "checks changed":
				charter, _, err := store.ReadCharter(item.Project)
				if err != nil {
					t.Fatal(err)
				}
				charter.AcceptanceCommands = ""
				if scenario == "checks changed" {
					charter.AcceptanceCommands = "git diff --check"
				}
				if _, err := store.SaveCharter(charter, charter.Revision); err != nil {
					t.Fatal(err)
				}
			case "revoked":
				host.setPermission(t, item.Owner, protocol.PermissionAsk)
			case "missing authority":
				host.authority = nil
			case "ask session":
				session := host.storedSessions[item.Assignment]
				session.Config.Permission = protocol.PermissionAsk
				host.storedSessions[item.Assignment] = session
			case "open question":
				req["owner_ask"] = "Which environment?"
			case "implicit outcome":
				delete(req, "outcome")
			case "moved head":
				host.taskStatus.Head = new("other")
			}
			tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, inv, protocol.ProjectID{})
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(req)
			res := tool.Execute(t.Context(), native.ToolRequest{ID: "hold", Name: "complete_task_pre_review", Arguments: args})
			after, _, err := store.Item(item.ID)
			if err != nil || res.Failure != nil || !after.NeedsOwnerReview() || host.removed || slices.Contains(host.commands, "merge_git_branch") || after.ReviewCommit != item.ReviewCommit {
				t.Fatalf("unsafe review: %v %+v %+v %v", err, res.Failure, after, host.commands)
			}
		})
	}
}

type revokeDuringMergeHost struct {
	*mergePermissionHost
	revoke func()
}

func (h *revokeDuringMergeHost) RunLocalWorkspaceCommand(ctx context.Context, cmd protocol.Command) (protocol.Output, error) {
	out, err := h.mergePermissionHost.RunLocalWorkspaceCommand(ctx, cmd)
	if h.revoke != nil && cmd.Kind == "inspect_git" && cmd.Data.(*protocol.CommandInspectGitPayload).Worktree == h.mainWT {
		h.revoke()
		h.revoke = nil
	}
	return out, err
}

func TestAutomaticMergeRechecksPermissionAfterGitInspection(t *testing.T) {
	for _, scenario := range []string{"session", "authority"} {
		t.Run(scenario, func(t *testing.T) {
			base, svc, store, item, inv := seedAutoMergePreReviewFixture(t)
			item = checkedMergeDelivery(t, store, item)
			host := &revokeDuringMergeHost{mergePermissionHost: base, revoke: func() {
				if scenario == "authority" {
					base.setPermission(t, item.Owner, protocol.PermissionAsk)
					return
				}
				session := base.storedSessions[item.Assignment]
				session.Config.Permission = protocol.PermissionAsk
				base.storedSessions[item.Assignment] = session
			}}
			tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, inv, protocol.ProjectID{})
			if err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(map[string]any{"item": item.ID, "outcome": "done", "summary": "Ready"})
			res := tool.Execute(t.Context(), native.ToolRequest{ID: "revoked", Name: "complete_task_pre_review", Arguments: args})
			after, _, err := store.Item(item.ID)
			if err != nil || res.Error || res.Failure != nil || host.revoke != nil || !after.NeedsOwnerReview() || host.removed || slices.Contains(host.commands, "merge_git_branch") {
				t.Fatalf("merge after permission change: %v %+v status=%s commands=%v", err, res.Failure, after.Status, host.commands)
			}
			if receipt, err := store.TaskMerge(item.ID); err != nil || receipt != (assistant.TaskMerge{}) {
				t.Fatalf("unauthorized merge receipt: %+v %v", receipt, err)
			}
		})
	}
}

func TestCompletePreReviewAutoMergeDirtyMainGracefullyDefers(t *testing.T) {
	host, svc, store, item, bgInv := seedAutoMergePreReviewFixture(t)
	item = checkedMergeDelivery(t, store, item)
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
	item = checkedMergeDelivery(t, store, item)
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

func TestBatchAutomaticMergeChecksEachExecution(t *testing.T) {
	host, svc, store, item, _ := seedAutoMergePreReviewFixture(t)
	item = checkedMergeDelivery(t, store, item)
	const batch = "mixed-merge"
	_, other, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: item.Project, Title: "Separate task",
		Role:     &protocol.RoleReference{ID: host.roles[0].ID, Revision: 1},
		Worktree: protocol.WorktreeID{24}, Branch: "task/other", ManagedWorktree: true, State: protocol.ProjectTaskWorkSubmitted,
		DeliveryCommit: "othercommit", Session: new(protocol.SessionID{25}), Turn: new(protocol.TurnID{26}), Detail: "Other result", CreatedAt: 100, UpdatedAt: 100,
	}, item.Owner)
	if err != nil {
		t.Fatal(err)
	}
	other = checkedMergeDelivery(t, store, other)
	execution := protocol.Session{ID: other.Assignment}
	execution.Config.Permission = protocol.PermissionAsk
	host.storedSessions[other.Assignment] = execution
	for _, id := range []uint64{item.ID, other.ID} {
		if _, err = store.AttachOrchestration(id, batch, assistant.BatchGoalParallel, ""); err != nil {
			t.Fatal(err)
		}
	}
	items, ready, err := store.BatchReadyForSynthesis(batch, item.BatchScope())
	if err != nil || !ready || len(items) != 2 {
		t.Fatalf("batch not ready: %v %+v", err, items)
	}
	res := completeTestBatchReview(t, host, svc, items, "done")
	first, _, _ := store.Item(item.ID)
	second, _, _ := store.Item(other.ID)
	if res.Failure != nil || first.Status != assistant.Done || !second.NeedsOwnerReview() || second.OwnerAction != assistant.OwnerActionMerge || second.ReviewCommit != other.ReviewCommit || strings.Count(strings.Join(host.commands, ","), "merge_git_branch") != 1 {
		t.Fatalf("unexpected mixed outcome: %+v %s %s %s %v", res.Failure, first.Status, second.Status, second.OwnerAction, host.commands)
	}
}

func completeTestBatchReview(t *testing.T, host *mergePermissionHost, svc *BoardService, items []assistant.Item, outcome string) native.ToolResult {
	t.Helper()
	item := items[0]
	batch := item.BatchID
	inv := &native.AgentInvocation{Session: protocol.Session{Association: &protocol.ConversationAssociation{
		Namespace: "sailry-code", Kind: ownerPreReviewAssociationKind, ID: item.Owner,
	}}}
	inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: batchSynthesisOriginLabel}
	inv.Message.ExternalSender = &protocol.ConversationExternalSender{ExternalID: batchSynthesisSenderPrefix + item.Project.String() + ":" + batchDeliverySignature(items) + ":" + batch}
	tool, err := buildCompleteBatchSynthesisTool(catalogSpec(t, "complete_batch_synthesis"), host, svc, inv)
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"batch_id": batch, "summary": "Two results", "outcome": outcome})
	return tool.Execute(t.Context(), native.ToolRequest{Arguments: args})
}

func TestStaleMainCheckoutCannotCompleteReview(t *testing.T) {
	for _, scope := range []string{"single", "batch"} {
		for _, outcome := range []string{"done", "merge", ""} {
			t.Run(scope+"/"+outcome, func(t *testing.T) {
				host, svc, store, isolated, inv := seedAutoMergePreReviewFixture(t)
				isolated = checkedMergeDelivery(t, store, isolated)
				_, main, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
					ID: protocol.NewRequestID(), Revision: 1, Project: isolated.Project, Title: "Main checkout",
					Role:     &protocol.RoleReference{ID: host.roles[0].ID, Revision: 1},
					Worktree: host.mainWT, Branch: "main", State: protocol.ProjectTaskWorkSubmitted,
					Session: new(protocol.SessionID{25}), Turn: new(protocol.TurnID{26}), Detail: "Ready",
				}, isolated.Owner)
				if err != nil {
					t.Fatal(err)
				}
				main = recordCheckedCommit(t, store, main, *host.mainStatus.Head)
				if err := svc.checkAcceptanceCurrent(t.Context(), host, main); err != nil {
					t.Fatal(err)
				}
				host.mainStatus.Head = new("new-head")
				var res native.ToolResult
				if scope == "batch" {
					const batch = "changed-main"
					for _, it := range []assistant.Item{isolated, main} {
						if _, err := store.AttachOrchestration(it.ID, batch, assistant.BatchGoalParallel, ""); err != nil {
							t.Fatal(err)
						}
					}
					items, ready, err := store.BatchReadyForSynthesis(batch, isolated.BatchScope())
					if err != nil || !ready || len(items) != 2 {
						t.Fatalf("batch unavailable: %v %v", ready, err)
					}
					res = completeTestBatchReview(t, host, svc, items, outcome)
				} else {
					tool, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, inv, protocol.ProjectID{})
					if err != nil {
						t.Fatal(err)
					}
					args, _ := json.Marshal(map[string]any{"item": main.ID, "summary": "Ready", "outcome": outcome})
					res = tool.Execute(t.Context(), native.ToolRequest{Arguments: args})
				}
				after, _, err := store.Item(main.ID)
				if err != nil || res.Error || res.Failure != nil || after.Status != assistant.InReview || after.Acceptance.State != "blocked" {
					t.Fatalf("stale review: %v %v %s %+v", res.Failure, err, after.Status, after.Acceptance)
				}
				retried := recordCheckedCommit(t, store, after, *host.mainStatus.Head)
				if !retried.NeedsOwnerReview() || retried.RequestedReviewAction() != assistant.OwnerActionConfirm || retried.DeliveryVersion != main.DeliveryVersion {
					t.Fatalf("recheck lost the owner's decision: %q %q", retried.PreReviewStatus, retried.OwnerAction)
				}
			})
		}
	}
}

func TestBatchAutomaticMergeRecoversOnlyExistingRequest(t *testing.T) {
	host, svc, store, item, _ := seedAutoMergePreReviewFixture(t)
	item = checkedMergeDelivery(t, store, item)
	if _, err := store.AttachOrchestration(item.ID, "resume-merge", assistant.BatchGoalParallel, ""); err != nil {
		t.Fatal(err)
	}
	items, ready, err := store.BatchReadyForSynthesis("resume-merge", item.BatchScope())
	if err != nil || !ready || len(items) != 1 {
		t.Fatalf("missing batch: %v %v", ready, err)
	}
	host.mergeErr = &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "reply lost"}
	host.commitOnError = true
	host.ancestryErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "offline"}
	res := completeTestBatchReview(t, host, svc, items, "done")
	receipt, err := store.TaskMerge(item.ID)
	if res.Failure != nil || err != nil || !receipt.Automatic || !receipt.Pending() {
		t.Fatalf("missing pending receipt: %v %+v %v", res.Failure, receipt, err)
	}
	ch, _, err := store.ReadCharter(item.Project)
	if err != nil {
		t.Fatal(err)
	}
	ch.AcceptanceCommands = ""
	if _, err := store.SaveCharter(ch, ch.Revision); err != nil {
		t.Fatal(err)
	}
	host.commands, host.ancestryErr = nil, nil
	fresh := BoardService{store: store, host: host}
	fresh.recoverPendingPreReviews(t.Context())
	fresh.recoverPendingPreReviews(t.Context())
	after, _, err := store.Item(item.ID)
	if err != nil || after.Status != assistant.Done || !after.BatchSynthesized || after.PreReviewNote == "" || slices.Contains(host.commands, "merge_git_branch") {
		t.Fatalf("merge recovery: %s %q %v %v", after.Status, after.PreReviewNote, host.commands, err)
	}
}
