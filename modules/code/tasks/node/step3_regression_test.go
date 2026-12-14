package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestHandleChannelTurnReplySkipsNonSuccessStatuses(t *testing.T) {
	t.Parallel()
	proj := protocol.ProjectID{0x55, 1}
	host, _, store := newPluginChannelTestHost(t, map[protocol.ProjectID]string{proj: "Guard"})
	team := protocol.NewTeamID()
	host.teams = []protocol.TeamProfile{{ID: team, Revision: 1, Key: "ops", Name: "Ops"}}
	const pkg = "test.im.guard"
	host.actionPkgs[sourceOwnerCommandAction] = []string{pkg}
	source, err := store.SaveProjectSource(assistant.ProjectSource{
		Kind:               assistant.SourceKindPlugin,
		TargetRecipient:    "team:" + team.String(),
		PackageID:          pkg,
		Target:             "room-guard",
		Enabled:            true,
		AllowOwnerCommands: true,
		ExternalMembers: []assistant.ExternalMember{
			{ExternalID: "admin", Name: "Owner", Role: assistant.ExternalMemberOwner},
		},
	}, 0)
	if err != nil {
		t.Fatalf("SaveProjectSource: %v", err)
	}
	statuses := []struct {
		status     protocol.ConversationStatus
		wantQueued bool
	}{
		{protocol.ConversationStatusFailed, false},
		{protocol.ConversationStatusCancelled, false},
		{protocol.ConversationStatusInterrupted, false},
		{protocol.ConversationStatusCompleted, true},
	}
	for i, tc := range statuses {
		ev := "ev-guard-" + strconv.Itoa(i)
		raw, _ := json.Marshal(map[string]any{
			"source_id":    source.ID,
			"event_id":     ev,
			"external_id":  "msg-" + ev,
			"sender_id":    "admin",
			"sender_name":  "Owner",
			"channel_name": "IM",
			"thread_id":    "thread-" + ev,
			"reply_to":     "orig-" + ev,
			"text":         "Run check",
			"direct":       true,
		})
		out, err := (module{}).CallPackageSource(t.Context(), host, pkg, protocol.ProjectID{}, "report_owner_message", raw)
		if err != nil {
			t.Fatalf("report_owner_message(%s): %v", tc.status, err)
		}
		var res map[string]any
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatal(err)
		}
		var turn protocol.TurnID
		if err := turn.UnmarshalText([]byte(res["turn"].(string))); err != nil {
			t.Fatal(err)
		}
		module{}.OnTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
			Turn:      turn,
			Status:    tc.status,
			ReplyText: "partial or final reply",
		})
		eff, canSend, err := store.ClaimSourceEffect(source, "claim-"+ev)
		if err != nil {
			t.Fatalf("ClaimSourceEffect: %v", err)
		}
		gotQueued := canSend && eff.ThreadID == "thread-"+ev
		if gotQueued != tc.wantQueued {
			t.Fatalf("status=%q: claimed=%v (eff=%+v), want %v", tc.status, gotQueued, eff, tc.wantQueued)
		}
	}
}

