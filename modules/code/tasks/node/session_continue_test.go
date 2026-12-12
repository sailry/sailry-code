package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type stubBotPermissionService struct {
	perms map[string]protocol.Permission
}

func (stubBotPermissionService) Close() error { return nil }
func (s stubBotPermissionService) Call(context.Context, protocol.NodeID, protocol.RequestID, protocol.NativeModuleCall) (json.RawMessage, error) {
	perms := s.perms
	if perms == nil {
		perms = map[string]protocol.Permission{}
	}
	raw, _ := json.Marshal(map[string]any{"contact_permissions": perms})
	return raw, nil
}

type sessionContinueTestHost struct {
	preReviewTestHost
	stats        native.SessionContextStats
	roleWindow   uint32
	teamWindow   uint32
	switched     []native.SessionBotSwitch
	onSwitch     func()
	onStart      func()
	onQueue      func()
	rebindErr    error
	started      []native.ModuleSessionStart
	queuedTurns  []native.ModuleTurn
	rebound      [][2]protocol.SessionID
	priorSession *protocol.Session
	roles        []protocol.RoleProfile
	rolesErr     error
	teams        []protocol.TeamProfile
	perms        map[string]protocol.Permission
	nextSess     protocol.SessionID
	nextTurn     protocol.TurnID
}

func (h *sessionContinueTestHost) ModuleService(id string) (native.ModuleService, bool) {
	if id == bot.ModuleID {
		return stubBotPermissionService{perms: h.perms}, true
	}
	if id == assistantModuleID && h.svc != nil {
		return h.svc, true
	}
	return nil, false
}

func (h *sessionContinueTestHost) ListRoles(context.Context) ([]protocol.RoleProfile, error) {
	return h.roles, h.rolesErr
}

func (h *sessionContinueTestHost) ListTeams(context.Context) ([]protocol.TeamProfile, error) {
	return h.teams, nil
}

func (h *sessionContinueTestHost) ReadSessionContextStats(context.Context, protocol.SessionID) (native.SessionContextStats, error) {
	return h.stats, nil
}

func (h *sessionContinueTestHost) ReadRoleContextWindow(context.Context, protocol.RoleReference) (uint32, error) {
	return h.roleWindow, nil
}

func (h *sessionContinueTestHost) ReadRoleContextWindowInTeam(context.Context, protocol.RoleReference, *protocol.TeamID) (uint32, error) {
	if h.teamWindow > 0 {
		return h.teamWindow, nil
	}
	return h.roleWindow, nil
}

func (h *sessionContinueTestHost) RebindProjectTaskWorkSession(_ context.Context, prev, next protocol.SessionID, _ *protocol.RoleReference, _ protocol.WorktreeID) error {
	h.rebound = append(h.rebound, [2]protocol.SessionID{prev, next})
	return h.rebindErr
}

func (h *sessionContinueTestHost) ReadSession(ctx context.Context, id protocol.SessionID) (protocol.Session, error) {
	if h.priorSession != nil && h.priorSession.ID == id {
		return *h.priorSession, nil
	}
	return h.preReviewTestHost.ReadSession(ctx, id)
}

func (h *sessionContinueTestHost) SwitchModuleSessionBot(_ context.Context, req native.SessionBotSwitch) (protocol.Session, error) {
	h.switched = append(h.switched, req)
	if h.onSwitch != nil {
		h.onSwitch()
	}
	sess := protocol.Session{
		ID:       req.Session,
		Worktree: req.Worktree,
	}
	return sess, nil
}

func (h *sessionContinueTestHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	h.started = append(h.started, req)
	if h.onStart != nil {
		h.onStart()
	}
	if h.nextSess == (protocol.SessionID{}) {
		h.nextSess = protocol.SessionID{99}
	}
	return h.nextSess, nil
}

func (h *sessionContinueTestHost) QueueModuleTurnWithPermission(ctx context.Context, req native.ModuleTurn, _ protocol.Permission) (protocol.TurnID, error) {
	if h.nextTurn == (protocol.TurnID{}) {
		h.nextTurn = protocol.TurnID{88}
	}
	h.queuedTurns = append(h.queuedTurns, req)
	if h.onQueue != nil {
		h.onQueue()
	}
	if _, err := h.QueueModuleTurn(ctx, req); err != nil {
		return protocol.TurnID{}, err
	}
	return h.nextTurn, nil
}

