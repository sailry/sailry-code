package tasksnode

import (
	"context"
	"encoding/json"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

// These test doubles exercise the enhanced admission contract, not the pinned Host.
type isolatedPreReviewHost struct {
	*preReviewTestHost
	botSvc native.ModuleService
}

func newIsolatedPreReviewHost(t *testing.T, base *preReviewTestHost) *isolatedPreReviewHost {
	t.Helper()
	return &isolatedPreReviewHost{base, openTaskBotAuthority(t)}
}

func openTaskBotAuthority(t *testing.T) native.ModuleService {
	t.Helper()
	svc, err := bot.Module().(native.ModuleServiceProvider).OpenModuleService(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func (h *isolatedPreReviewHost) ModuleService(id string) (native.ModuleService, bool) {
	if id == bot.ModuleID {
		return h.botSvc, h.botSvc != nil
	}
	return h.svc, id == assistantModuleID && h.svc != nil
}

type isolatedWorkHost struct {
	*workHost
	permission protocol.Permission
}

func (h *isolatedWorkHost) QueueModuleTurnWithPermission(ctx context.Context, req native.ModuleTurn, perm protocol.Permission) (protocol.TurnID, error) {
	h.permission = perm
	return h.QueueModuleTurn(ctx, req)
}
func (h *isolatedPreReviewHost) QueueModuleTurnWithPermission(ctx context.Context, req native.ModuleTurn, _ protocol.Permission) (protocol.TurnID, error) {
	return h.QueueModuleTurn(ctx, req)
}
func (h *lostReworkReplyHost) QueueModuleTurnWithPermission(ctx context.Context, req native.ModuleTurn, _ protocol.Permission) (protocol.TurnID, error) {
	return h.QueueModuleTurn(ctx, req)
}

type botPermissionTestHost struct {
	preReviewTestHost
	botSvc      native.ModuleService
	permissions []protocol.Permission
}

func (h *botPermissionTestHost) QueueModuleTurnWithPermission(ctx context.Context, req native.ModuleTurn, perm protocol.Permission) (protocol.TurnID, error) {
	h.permissions = append(h.permissions, perm)
	return h.QueueModuleTurn(ctx, req)
}

func (h *botPermissionTestHost) ModuleService(moduleID string) (native.ModuleService, bool) {
	if moduleID == bot.ModuleID && h.botSvc != nil {
		return h.botSvc, true
	}
	if moduleID == assistantModuleID && h.svc != nil {
		return h.svc, true
	}
	return nil, false
}

func TestUnifiedContactPermissionAndReusedSessionSync(t *testing.T) {
	ctx := t.Context()
	profileDir := t.TempDir()
	store := assistant.NewStore(profileDir)
	svc := &BoardService{store: store}

	// Open a real Harness bot module service so bot.ContactExecutionPermission
	// resolves live permission changes made via Bot UI/actions.
	botMod, ok := bot.Module().(native.ModuleServiceProvider)
	if !ok {
		t.Fatal("bot.Module() does not implement native.ModuleServiceProvider")
	}
	botSvc, err := botMod.OpenModuleService(ctx, profileDir)
	if err != nil {
		t.Fatalf("bot OpenModuleService: %v", err)
	}
	t.Cleanup(func() { _ = botSvc.Close() })

	host := &botPermissionTestHost{
		preReviewTestHost: preReviewTestHost{
			p2FakeHost: p2FakeHost{svc: svc},
		},
		botSvc: botSvc,
	}

	teamID := protocol.NewTeamID()
	target := "team:" + teamID.String()

	// Tasks store has Smart; initially bot module also defaults to Smart.
	if err := store.SetContactPermission(target, protocol.PermissionSmart); err != nil {
		t.Fatalf("store.SetContactPermission: %v", err)
	}
	permFn := svc.executorPermissionForContact(host, target)
	if got := permFn(protocol.ProjectID{}); got == nil || *got != protocol.PermissionSmart {
		t.Fatalf("initial executorPermissionForContact = %v, want smart", got)
	}

	// User switches Bot/Group permission to Full via Harness bot module service
	// without touching tasks's own store.
	rawPayload, _ := json.Marshal(map[string]any{
		"target":     target,
		"permission": protocol.PermissionFull,
	})
	if _, err := botSvc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{
		Module: bot.ModuleID,
		Action: "set_permission",
		Scope:  protocol.NativeModuleScopeProfile,
		Input:  rawPayload,
	}); err != nil {
		t.Fatalf("bot set_permission: %v", err)
	}

	// 1. Live permission resolver & dispatch closure immediately observe Full.
	if got := svc.resolveContactPermission(host, target); got != protocol.PermissionFull {
		t.Fatalf("resolveContactPermission = %q, want full", got)
	}
	if got := permFn(protocol.ProjectID{}); got == nil || *got != protocol.PermissionFull {
		t.Fatalf("live executorPermissionForContact = %v, want full", got)
	}
	// Without the authority, even a Smart mirror cannot grant autonomy.
	if got := svc.resolveContactPermission(nil, target); got != protocol.PermissionAsk {
		t.Fatalf("fallback resolveContactPermission(nil) = %q, want ask", got)
	}

	// 2. queueLocalRework passes live PermissionFull on QueueModuleTurn.
	projID := protocol.ProjectID{0x11}
	execSess := protocol.SessionID{0x22}
	item, err := store.Create(assistant.Draft{
		Project: projID,
		Title:   "Follow-up audit",
		Owner:   target,
	})
	if err != nil {
		t.Fatalf("store.Create: %v", err)
	}
	host.sessionsByID = map[protocol.SessionID]protocol.Session{execSess: {ID: execSess, Config: protocol.SessionConfig{Permission: protocol.PermissionFull}}}
	item.Node = host.LocalNodeID()
	item.Assignment = execSess
	item.SourceGroup = target
	item.ReviewNote = "Re-check with full permissions"
	item.LocalReworkRevision = 1
	if _, err := svc.queueLocalRework(ctx, host, item); err != nil {
		t.Fatalf("queueLocalRework: %v", err)
	}
	if len(host.turns) != 1 {
		t.Fatalf("expected 1 queued turn from queueLocalRework, got %d", len(host.turns))
	}
	if host.turns[0].Message.ExternalSender == nil {
		t.Fatal("missing captured permission guard")
	}

	// 3. answer_task_question passes live PermissionFull on QueueModuleTurn.
	if _, _, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID:            protocol.NewRequestID(),
		Revision:      1,
		Project:       projID,
		ExecutionNode: new(host.LocalNodeID()),
		SourceGroup:   &teamID,
		Session:       &execSess,
		Turn:          new(protocol.TurnID{0x33}),
		Title:         "Needs answer",
		State:         protocol.ProjectTaskWorkNeedsInput,
		Detail:        "Should I run the full test suite?",
	}, target); err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}
	inv := &native.AgentInvocation{}
	inv.Run.Turn = protocol.TurnID{0x44}
	tool, err := buildAnswerTaskQuestionTool(catalogSpec(t, "answer_task_question"), host, svc, inv, protocol.ProjectID{}, false)
	if err != nil {
		t.Fatalf("buildAnswerTaskQuestionTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{
		"session": execSess.String(),
		"answer":  "Yes, run all checks.",
	})
	res := tool.Execute(ctx, native.ToolRequest{ID: "ans-1", Arguments: args})
	if res.Failure != nil {
		t.Fatalf("answer_task_question failed: %+v", res.Failure)
	}
	if len(host.turns) != 2 {
		t.Fatalf("expected 2 queued turns total, got %d", len(host.turns))
	}
	if host.turns[1].Message.ExternalSender == nil {
		t.Fatal("missing captured permission guard")
	}

	actual := &native.AgentInvocation{Session: protocol.Session{ID: execSess}}
	actual.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: taskAnswerOrigin().Label}
	for _, sender := range []*protocol.ConversationExternalSender{nil, {ExternalID: "edited"}} {
		actual.Message.ExternalSender = sender
		if _, e := (module{}).ModelContextForTurn(ctx, host, actual); !faultIs(e, protocol.ErrorCodePermissionDenied) {
			t.Fatalf("task origin with edited binding: %v", e)
		}
	}
	actual.Message = host.turns[1].Message
	actual.Turn.Config.Permission = protocol.PermissionFull
	if _, err := (module{}).ModelContextForTurn(ctx, host, actual); err != nil {
		t.Fatalf("matching captured permission was rejected: %v", err)
	}
	actual.Message.Text = "different answer"
	if _, err := (module{}).ModelContextForTurn(ctx, host, actual); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("edited input kept the original task claim: %v", err)
	}
	actual.Message = host.turns[1].Message
	actual.Turn.Config.Permission = protocol.PermissionSmart
	if _, err := (module{}).ModelContextForTurn(ctx, host, actual); err == nil {
		t.Fatal("permission changed between preflight and queue but captured turn was allowed")
	}
	stale := host.sessionsByID[execSess]
	stale.Config.Permission = protocol.PermissionSmart
	host.sessionsByID[execSess] = stale
	actual.Turn.Config.Permission = protocol.PermissionFull
	// A plain SDK Host cannot isolate guidance, even when its current permission matches.
	plain := struct{ native.Host }{host}
	for _, sessionPermission := range []protocol.Permission{protocol.PermissionSmart, protocol.PermissionFull} {
		stale.Config.Permission = sessionPermission
		host.sessionsByID[execSess] = stale
		ordinary := item
		ordinary.Owner = "self"
		ordinary.WorkExecutor = ""
		ordinary.SourceGroup = ""
		for _, card := range []assistant.Item{item, ordinary} {
			if _, err := svc.queueTaskSessionTurn(ctx, plain, card, host.turns[0]); !faultIs(err, protocol.ErrorCodePermissionDenied) || len(host.turns) != 2 {
				t.Fatal("unguarded task input entered the plain queue")
			}
		}
	}
	if len(host.permissions) != 2 || host.permissions[0] != protocol.PermissionFull || host.permissions[1] != protocol.PermissionFull {
		t.Fatalf("enhanced admission permissions = %v", host.permissions)
	}
	host.botSvc = nil
	if _, err := svc.queueTaskSessionTurn(ctx, host, item, host.turns[0]); !faultIs(err, protocol.ErrorCodePermissionDenied) || len(host.turns) != 2 {
		t.Fatalf("unavailable Bot authority admitted managed task input: %v", err)
	}
	if _, err := (module{}).ModelContextForTurn(ctx, host, actual); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("captured permission survived loss of Bot authority: %v", err)
	}
	host.botSvc = botSvc

	if _, err := svc.queueTaskSessionTurn(ctx, nil, item, host.turns[0]); err == nil {
		t.Fatal("missing host admitted a turn")
	}
	// A model task without immutable authority remains Ask even with a Full
	// session and a mutable owner, or a present-day charter naming a Full group.
	unknown := assistant.Item{Project: projID, Owner: target, WorkExecutor: assistant.OwnerModel, Assignment: execSess, WorkID: protocol.NewRequestID(), WorkRevision: 1}
	for _, charter := range []bool{false, true} {
		if charter {
			if _, e := store.SaveCharter(assistant.Charter{Project: projID, Lead: target}, 0); e != nil {
				t.Fatal(e)
			}
		}
		if p, e := svc.reusedTaskPermission(ctx, host, unknown); e != nil || p != protocol.PermissionAsk {
			t.Fatalf("unbound model promoted to %q: %v", p, e)
		}
	}
	// The same model task, when linked to the active default-Bot discussion,
	// obeys that Bot rather than the Full charter or execution session.
	source := protocol.SessionID{0x42}
	unknown.Session = source
	origin := protocol.Session{ID: source, Association: buildSailrySessionStart().Association}
	origin.Roles.Execution = protocol.ConversationExecutionModel
	host.sessionsByID[source] = origin
	if _, err := store.BindSailryChat(protocol.SessionID{}, source); err != nil {
		t.Fatal(err)
	}
	for _, p := range []protocol.Permission{protocol.PermissionFull, protocol.PermissionAsk} {
		data, _ := json.Marshal(map[string]any{"target": "bot:" + bot.DefaultBotID, "permission": p})
		if _, e := botSvc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "set_permission", Input: data}); e != nil {
			t.Fatal(e)
		}
		if got, e := svc.reusedTaskPermission(ctx, host, unknown); e != nil || got != p {
			t.Fatalf("default Bot authority: %q %v, want %q", got, e, p)
		}
		roleTask := unknown
		roleTask.WorkExecutor = "role:" + (protocol.RoleID{9}).String()
		if got, e := svc.reusedTaskPermission(ctx, host, roleTask); e != nil || got != protocol.PermissionSmart {
			t.Fatalf("source Bot %q overrode the explicit role's Smart: %q %v", p, got, e)
		}
		roleTask.SourceGroup = target
		if got, e := svc.reusedTaskPermission(ctx, host, roleTask); e != nil || got != protocol.PermissionFull {
			t.Fatalf("source group did not take precedence over role: %q %v", got, e)
		}
	}
	delete(host.sessionsByID, source)
	if _, err := svc.reusedTaskPermission(ctx, host, unknown); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("loss of the recorded Bot discussion admitted a task reply: %v", err)
	}
	// 4. accept_task, cancel_task, and answer_task_question bypass per-tool
	// approval when the contact has PermissionFull, while keeping Approval=true
	// under PermissionSmart.
	fullInv := &native.AgentInvocation{}
	fullInv.Turn.Config.Permission = protocol.PermissionFull
	fullInv.Session.Association = &protocol.ConversationAssociation{
		Namespace: bot.DefaultAssociationNamespace,
		Kind:      bot.SquadDeskAssociation,
		ID:        teamID.String(),
		Directory: "team",
	}
	if acceptFull, err := buildAcceptTaskTool(catalogSpec(t, "accept_task"), host, svc, fullInv, protocol.ProjectID{}); err != nil || acceptFull.Approval {
		t.Fatalf("accept_task under Full permission: err=%v approval=%v, want false", err, acceptFull.Approval)
	}
	if cancelFull, err := buildCancelTaskTool(catalogSpec(t, "cancel_task"), host, svc, fullInv, protocol.ProjectID{}); err != nil || cancelFull.Approval {
		t.Fatalf("cancel_task under Full permission: err=%v approval=%v, want false", err, cancelFull.Approval)
	}
	if answerFull, err := buildAnswerTaskQuestionTool(catalogSpec(t, "answer_task_question"), host, svc, fullInv, protocol.ProjectID{}, false); err != nil || answerFull.Approval {
		t.Fatalf("answer_task_question under Full permission: err=%v approval=%v, want false", err, answerFull.Approval)
	}
	// An already captured Full turn loses authority when the owner downgrades.
	rawPayload, _ = json.Marshal(map[string]any{"target": target, "permission": protocol.PermissionAsk})
	if _, err := botSvc.Call(ctx, host.LocalNodeID(), protocol.NewRequestID(), protocol.NativeModuleCall{Module: bot.ModuleID, Action: "set_permission", Scope: protocol.NativeModuleScopeProfile, Input: rawPayload}); err != nil {
		t.Fatal(err)
	}
	actual.Turn.Config.Permission = protocol.PermissionFull
	if _, err := (module{}).ModelContextForTurn(ctx, host, actual); err == nil {
		t.Fatal("previously captured Full turn survived live downgrade")
	}
	fullInv.Turn.Config.Permission = protocol.PermissionFull
	if contactHasFullPermission(host, svc, fullInv) {
		t.Fatal("downgraded live authority inherited captured Full")
	}
	if err := store.SetContactPermission(target, protocol.PermissionFull); err != nil {
		t.Fatal(err)
	}
	if svc.resolveContactPermission(nil, target) != protocol.PermissionAsk {
		t.Fatal("missing authority granted autonomy")
	}
	smartInv := &native.AgentInvocation{}
	smartInv.Turn.Config.Permission = protocol.PermissionSmart
	if acceptSmart, err := buildAcceptTaskTool(catalogSpec(t, "accept_task"), host, svc, smartInv, protocol.ProjectID{}); err != nil || !acceptSmart.Approval {
		t.Fatalf("accept_task under Smart permission: err=%v approval=%v, want true", err, acceptSmart.Approval)
	}
}