func TestEnrichDispatchMessageWithReferencedTasksAndReadProjectTaskTool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := assistant.NewStore(t.TempDir())
	projA := protocol.ProjectID{2, 1}
	projB := protocol.ProjectID{2, 2}
	wtA := protocol.WorktreeID{2, 3}
	sessA := protocol.SessionID{2, 4}

	svc := &BoardService{store: store}
	host := &sessionContinueTestHost{
		preReviewTestHost: preReviewTestHost{svc: svc},
	}
	svc.host = host

	_, itemA, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  projA,
		Worktree: wtA,
		Session:  &sessA,
		Title:    "Prior audit",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	})
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed: %v", err)
	}
	if err := store.ApplyExecutionEvent(assistant.ExecutionEvent{
		Node:     host.LocalNodeID(),
		Child:    sessA,
		Sequence: 1,
		State:    assistant.ExecutionDelivered,
		Text:     "Verified 4 findings in sailry-go.",
	}); err != nil {
		t.Fatalf("ApplyExecutionEvent: %v", err)
	}
	itemB, err := store.Create(assistant.Draft{
		Title:   "Other project task",
		Node:    host.LocalNodeID(),
		Project: projB,
		Target:  "main",
	})
	if err != nil {
		t.Fatalf("Create itemB: %v", err)
	}

	msg := referencedTasksContextBlock(svc, host, projA, "Follow up on #T-"+strconv.FormatUint(itemA.ID, 10)+" and ignore #T-"+strconv.FormatUint(itemB.ID, 10)+" from another project.")
	if !strings.Contains(msg, referencedTasksMarker) || !strings.Contains(msg, sessA.String()) || !strings.Contains(msg, "Prior audit") {
		t.Fatalf("referencedTasksContextBlock missing same-project reference metadata: %q", msg)
	}
	if strings.Contains(msg, "Other project task") {
		t.Fatalf("referencedTasksContextBlock leaked foreign project task: %q", msg)
	}

	// Verify read_project_task tool scoping.
	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var spec native.ToolSpec
	for _, s := range catalog.Tools {
		if s.Name == "read_project_task" {
			spec = s
			break
		}
	}
	if spec.Name != "read_project_task" || spec.Initial {
		t.Fatalf("read_project_task spec = %+v, want deferred read_project_task", spec)
	}
	tool, err := buildReadProjectTaskTool(spec, host, svc, projA)
	if err != nil {
		t.Fatal(err)
	}
	okRes := tool.Execute(ctx, native.ToolRequest{Arguments: json.RawMessage(`{"item":` + strconv.FormatUint(itemA.ID, 10) + `}`)})
	if okRes.Error || okRes.Failure != nil {
		t.Fatalf("same-project read_project_task failed: %+v", okRes)
	}
	val := okRes.Value.(map[string]any)
	if val["session_id"] != sessA.String() || val["title"] != "Prior audit" {
		t.Fatalf("unexpected read_project_task value: %+v", val)
	}
	denyRes := tool.Execute(ctx, native.ToolRequest{Arguments: json.RawMessage(`{"item":` + strconv.FormatUint(itemB.ID, 10) + `}`)})
	if !denyRes.Error && denyRes.Failure == nil {
		t.Fatalf("expected foreign-project read_project_task to be denied, got %+v", denyRes)
	}
}

type fakeSteerContinueHost struct {
	sessionContinueTestHost
	guideErr      error
	guidedCalls   []native.ModuleTurn
	guidedPerms   []protocol.Permission
	startedReqs   []native.ModuleSessionStart
	sessionReturn protocol.SessionID
	nextID        byte
}

func (f *fakeSteerContinueHost) GuideModuleTurnWithPermission(_ context.Context, turn native.ModuleTurn, perm protocol.Permission) (protocol.TurnID, bool, error) {
	f.guidedCalls = append(f.guidedCalls, turn)
	f.guidedPerms = append(f.guidedPerms, perm)
	return protocol.TurnID{99}, true, f.guideErr
}

func (f *fakeSteerContinueHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	f.startedReqs = append(f.startedReqs, req)
	f.nextID++
	if len(req.ReuseActiveAssociations) == 0 {
		return protocol.SessionID{0x90, f.nextID}, nil
	}
	if f.sessionReturn != (protocol.SessionID{}) {
		return f.sessionReturn, nil
	}
	return protocol.SessionID{0x80, f.nextID}, nil
}