func TestShouldReuseSessionForContinueThreshold(t *testing.T) {
	// 40% of 200k = 80k (capped at 100k).
	if !shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 80_000}, 200_000, true) {
		t.Fatal("expected 80k/200k (40%) to reuse")
	}
	if shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 80_001}, 200_000, true) {
		t.Fatal("expected 80,001/200k (>40%) to open fresh session")
	}
	// 1M window: 40% is 400k, capped at 100k.
	if !shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 100_000}, 1_000_000, true) {
		t.Fatal("expected 100k/1M to reuse")
	}
	if shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 100_001}, 1_000_000, true) {
		t.Fatal("expected 100,001/1M (>100k cap) to open fresh session")
	}
	// Compacted, archived, or remote must never reuse.
	if shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 1000, Compacted: true}, 200_000, true) {
		t.Fatal("expected compacted session to open fresh session")
	}
	if shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 1000, Archived: true}, 200_000, true) {
		t.Fatal("expected archived session to open fresh session")
	}
	if shouldReuseSessionForContinue(native.SessionContextStats{ContextTokens: 1000}, 200_000, false) {
		t.Fatal("expected remote session to open fresh session")
	}
}

func TestDispatchProjectTaskContinuesAndSwitchesBotInPlace(t *testing.T) {
	archID := protocol.RoleID{1}
	devID := protocol.RoleID{2}
	projectID := protocol.ProjectID{3}
	wt1 := protocol.WorktreeID{4}
	wt2 := protocol.WorktreeID{5}
	execSess := protocol.SessionID{6}

	host := &sessionContinueTestHost{
		roleWindow: 200_000,
		stats:      native.SessionContextStats{ContextTokens: 12_000, ContextLimit: 200_000},
		roles: []protocol.RoleProfile{
			{ID: archID, Revision: 1, Key: "architect", Name: "Architect", ReadOnly: true},
			{ID: devID, Revision: 2, Key: "fullstack", Name: "Full-Stack Dev", ReadOnly: false},
		},
	}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	work := protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  projectID,
		Worktree: wt1,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: archID, Revision: 1},
		Title:    "Design and build feature X",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed: %v", err)
	}
	// Deliver architecture plan (InProgress -> InReview).
	if err := store.ApplyExecutionEvent(assistant.ExecutionEvent{
		Node:     host.LocalNodeID(),
		Child:    execSess,
		Sequence: 1,
		State:    assistant.ExecutionDelivered,
		Text:     "Plan ready: update foo.go and bar.go",
	}); err != nil {
		t.Fatalf("ApplyExecutionEvent delivered: %v", err)
	}
	item, _, _ = store.Item(item.ID)
	if item.Status != assistant.InReview {
		t.Fatalf("expected InReview after architect delivery, got %s", item.Status)
	}

	// Coordinator calls existing dispatch_project_task with item + new role + idle worktree switch.
	innerCalled := false
	innerTool := native.Tool{
		SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"item":{"type":"integer"},"message":{"type":"string"},"role":{"type":"object"}},"required":["project","message"]}`),
		Execute: func(context.Context, native.ToolRequest) native.ToolResult {
			innerCalled = true
			return native.ToolResult{Value: map[string]any{"ok": true}}
		},
	}
	inv := &native.AgentInvocation{
		Session: protocol.Session{ID: protocol.SessionID{10}},
	}
	inv.Turn.Config.Mode = protocol.WorkModeCode
	wrapped := wrapOrchestratedDispatchTool(innerTool, host, svc, inv, false)
	rawArgs, _ := json.Marshal(map[string]any{
		"project":  projectID.String(),
		"item":     item.ID,
		"message":  "给我按照方案执行",
		"role":     map[string]any{"id": devID.String(), "revision": 2},
		"worktree": wt2.String(),
	})
	if err := wrapped.Prepare(t.Context(), native.ToolRequest{ID: "d1", Name: "dispatch_project_task", Arguments: rawArgs}); err != nil {
		t.Fatalf("Prepare failed: %v", err)
	}
	// A delayed owner review can finish after the executor reports idle.
	host.onSwitch = func() {
		_, _, err := store.CompletePreReviewOutcomeWithDelta(item.ID, item.Revision, "Plan reviewed", assistant.OwnerActionReply, "Continue?")
		if !faultIs(err, protocol.ErrorCodeBusy) {
			t.Errorf("pre-review raced with session switch: %v", err)
		}
	}
	res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "d1", Name: "dispatch_project_task", Arguments: rawArgs})
	if res.Error || res.Failure != nil {
		t.Fatalf("Execute failed: %+v", res)
	}
	if innerCalled {
		t.Fatal("expected existing-session continuation to bypass fresh inner dispatch")
	}
	if len(host.switched) != 1 || host.switched[0].Role.ID != devID || host.switched[0].Worktree != wt2 {
		t.Fatalf("unexpected SwitchModuleSessionBot calls: %+v", host.switched)
	}
	if len(host.queuedTurns) != 1 || host.queuedTurns[0].Session != execSess || host.queuedTurns[0].Message.Text != "给我按照方案执行" {
		t.Fatalf("expected plain follow-up message queued on same session, got %+v", host.queuedTurns)
	}
	after, _, _ := store.Item(item.ID)
	if after.Status != assistant.InProgress || after.Owner != "role:"+devID.String() || after.WorkExecutor != "role:"+devID.String() || after.Worktree != wt2 {
		t.Fatalf("unexpected card after switch: %+v", after)
	}

	// Verify subsequent delivery from the new Bot cleanly transitions InProgress -> InReview (not fenced).
	if err := store.ApplyExecutionEvent(assistant.ExecutionEvent{
		Node:     host.LocalNodeID(),
		Child:    execSess,
		Sequence: 2,
		State:    assistant.ExecutionDelivered,
		Text:     "Implementation complete and tests pass",
	}); err != nil {
		t.Fatalf("ApplyExecutionEvent second delivery: %v", err)
	}
	delivered, _, _ := store.Item(item.ID)
	if delivered.Status != assistant.InReview || !strings.Contains(delivered.Delivery, "Implementation complete") {
		t.Fatalf("expected second delivery to move card to InReview, got %+v", delivered)
	}
	host.onSwitch = nil
	if _, err := svc.continueTaskSession(t.Context(), host, inv, item, continueTaskRequest{Message: "Stale continuation", Mode: protocol.WorkModeFlagship}); !faultIs(err, protocol.ErrorCodeConflict) || len(host.switched) != 1 || len(host.queuedTurns) != 1 {
		t.Fatalf("stale card changed the session: err=%v switches=%d turns=%d", err, len(host.switched), len(host.queuedTurns))
	}
}

func TestDispatchProjectTaskOpensFreshSessionWhenContextTooLarge(t *testing.T) {
	archID := protocol.RoleID{11}
	devID := protocol.RoleID{12}
	projectID := protocol.ProjectID{13}
	wt1 := protocol.WorktreeID{14}
	execSess := protocol.SessionID{15}
	freshSess := protocol.SessionID{16}

	host := &sessionContinueTestHost{
		roleWindow: 200_000,
		stats:      native.SessionContextStats{ContextTokens: 95_000, ContextLimit: 200_000}, // > 40% of 200k (80k)
		nextSess:   freshSess,
		roles: []protocol.RoleProfile{
			{ID: archID, Revision: 1, Key: "architect", Name: "Architect", ReadOnly: true},
			{ID: devID, Revision: 1, Key: "fullstack", Name: "Full-Stack Dev", ReadOnly: false},
		},
	}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	work := protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  projectID,
		Worktree: wt1,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: archID, Revision: 1},
		Title:    "Big task",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed: %v", err)
	}

	innerTool := native.Tool{SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"item":{"type":"integer"},"message":{"type":"string"},"role":{"type":"object"}}}`)}
	inv := &native.AgentInvocation{
		Session: protocol.Session{ID: protocol.SessionID{10}},
	}
	inv.Turn.Config.Mode = protocol.WorkModeCode
	wrapped := wrapOrchestratedDispatchTool(innerTool, host, svc, inv, false)
	rawArgs, _ := json.Marshal(map[string]any{
		"project": projectID.String(),
		"item":    item.ID,
		"message": "按方案执行",
		"role":    map[string]any{"id": devID.String(), "revision": 1},
	})
	res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "d2", Name: "dispatch_project_task", Arguments: rawArgs})
	if res.Error || res.Failure != nil {
		t.Fatalf("Execute failed: %+v", res)
	}
	if len(host.started) != 1 || host.started[0].Start.Worktree == nil || *host.started[0].Start.Worktree != wt1 {
		t.Fatalf("expected fresh session following existing worktree wt1, got %+v", host.started)
	}
	if host.started[0].Start.Role == nil || host.started[0].Start.Role.ID != devID {
		t.Fatalf("expected fresh session assigned to devID, got %+v", host.started[0].Start.Role)
	}
	after, _, _ := store.Item(item.ID)
	if after.Assignment != freshSess || after.Owner != "role:"+devID.String() {
		t.Fatalf("expected card relinked to freshSess, got %+v", after)
	}
}

