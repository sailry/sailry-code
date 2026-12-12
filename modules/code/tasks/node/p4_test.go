package tasksnode

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func uint64Ptr(v uint64) *uint64 { return &v }
func int64Ptr(v int64) *int64    { return &v }

type p4ToolHost struct {
	fakeCommandCenterHost
	user protocol.User
}

func (h *p4ToolHost) CurrentUser(_ context.Context) (protocol.User, error) {
	if h.user.ID == (protocol.UserID{}) {
		return protocol.User{ID: protocol.UserID{1}, Local: true, State: "active"}, nil
	}
	return h.user, nil
}

func (h *p4ToolHost) authorizedProjects() map[protocol.ProjectID]string {
	return h.projects
}

func (h *p4ToolHost) ScopedTool(_ *native.AgentInvocation, cfg native.ScopedToolConfig) (native.Tool, error) {
	return native.Tool{
		Definition:      fantasy.FunctionTool{Name: cfg.Spec.Name},
		TurnInstruction: cfg.TurnInstruction,
	}, nil
}

func TestP4ActAutonomyStandingGrantPromptsAndToolGating(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{7}
	projA := protocol.ProjectID{1, 1}
	projB := protocol.ProjectID{2, 2}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	expires := now.Add(48 * time.Hour).UnixMilli()
	expired := now.Add(-time.Minute).UnixMilli()
	revoked := now.Add(-time.Second).UnixMilli()

	host := &p4ToolHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID: nodeID,
			now:    now,
			projects: map[protocol.ProjectID]string{
				projA: "Alpha",
				projB: "Beta",
			},
		},
	}
	svc := &BoardService{host: host, store: store}

	charterAct, err := store.SaveCharter(assistant.Charter{
		Project:   projA,
		Lead:      assistant.LeadBot,
		Goal:      "Ship Alpha autonomously",
		Autonomy:  assistant.AutonomyAct,
		Heartbeat: 30,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Inactive standing grant -> lead turn context reports INACTIVE.
	ctxInactive := buildLeadTurnContext(context.Background(), host, svc, projA, "Alpha", charterAct, true)
	if !strings.Contains(ctxInactive.Text, "Autonomy: act") ||
		!strings.Contains(ctxInactive.Text, "INACTIVE") ||
		!strings.Contains(ctxInactive.Text, "one-time owner approval") ||
		!strings.Contains(ctxInactive.Text, "only the owner moves tasks to Done") {
		t.Fatalf("unexpected inactive act lead context:\n%s", ctxInactive.Text)
	}

	// 2. Irrelevant/inactive grants (expired, exhausted, revoked, other project, other operation) still report INACTIVE.
	host.standingGrants = []protocol.StandingApproval{
		{
			ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
			Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
			MaxUses: uint64Ptr(3), Uses: 3, CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
			Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
			ExpiresAtMs: int64Ptr(expired), CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: protocol.NewStandingApprovalID(), Revision: 2, Module: assistantModuleID,
			Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
			RevokedAtMs: int64Ptr(revoked), CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
			Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projB},
			MaxUses: uint64Ptr(10), Uses: 0, CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
			Operation: protocol.ToolOperationCreateProjectTodo, Scope: protocol.StandingApprovalScope{Project: &projA},
			CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
		},
	}
	ctxStillInactive := buildLeadTurnContext(context.Background(), host, svc, projA, "Alpha", charterAct, true)
	if !strings.Contains(ctxStillInactive.Text, "INACTIVE") {
		t.Fatalf("expired/exhausted/revoked/foreign grants falsely reported ACTIVE:\n%s", ctxStillInactive.Text)
	}

	// 3. Add active all-project grant + project-scoped grant -> project-scoped takes priority with remaining uses & expiry.
	allGrant := protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
		Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{},
		CreatedAtMs: now.Add(-2 * time.Hour).UnixMilli(),
	}
	projGrant := protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
		Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projA},
		MaxUses: uint64Ptr(5), Uses: 2, ExpiresAtMs: int64Ptr(expires),
		CreatedAtMs: now.Add(-time.Hour).UnixMilli(),
	}
	host.standingGrants = append(host.standingGrants, allGrant, projGrant)

	ctxActive := buildLeadTurnContext(context.Background(), host, svc, projA, "Alpha", charterAct, true)
	if !strings.Contains(ctxActive.Text, "ACTIVE") ||
		!strings.Contains(ctxActive.Text, "project-scoped") ||
		!strings.Contains(ctxActive.Text, "3/5 uses remaining") ||
		!strings.Contains(ctxActive.Text, "2026-11-30 12:00 UTC") ||
		!strings.Contains(ctxActive.Text, "+1 more active") {
		t.Fatalf("unexpected active act lead context:\n%s", ctxActive.Text)
	}

	// 4. Heartbeat & lead.event prompts include standing grant status (active vs inactive) and Done owner-only rule.
	hbActive := heartbeatWakePrompt(projA, "Alpha", charterAct, assistant.ProjectDigest{}, nil, nil, 0, []protocol.StandingApproval{projGrant}, now)
	if !strings.Contains(hbActive, "triage and start the work") || !strings.Contains(hbActive, "ACTIVE") || !strings.Contains(hbActive, "3/5 uses remaining") || !strings.Contains(hbActive, "only the owner moves tasks to Done") {
		t.Fatalf("unexpected active heartbeat prompt:\n%s", hbActive)
	}
	hbInactive := heartbeatWakePrompt(projA, "Alpha", charterAct, assistant.ProjectDigest{}, nil, nil, 2, nil, now)
	if !strings.Contains(hbInactive, "INACTIVE") || !strings.Contains(hbInactive, "one-time owner approval") || !strings.Contains(hbInactive, "上次还有 2 条没处理") {
		t.Fatalf("unexpected inactive heartbeat prompt:\n%s", hbInactive)
	}
	event := leadEventWakePrompt(projA, "Alpha", charterAct, nil, nil)
	if !strings.Contains(event, "Autonomy is act") || !strings.Contains(event, "Do not answer for the owner") || strings.Contains(event, "return_task_for_rework") {
		t.Fatalf("unexpected lead event guidance: %s", event)
	}

	// 5. ToolsForTurn in AutonomyAct: allows write/dispatch tools, never offers Done/accept, withholds writes on End meeting & plan mode.
	toolNamesFor := func(inv *native.AgentInvocation) []string {
		p2Host := &struct {
			*p4ToolHost
			svc *BoardService
		}{p4ToolHost: host, svc: svc}
		// Attach boardServiceLookup via wrapper below.
		_ = p2Host
		tools, err := (module{}).ToolsForTurn(context.Background(), &p4BoardHost{p4ToolHost: host, svc: svc}, inv)
		if err != nil {
			t.Fatalf("ToolsForTurn failed: %v", err)
		}
		names := make([]string, 0, len(tools))
		for _, tl := range tools {
			names = append(names, tl.Definition.Name)
		}
		return names
	}

	makeLeadInv := func(mode protocol.WorkMode, endMeeting bool) *native.AgentInvocation {
		inv := &native.AgentInvocation{}
		inv.Session.ID = protocol.SessionID{0x77}
		inv.Session.Association = &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      protocol.ProjectLeadAssociationKind,
			ID:        "project:" + projA.String(),
		}
		inv.Session.Roles.Execution = protocol.ConversationExecutionModel
		inv.Turn.Config.Mode = mode
		if endMeeting {
			inv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: endMeetingOriginLabel}
		}
		return inv
	}

	actTools := toolNamesFor(makeLeadInv(protocol.WorkModeCode, false))
	for _, want := range []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation", "list_triage_items", "triage_external_item"} {
		if !slices.Contains(actTools, want) {
			t.Fatalf("AutonomyAct missing expected tool %q: %v", want, actTools)
		}
	}
	for _, name := range actTools {
		if strings.Contains(name, "accept") || strings.Contains(name, "done") {
			t.Fatalf("AutonomyAct exposed unexpected accept/done tool %q", name)
		}
	}

	triage := makeLeadInv(protocol.WorkModeCode, false)
	triage.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: leadEventOrigin().Label}
	triageTools := toolNamesFor(triage)
	for _, name := range []string{"return_task_for_rework", "complete_task_pre_review", "answer_task_question", "dispatch_project_task", "create_project_todo", "resolve_escalation"} {
		if slices.Contains(triageTools, name) {
			t.Fatalf("lead triage exposed %q: %v", name, triageTools)
		}
	}
	for _, name := range []string{"post_project_report", "escalate_to_owner"} {
		if !slices.Contains(triageTools, name) {
			t.Fatalf("missing triage tool %q", name)
		}
	}

	// End meeting & plan mode MUST still withhold write/dispatch tools even under AutonomyAct.
	for label, inv := range map[string]*native.AgentInvocation{
		"end_meeting": makeLeadInv(protocol.WorkModeCode, true),
		"plan_mode":   makeLeadInv(protocol.WorkModePlan, false),
	} {
		restricted := toolNamesFor(inv)
		for _, forbidden := range []string{"dispatch_project_task", "create_project_todo", "assign_task_owner", "triage_external_item"} {
			if slices.Contains(restricted, forbidden) {
				t.Fatalf("%s unexpectedly offered write/dispatch tool %q: %v", label, forbidden, restricted)
			}
		}
	}

	// 6. filterDispatchStandingGrants excludes unauthorized/inactive grants and sorts project-scoped before all-project.
	projHidden := protocol.ProjectID{9, 9}
	host.standingGrants = append(host.standingGrants, protocol.StandingApproval{
		ID: protocol.NewStandingApprovalID(), Revision: 1, Module: assistantModuleID,
		Operation: protocol.ToolOperationStartProjectTask, Scope: protocol.StandingApprovalScope{Project: &projHidden},
		CreatedAtMs: now.Add(-time.Minute).UnixMilli(),
	})
	filteredA := filterDispatchStandingGrants(host.standingGrants, &projA, now.UnixMilli())
	if len(filteredA) != 2 || filteredA[0].ID != projGrant.ID || filteredA[1].ID != allGrant.ID {
		t.Fatalf("filterDispatchStandingGrants(projA) = %+v, want [projGrant, allGrant]", filteredA)
	}
	for _, g := range filteredA {
		if g.Scope.Project != nil && *g.Scope.Project == projHidden {
			t.Fatalf("filterDispatchStandingGrants leaked unauthorized project grant: %+v", g)
		}
	}

	// 7. handleHeartbeatWake & handleLeadEventWake inject live standing grant status into queued AutonomyAct turns.
	if _, err := store.Create(assistant.Draft{
		Title: "Unowned Alpha todo", Node: nodeID, Project: projA,
	}); err != nil {
		t.Fatal(err)
	}
	wakeHost := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:         nodeID,
			now:            now,
			projects:       map[protocol.ProjectID]string{projA: "Alpha"},
			standingGrants: []protocol.StandingApproval{projGrant},
		},
		svc: svc,
	}
	payloadRaw, _ := json.Marshal(briefWakePayload{Project: projA.String()})
	if err := handleHeartbeatWake(context.Background(), wakeHost, native.WakeEvent{
		ID: protocol.EventID{0x91}, Topic: wakeTopicHeartbeat, Payload: payloadRaw,
	}); err != nil {
		t.Fatalf("handleHeartbeatWake failed: %v", err)
	}
	if len(wakeHost.turns) != 1 || !strings.Contains(wakeHost.turns[0].Message.Text, "ACTIVE") || !strings.Contains(wakeHost.turns[0].Message.Text, "3/5 uses remaining") {
		t.Fatalf("heartbeat wake turn missing ACTIVE standing grant details: %+v", wakeHost.turns)
	}
	// Clear standing grants and add a new board change -> next heartbeat wake turn reports INACTIVE.
	wakeHost.standingGrants = nil
	if _, err := store.Create(assistant.Draft{
		Title: "Follow-up Alpha todo", Node: nodeID, Project: projA,
	}); err != nil {
		t.Fatal(err)
	}
	if err := handleHeartbeatWake(context.Background(), wakeHost, native.WakeEvent{
		ID: protocol.EventID{0x92}, Topic: wakeTopicHeartbeat, Payload: payloadRaw,
	}); err != nil {
		t.Fatalf("handleHeartbeatWake #2 failed: %v", err)
	}
	if len(wakeHost.turns) != 2 || !strings.Contains(wakeHost.turns[1].Message.Text, "INACTIVE") {
		t.Fatalf("heartbeat wake turn #2 missing INACTIVE standing grant details: %+v", wakeHost.turns)
	}
}

type p4BoardHost struct {
	*p4ToolHost
	svc *BoardService
}

func (h *p4BoardHost) boardService() *BoardService { return h.svc }