func TestContinueRunningTaskSteersMidFlightUnlessSwitching(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := assistant.NewStore(t.TempDir())
	proj := protocol.ProjectID{4, 1}
	sessID := protocol.SessionID{4, 2}
	wtID := protocol.WorktreeID{4, 3}
	roleID := protocol.RoleID{4, 4}

	svc := &BoardService{store: store}
	host := &fakeSteerContinueHost{
		sessionContinueTestHost: sessionContinueTestHost{
			preReviewTestHost: preReviewTestHost{svc: svc},
			stats:             native.SessionContextStats{Running: true, ContextTokens: 5000},
			roles:             []protocol.RoleProfile{{ID: roleID, Revision: 1, Key: "dev", Name: "Dev"}},
		},
	}
	svc.host = host

	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  proj,
		Worktree: wtID,
		Session:  &sessID,
		Role:     &protocol.RoleReference{ID: roleID, Revision: 1},
		Title:    "Long running audit",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Mid-flight steering without role/mode/worktree change succeeds.
	res, err := svc.continueTaskSession(ctx, host, nil, item, continueTaskRequest{Message: "Also check sailry-go"})
	if err != nil {
		t.Fatalf("mid-flight steer failed: %v", err)
	}
	if !res.Steered || !res.ReusedSession || res.Session != sessID || len(host.guidedCalls) != 1 {
		t.Fatalf("unexpected steer result: %+v, guided=%d", res, len(host.guidedCalls))
	}
	if res.Item.Status != assistant.InProgress || res.Item.WorkRevision != item.WorkRevision {
		t.Fatalf("steering an active task must not create a new work cycle: before=%+v after=%+v", item, res.Item)
	}

	// 2. Requesting a mode switch while running still returns busy.
	if _, err := svc.continueTaskSession(ctx, host, nil, item, continueTaskRequest{
		Message: "Switch to plan",
		Mode:    protocol.WorkModePlan,
	}); err == nil {
		t.Fatal("expected busy error when switching mode on running session")
	}
}

func TestContinueRunningTaskReopensDoneReviewAndNeedsInput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := assistant.NewStore(t.TempDir())
	proj := protocol.ProjectID{4, 10}
	sessID := protocol.SessionID{4, 11}
	wtID := protocol.WorktreeID{4, 12}
	roleID := protocol.RoleID{4, 13}
	svc := &BoardService{store: store}
	host := &fakeSteerContinueHost{
		sessionContinueTestHost: sessionContinueTestHost{
			preReviewTestHost: preReviewTestHost{svc: svc},
			stats:             native.SessionContextStats{Running: true, ContextTokens: 5000},
			roles:             []protocol.RoleProfile{{ID: roleID, Revision: 1, Key: "dev", Name: "Dev"}},
		},
	}
	svc.host = host
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  proj,
		Worktree: wtID,
		Session:  &sessID,
		Role:     &protocol.RoleReference{ID: roleID, Revision: 1},
		Title:    "Closed task follow-up",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	waiting, _, err := store.MarkNeedsInputWithDelta(item.ID, item.Revision, "Which runner should be used?")
	if err != nil {
		t.Fatalf("mark task as waiting for input: %v", err)
	}
	beforeWorkRevision := waiting.WorkRevision
	result, err := svc.continueTaskSession(ctx, host, nil, waiting, continueTaskRequest{Message: "Use runner #1"})
	if err != nil {
		t.Fatalf("answer task input while its session is active: %v", err)
	}
	if result.Item.Status != assistant.InProgress || result.Item.NeedsInput != "" || result.Item.WorkRevision != beforeWorkRevision+1 {
		t.Fatalf("continuing a waiting task did not clear its prompt and start a fresh work cycle: %+v", result.Item)
	}
	current, _, _ := store.Item(item.ID)

	closed, err := store.Move(current.ID, current.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("close task: %v", err)
	}
	beforeWorkRevision = closed.WorkRevision
	result, err = svc.continueTaskSession(ctx, host, nil, closed, continueTaskRequest{Message: "Resume after closure"})
	if err != nil {
		t.Fatalf("continue closed task: %v", err)
	}
	if !result.Steered || result.Item.Status != assistant.InProgress || result.Item.WorkRevision != beforeWorkRevision+1 {
		t.Fatalf("closed task was not reopened before steering: %+v", result)
	}
	current, _, _ = store.Item(item.ID)
	if current.Status != assistant.InProgress || current.WorkRevision != beforeWorkRevision+1 {
		t.Fatalf("stored closed task was not reopened: %+v", current)
	}

	// A delivery awaiting owner review also starts a new active work cycle when
	// the user explicitly continues it through the task continuation action.
	review, _, err := store.DeliverWithDelta(current.ID, current.Revision, "Previous delivery needs follow-up")
	if err != nil {
		t.Fatalf("move to review: %v", err)
	}
	beforeWorkRevision = review.WorkRevision
	result, err = svc.continueTaskSession(ctx, host, nil, review, continueTaskRequest{Message: "Continue after review"})
	if err != nil {
		t.Fatalf("continue reviewed task: %v", err)
	}
	if !result.Steered || result.Item.Status != assistant.InProgress || result.Item.WorkRevision != beforeWorkRevision+1 || len(host.guidedCalls) != 3 {
		t.Fatalf("reviewed task was not reopened before steering: result=%+v guided=%d", result, len(host.guidedCalls))
	}
}