func TestReturnTaskForReworkWithRoleAndBusyRejection(t *testing.T) {
	archID := protocol.RoleID{21}
	devID := protocol.RoleID{22}
	projectID := protocol.ProjectID{23}
	wt1 := protocol.WorktreeID{24}
	execSess := protocol.SessionID{25}

	host := &sessionContinueTestHost{
		roleWindow: 200_000,
		stats:      native.SessionContextStats{ContextTokens: 5_000, Running: true},
		roles: []protocol.RoleProfile{
			{ID: archID, Revision: 1, Key: "architect", Name: "Architect", ReadOnly: true},
			{ID: devID, Revision: 1, Key: "fullstack", Name: "Full-Stack Dev", ReadOnly: false},
		},
	}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	work := protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  projectID,
		Worktree: wt1,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: archID, Revision: 1},
		Title:    "Rework role switch",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed: %v", err)
	}

	inv := &native.AgentInvocation{
		Session: protocol.Session{ID: protocol.SessionID{10}},
	}
	inv.Turn.Config.Mode = protocol.WorkModeCode
	reworkTool, err := buildReturnTaskForReworkTool(catalogSpec(t, "return_task_for_rework"), host, svc, inv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildReturnTaskForReworkTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"item":     item.ID,
		"feedback": "按方案执行",
		"role":     map[string]any{"id": devID.String(), "revision": 1},
	})
	// Running session must fail with ErrorCodeBusy.
	if err := reworkTool.Prepare(t.Context(), native.ToolRequest{ID: "rw-busy", Name: "return_task_for_rework", Arguments: args}); err == nil {
		t.Fatal("expected busy error while session is running")
	}
	// Once idle, return_task_for_rework with role switches Bot in-place.
	host.stats.Running = false
	res := reworkTool.Execute(t.Context(), native.ToolRequest{ID: "rw-ok", Name: "return_task_for_rework", Arguments: args})
	if res.Error || res.Failure != nil {
		t.Fatalf("return_task_for_rework with role failed: %+v", res)
	}
	if len(host.switched) != 1 || host.switched[0].Role.ID != devID {
		t.Fatalf("expected SwitchModuleSessionBot to devID, got %+v", host.switched)
	}

	// Single-Bot contact cannot switch a task to a different Bot (existing assignment rule preserved).
	singleBotInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{29},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.BotDeskAssociation,
				ID:        archID.String(),
			},
		},
	}
	singleBotInv.Turn.Config.Mode = protocol.WorkModeCode
	singleBotInv.Turn.Roles.SelectedRole = archID
	singleBotInv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: archID, Revision: 1, Key: "architect", Name: "Architect"}}
	if _, _, err := resolveTaskSwitchRole(t.Context(), host, singleBotInv, &protocol.RoleReference{ID: devID, Revision: 1}); err == nil {
		t.Fatal("expected single-Bot contact to be forbidden from switching to another Bot")
	}
}

func TestDispatchProjectTaskContinueEnforcesRevisionTeamAndNewBotPermission(t *testing.T) {
	archID := protocol.RoleID{31}
	devID := protocol.RoleID{32}
	projectID := protocol.ProjectID{33}
	wt1 := protocol.WorktreeID{34}
	execSess := protocol.SessionID{35}
	freshSess := protocol.SessionID{36}

	host := &sessionContinueTestHost{
		roleWindow: 200_000,
		stats:      native.SessionContextStats{ContextTokens: 150_000}, // forces fresh session
		nextSess:   freshSess,
		perms: map[string]protocol.Permission{
			"role:" + archID.String(): protocol.PermissionFull,
			"role:" + devID.String():  protocol.PermissionAsk,
		},
		roles: []protocol.RoleProfile{
			{ID: archID, Revision: 1, Key: "architect", Name: "Architect", ReadOnly: true},
			{ID: devID, Revision: 1, Key: "junior", Name: "Junior Dev", ReadOnly: false},
		},
	}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	work := protocol.ProjectTaskWork{
		ID:       protocol.NewRequestID(),
		Project:  projectID,
		Worktree: wt1,
		Session:  &execSess,
		Role:     &protocol.RoleReference{ID: archID, Revision: 1},
		Title:    "Permission boundary test",
		State:    protocol.ProjectTaskWorkInProgress,
		Revision: 1,
	}
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailed: %v", err)
	}

	innerTool := native.Tool{SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"item":{"type":"integer"},"revision":{"type":"integer"},"message":{"type":"string"},"role":{"type":"object"},"team":{"type":"object"}}}`)}
	inv := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{37}}}
	inv.Turn.Config.Mode = protocol.WorkModeCode
	wrapped := wrapOrchestratedDispatchTool(innerTool, host, svc, inv, false)

	// 1. Stale revision must fail with revision conflict.
	staleArgs, _ := json.Marshal(map[string]any{
		"project": projectID.String(), "item": item.ID, "revision": item.Revision + 99,
		"message": "按方案执行", "role": map[string]any{"id": devID.String(), "revision": 1},
	})
	if err := wrapped.Prepare(t.Context(), native.ToolRequest{ID: "stale", Name: "dispatch_project_task", Arguments: staleArgs}); err == nil {
		t.Fatal("expected stale revision error")
	}

	// 2. Passing team on existing-session continuation must fail clearly.
	teamArgs, _ := json.Marshal(map[string]any{
		"project": projectID.String(), "item": item.ID, "message": "按方案执行",
		"team": map[string]any{"id": protocol.TeamID{9}.String()},
	})
	if err := wrapped.Prepare(t.Context(), native.ToolRequest{ID: "team", Name: "dispatch_project_task", Arguments: teamArgs}); err == nil {
		t.Fatal("expected error when passing team to continue existing session")
	}

	// 3. Fresh-session fallback must inherit the NEW Bot's Ask permission, NOT old Bot's Full!
	// Also verify "role:<uuid>" prefix is accepted cleanly without failing UUID decode.
	okArgs, _ := json.Marshal(map[string]any{
		"project": projectID.String(), "item": item.ID, "revision": item.Revision,
		"message": "按方案执行", "role": map[string]any{"id": "role:" + devID.String(), "revision": 1},
	})
	res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "fresh-perm", Name: "dispatch_project_task", Arguments: okArgs})
	if res.Error || res.Failure != nil {
		t.Fatalf("Execute failed: %+v", res)
	}
	if len(host.started) != 1 || host.started[0].Start.Config == nil || host.started[0].Start.Config.Permission != protocol.PermissionAsk {
		t.Fatalf("expected new session to receive Junior Dev's Ask permission (no privilege escalation), got %+v", host.started)
	}
}

func TestContinueTaskFreshSessionPreservesFlagshipModelInheritanceRebindAndGroupOwner(t *testing.T) {
	leadID := protocol.RoleID{41}
	memberAID := protocol.RoleID{42}
	memberBID := protocol.RoleID{43}
	teamID := protocol.TeamID{44}
	projectID := protocol.ProjectID{45}
	wt1 := protocol.WorktreeID{46}
	execSess := protocol.SessionID{47}
	freshSess := protocol.SessionID{48}
	provA := protocol.ProviderID{51}
	provB := protocol.ProviderID{52}

	host := &sessionContinueTestHost{
		roleWindow: 200_000,
		stats:      native.SessionContextStats{ContextTokens: 150_000}, // forces fresh session
		nextSess:   freshSess,
		priorSession: &protocol.Session{
			ID: execSess,
			Config: protocol.SessionConfig{
				Provider: provA,
				Model:    "model-a",
				Mode:     protocol.WorkModeFlagship,
			},
		},
		perms: map[string]protocol.Permission{
			"role:" + leadID.String():    protocol.PermissionFull,
			"role:" + memberAID.String(): protocol.PermissionFull,
			"role:" + memberBID.String(): protocol.PermissionFull,
		},
		roles: []protocol.RoleProfile{
			{ID: leadID, Revision: 1, Key: "lead", Name: "Lead", Model: &protocol.RoleModel{Provider: provB, Model: "lead-model"}},
			{ID: memberAID, Revision: 1, Key: "dev-a", Name: "Dev A"},
			{ID: memberBID, Revision: 1, Key: "dev-b", Name: "Dev B"},
		},
		teams: []protocol.TeamProfile{
			{ID: teamID, Revision: 1, Name: "Dev Group", Lead: &leadID, Members: []protocol.RoleID{leadID, memberAID, memberBID}},
		},
	}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	work := protocol.ProjectTaskWork{
		ID:          protocol.NewRequestID(),
		Project:     projectID,
		Worktree:    wt1,
		Session:     &execSess,
		Role:        &protocol.RoleReference{ID: memberAID, Revision: 1},
		SourceGroup: &teamID,
		Title:       "Group flagship task",
		State:       protocol.ProjectTaskWorkInProgress,
		Revision:    1,
	}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), work, "role:"+leadID.String())
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}

	inv := &native.AgentInvocation{Session: protocol.Session{ID: protocol.SessionID{49}}}
	res, err := svc.continueTaskSession(t.Context(), host, inv, item, continueTaskRequest{
		Message: "Continue with Member B",
		Role:    &protocol.RoleReference{ID: memberBID, Revision: 1},
	})
	if err != nil {
		t.Fatalf("continueTaskSession: %v", err)
	}
	if res.ReusedSession || res.Session != freshSess {
		t.Fatalf("expected fresh session %s, got %+v", freshSess, res)
	}
	// 1. Group Lead ownership must be preserved while WorkExecutor switches to Member B.
	if res.Item.Owner != "role:"+leadID.String() {
		t.Fatalf("group lead owner clobbered: got %q, want role:%s", res.Item.Owner, leadID)
	}
	if res.Item.WorkExecutor != "role:"+memberBID.String() {
		t.Fatalf("work executor = %q, want role:%s", res.Item.WorkExecutor, memberBID)
	}
	// 2. Prior Flagship mode must be preserved (not downgraded to code).
	if len(host.started) != 1 || host.started[0].Start.Config == nil || host.started[0].Start.Config.Mode != protocol.WorkModeFlagship {
		t.Fatalf("expected flagship mode preserved, got %+v", host.started)
	}
	// 3. Unset Member B inherits Group Lead's model (provB / lead-model).
	if host.started[0].Start.Config.Provider != provB || host.started[0].Start.Config.Model != "lead-model" {
		t.Fatalf("expected inherited group lead model, got %+v", host.started[0].Start.Config)
	}
	// 4. project_task_work.session must be rebound from execSess to freshSess.
	if len(host.rebound) != 1 || host.rebound[0][0] != execSess || host.rebound[0][1] != freshSess {
		t.Fatalf("expected RebindProjectTaskWorkSession(%s -> %s), got %+v", execSess, freshSess, host.rebound)
	}
	// 5. parseOptionalWorkMode accepts plugin modes (pkg/mode).
	if got, err := parseOptionalWorkMode(t.Context(), host, "acme/research"); err != nil || got != "acme/research" {
		t.Fatalf("parseOptionalWorkMode plugin mode = (%q, %v), want acme/research", got, err)
	}
}

func continuationFixture(t *testing.T) (*BoardService, *sessionContinueTestHost, *recordedChannelSink, assistant.Item) {
	t.Helper()
	host := &sessionContinueTestHost{roles: []protocol.RoleProfile{{ID: protocol.RoleID{1}, Revision: 1}}}
	sink := &recordedChannelSink{}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host, channels: assistant.NewFeedbackDispatcher(sink)}
	host.svc = svc
	_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: protocol.ProjectID{2}, Worktree: protocol.WorktreeID{3},
		Session: new(protocol.SessionID{4}), Role: &protocol.RoleReference{ID: host.roles[0].ID, Revision: 1},
		Title: "Resume review", Message: "Fix test failures without changing public APIs.", State: protocol.ProjectTaskWorkInProgress, Revision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Deliver(item.ID, item.Revision, "Previous delivery")
	if err != nil {
		t.Fatal(err)
	}
	return svc, host, sink, item
}

func TestContinueTaskFreshModelExecutor(t *testing.T) {
	host := &sessionContinueTestHost{stats: native.SessionContextStats{Compacted: true}}
	svc := &BoardService{store: assistant.NewStore(t.TempDir()), host: host}
	host.svc = svc
	_, item, _, err := svc.store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: protocol.ProjectID{2}, Worktree: protocol.WorktreeID{3},
		Session: new(protocol.SessionID{4}), ModelExecutor: true, Title: "Continue work",
		State: protocol.ProjectTaskWorkInProgress, Revision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.continueTaskSession(t.Context(), host, nil, item, continueTaskRequest{Message: "Review again"})
	if err != nil || got.ReusedSession || got.Session == item.Assignment || got.Item.WorkExecutor != assistant.OwnerModel ||
		len(host.started) != 1 || len(host.rebound) != 1 || len(host.queuedTurns) != 1 {
		t.Fatalf("fresh model execution: %v starts=%d rebinds=%d turns=%d", err, len(host.started), len(host.rebound), len(host.queuedTurns))
	}
	start := host.started[0].Start
	if start.Execution != protocol.ConversationExecutionModel || start.Role != nil || start.Team != nil || start.Config.Permission != protocol.PermissionAsk {
		t.Fatalf("unexpected model session: %+v", start)
	}
}

func TestContinueTaskFreshRequiresOriginalExecutor(t *testing.T) {
	for _, name := range []string{"deleted", "catalog unavailable"} {
		t.Run(name, func(t *testing.T) {
			svc, host, sink, item := continuationFixture(t)
			host.stats.Compacted = true
			role := host.roles[0]
			role.ReadOnly = true
			host.roles = nil
			if name == "catalog unavailable" {
				host.rolesErr = errors.New("catalog unavailable")
			}
			req := continueTaskRequest{Message: "Review again"}
			_, err := svc.continueTaskSession(t.Context(), host, nil, item, req)
			if (host.rolesErr == nil && !faultIs(err, protocol.ErrorCodeNotFound)) || (host.rolesErr != nil && !errors.Is(err, host.rolesErr)) ||
				len(host.started) != 0 || len(host.rebound) != 0 || len(host.queuedTurns) != 0 || len(sink.events) != 0 {
				t.Fatalf("unresolved role fallback: %v starts=%d rebinds=%d turns=%d", err, len(host.started), len(host.rebound), len(host.queuedTurns))
			}
			if current, found, err := svc.store.Item(item.ID); err != nil || !found || current != item {
				t.Fatalf("unresolved role changed task: %+v %v", current, err)
			}
			host.roles, host.rolesErr = []protocol.RoleProfile{role}, nil
			if _, err := svc.continueTaskSession(t.Context(), host, nil, item, req); err != nil {
				t.Fatal(err)
			}
			if len(host.started) != 1 || host.started[0].Start.Role == nil || host.started[0].Start.Role.ID != role.ID || host.started[0].Start.Config.Mode != protocol.WorkModePlan {
				t.Fatalf("recovered read-only role: %+v", host.started)
			}
		})
	}
}

func TestContinueTaskFreshRebindFailureAndRetry(t *testing.T) {
	svc, host, sink, item := continuationFixture(t)
	host.stats.Compacted = true
	item, _, err := svc.store.CompletePreReviewOutcomeWithDelta(item.ID, item.Revision, "Reviewed", assistant.OwnerActionReply, "Continue?")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.store.UpsertTaskBlockedInbox(item.Project, item.ID, item.WorkRevision, item.Assignment, "Stopped", "", item.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.store.UpsertTaskApprovalInbox(item.Project, item.ID, item.Assignment, protocol.ApprovalID{1}, "Approve", "", item.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	host.rebindErr = errors.New("lost rebind reply")
	host.onStart = func() {
		if _, err := svc.store.SetProgress(item.ID, item.Revision, "racing edit"); !faultIs(err, protocol.ErrorCodeBusy) {
			t.Errorf("unguarded session start: %v", err)
		}
	}
	req := continueTaskRequest{Message: "Fix the tests"}
	if _, err := svc.continueTaskSession(t.Context(), host, nil, item, req); !errors.Is(err, host.rebindErr) {
		t.Fatalf("missing rebind failure: %v", err)
	}
	if current, found, err := svc.store.Item(item.ID); err != nil || !found || current != item {
		t.Fatalf("failed rebind changed the card: %+v, %v", current, err)
	}
	if len(host.started) != 1 || host.started[0].Start.Message.Text != "" || len(host.queuedTurns) != 0 || len(sink.events) != 0 {
		t.Fatalf("execution began before rebind: starts=%+v turns=%+v feedback=%+v", host.started, host.queuedTurns, sink.events)
	}
	if inbox, err := svc.store.ListInbox(item.Project, false); err != nil || len(inbox) != 3 {
		t.Fatalf("failed rebind lost previous inbox items: %+v, %v", inbox, err)
	}
	host.rebindErr = nil
	host.onQueue = func() {
		current, _, err := svc.store.Item(item.ID)
		if err != nil || current.Assignment != host.nextSess || current.Status != assistant.InProgress || len(sink.events) != 0 {
			t.Fatalf("unexpected state at queue admission: %+v, %v, feedback=%+v", current, err, sink.events)
		}
	}
	got, err := svc.continueTaskSession(t.Context(), host, nil, item, req)
	if err != nil || got.Session != host.nextSess || got.Turn != host.nextTurn || got.ReusedSession {
		t.Fatalf("retry: %+v, %v", got, err)
	}
	if inbox, err := svc.store.ListInbox(item.Project, false); err != nil || len(inbox) != 0 {
		t.Fatalf("successful handoff left stale inbox items: %+v, %v", inbox, err)
	}
	if len(host.started) != 2 || host.started[0].IdempotencyKey == "" || host.started[0].IdempotencyKey != host.started[1].IdempotencyKey ||
		len(host.rebound) != 2 || host.rebound[0] != host.rebound[1] {
		t.Fatalf("retry changed session setup: starts=%+v rebinds=%+v", host.started, host.rebound)
	}
	if len(host.queuedTurns) != 1 || host.queuedTurns[0].Session != host.nextSess ||
		!strings.Contains(host.queuedTurns[0].Message.Text, "Fix test failures without changing public APIs.") ||
		!strings.Contains(host.queuedTurns[0].Message.Text, item.Delivery) || !strings.HasSuffix(host.queuedTurns[0].Message.Text, req.Message) ||
		len(sink.events) != 1 || sink.events[0].Kind != protocol.TaskFeedbackStarted {
		t.Fatalf("unexpected continuation: turns=%+v feedback=%+v", host.queuedTurns, sink.events)
	}
	if _, err := svc.continueTaskSession(t.Context(), host, nil, item, req); !faultIs(err, protocol.ErrorCodeConflict) || len(host.started) != 2 {
		t.Fatalf("stale retry started another session: %v", err)
	}
}

func TestContinueTaskQueueFailureRecordsReasonWithoutStartedFeedback(t *testing.T) {
	svc, host, sink, item := continuationFixture(t)
	host.queueErr = permissionDenied("contact permission changed")
	host.onQueue = func() {
		current, _, err := svc.store.Item(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.store.SetProgress(item.ID, current.Revision, "racing edit"); !faultIs(err, protocol.ErrorCodeBusy) {
			t.Errorf("unguarded turn admission: %v", err)
		}
	}
	if _, err := svc.continueTaskSession(t.Context(), host, nil, item, continueTaskRequest{Message: "Continue"}); !errors.Is(err, host.queueErr) {
		t.Fatalf("missing queue failure: %v", err)
	}
	current, _, err := svc.store.Item(item.ID)
	if err != nil || current.Status != assistant.Failed || !strings.Contains(current.FailureReason, "contact permission changed") ||
		len(host.queuedTurns) != 1 || len(sink.events) != 0 {
		t.Fatalf("failed queue: item=%+v err=%v turns=%+v feedback=%+v", current, err, host.queuedTurns, sink.events)
	}
}

func TestContinueTaskRetriesAmbiguousAdmissionWithSameKey(t *testing.T) {
	svc, host, sink, item := continuationFixture(t)
	host.queueErr = errors.New("lost admission reply")
	host.onQueue = func() {
		if len(sink.events) != 0 {
			t.Fatal("started feedback preceded confirmed turn admission")
		}
		if len(host.queuedTurns) == 2 {
			host.queueErr = nil
		}
	}
	got, err := svc.continueTaskSession(t.Context(), host, nil, item, continueTaskRequest{Message: "Continue"})
	if err != nil || !got.ReusedSession || got.Turn != host.nextTurn || len(host.queuedTurns) != 2 ||
		host.queuedTurns[0].IdempotencyKey == "" || host.queuedTurns[0].IdempotencyKey != host.queuedTurns[1].IdempotencyKey ||
		len(sink.events) != 1 || sink.events[0].Kind != protocol.TaskFeedbackStarted {
		t.Fatalf("admission retry: %+v, %v, turns=%+v feedback=%+v", got, err, host.queuedTurns, sink.events)
	}
}

func TestContinueTaskLegacyAssignmentWithoutWorkReceipt(t *testing.T) {
	host := &sessionContinueTestHost{}
	store := assistant.NewStore(t.TempDir())
	svc := &BoardService{store: store, host: host}
	host.svc = svc
	item, err := store.Create(assistant.Draft{
		Node: host.LocalNodeID(), Project: protocol.ProjectID{1}, Owner: "role:developer", Title: "Legacy assignment",
	})
	if err != nil {
		t.Fatal(err)
	}
	source := protocol.SessionID{2}
	host.sessionsByID = map[protocol.SessionID]protocol.Session{source: {ID: source}}
	item, err = store.LinkAssignment(item.ID, item.Revision, assistant.Assignment{
		Node: item.Node, Project: item.Project, Session: source, Child: protocol.SessionID{3},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.continueTaskSession(t.Context(), host, nil, item, continueTaskRequest{Message: "Continue"})
	if err != nil {
		t.Fatal(err)
	}
	current, found, err := store.Item(item.ID)
	if err != nil || !found || current != got.Item || current.WorkRevision != 0 || current.Status != assistant.InProgress {
		t.Fatalf("unexpected legacy card after continuation: %+v, %v", current, err)
	}
}