func TestContinueRunningTaskMarksReopenedTaskFailedWhenSteerRejected(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := assistant.NewStore(t.TempDir())
	proj := protocol.ProjectID{4, 20}
	sessID := protocol.SessionID{4, 21}
	wtID := protocol.WorktreeID{4, 22}
	roleID := protocol.RoleID{4, 23}
	svc := &BoardService{store: store}
	host := &fakeSteerContinueHost{
		sessionContinueTestHost: sessionContinueTestHost{
			preReviewTestHost: preReviewTestHost{svc: svc},
			stats:             native.SessionContextStats{Running: true, ContextTokens: 5000},
			roles:             []protocol.RoleProfile{{ID: roleID, Revision: 1, Key: "dev", Name: "Dev"}},
		},
		guideErr: errors.New("session rejected follow-up"),
	}
	svc.host = host
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  proj,
		Worktree: wtID,
		Session:  &sessID,
		Role:     &protocol.RoleReference{ID: roleID, Revision: 1},
		Title:    "Closed task dispatch rejection",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := store.Move(item.ID, item.Revision, assistant.Done)
	if err != nil {
		t.Fatalf("close task: %v", err)
	}
	if _, err := svc.continueTaskSession(ctx, host, nil, closed, continueTaskRequest{Message: "Resume"}); err == nil {
		t.Fatal("expected steering failure")
	}
	failed, _, _ := store.Item(item.ID)
	if failed.Status != assistant.Failed || !strings.Contains(failed.FailureReason, "Could not queue task continuation") {
		t.Fatalf("reopened task was left in a misleading state after rejection: %+v", failed)
	}
}

func TestResolveOwnerPreReviewSessionRotatesWhenContextLargeOrCompacted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	reused := protocol.SessionID{5, 1}
	roleID := protocol.RoleID{5, 5}
	ownerKey := "role:" + roleID.String()

	host := &fakeSteerContinueHost{
		sessionContinueTestHost: sessionContinueTestHost{
			roles: []protocol.RoleProfile{{ID: roleID, Revision: 1, Key: "lead", Name: "Lead"}},
			stats: native.SessionContextStats{Running: false, ContextTokens: preReviewRotateMaxContextTokens + 100},
		},
		sessionReturn: reused,
	}
	got, err := resolveOwnerPreReviewSession(ctx, host, assistant.Item{}, ownerKey)
	if err != nil {
		t.Fatalf("resolveOwnerPreReviewSession: %v", err)
	}
	if got == reused || len(host.startedReqs) != 2 || len(host.startedReqs[1].ReuseActiveAssociations) != 0 {
		t.Fatalf("expected rotation to fresh session: got=%v reused=%v calls=%d", got, reused, len(host.startedReqs))
	}
}
