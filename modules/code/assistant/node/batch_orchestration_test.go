package assistantnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBatchBarrierSynthesisAndIndependentPeerReview(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	project := protocol.ProjectID{0x61}
	teamID := protocol.TeamID{0x62}
	leadID := protocol.RoleID{0x63}
	devID := protocol.RoleID{0x64}
	reviewerID := protocol.RoleID{0x65}
	secID := protocol.RoleID{0x66}
	deskSess := protocol.SessionID{0x67}
	execSessA := protocol.SessionID{0x68}
	execSessB := protocol.SessionID{0x69}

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

	host := &preReviewTestHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				projects: map[protocol.ProjectID]string{project: "aula"},
				roles: []protocol.RoleProfile{
					{ID: leadID, Revision: 1, Key: "lead", Name: "Coordinator"},
					{ID: devID, Revision: 1, Key: "dev", Name: "Full-Stack"},
					{ID: reviewerID, Revision: 1, Key: "reviewer", Name: "Code Reviewer"},
					{ID: secID, Revision: 1, Key: "security", Name: "Security Auditor"},
				},
				teams: []protocol.TeamProfile{
					{ID: teamID, Revision: 1, Key: "eng", Name: "Engineering", Lead: &leadID, Members: []protocol.RoleID{leadID, devID, reviewerID, secID}},
				},
			},
		},
		sessionsByID: map[protocol.SessionID]protocol.Session{
			deskSess: deskSession,
		},
		latestDesk: map[string]protocol.SessionID{
			assistant.SquadDeskAssociation + ":" + teamID.String(): deskSess,
		},
	}
	host.now = now
	svc := &BoardService{host: host, store: store}
	host.svc = svc
	teamKey := "team:" + teamID.String()

	// 1. Verify wrapOrchestratedDispatchTool strips batch/reviewer params from inner Harness tool and attaches metadata.
	var innerArgs map[string]any
	createdItem := uint64(0)
	baseTool := native.Tool{
		SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"title":{"type":"string"},"message":{"type":"string"}},"required":["project","title","message"],"additionalProperties":false}`),
		Execute: func(_ context.Context, call native.ToolRequest) native.ToolResult {
			_ = json.Unmarshal(call.Arguments, &innerArgs)
			card, err := store.Create(assistant.Draft{
				Project:     project,
				Title:       "Wrapped task",
				Description: "Check",
			})
			if err != nil {
				return native.ToolResult{Error: true}
			}
			createdItem = card.ID
			return native.ToolResult{Value: map[string]any{"item": card.ID}}
		},
	}
	coordInv := &native.AgentInvocation{
		Session: protocol.Session{ID: deskSess},
	}
	coordInv.Turn.Roles.Profiles = host.roles
	coordInv.Turn.Roles.SelectedRole = leadID
	wrapped := wrapOrchestratedDispatchTool(baseTool, svc, coordInv)
	if !strings.Contains(string(wrapped.SchemaJSON), `"batch_id"`) || !strings.Contains(string(wrapped.SchemaJSON), `"reviewer_role"`) {
		t.Fatalf("augmented dispatch schema missing orchestration properties: %s", string(wrapped.SchemaJSON))
	}
	wrapArgs, _ := json.Marshal(map[string]any{
		"project":       project.String(),
		"title":         "Review auth",
		"message":       "Audit authz",
		"batch_id":      "wrap-test-1",
		"batch_goal":    assistant.BatchGoalReview,
		"reviewer_role": "reviewer",
	})
	wrapRes := wrapped.Execute(t.Context(), native.ToolRequest{ID: "w1", Name: "dispatch_project_task", Arguments: wrapArgs})
	if wrapRes.Error || wrapRes.Failure != nil || createdItem == 0 {
		t.Fatalf("wrapped dispatch failed: %+v", wrapRes)
	}
	if _, leaked := innerArgs["batch_id"]; leaked {
		t.Fatalf("batch_id leaked to inner Harness tool: %+v", innerArgs)
	}
	if _, leaked := innerArgs["reviewer_role"]; leaked {
		t.Fatalf("reviewer_role leaked to inner Harness tool: %+v", innerArgs)
	}
	gotWrapped, ok, err := store.Item(createdItem)
	if err != nil || !ok || gotWrapped.BatchID != "wrap-test-1" || gotWrapped.ReviewerRole != "role:"+reviewerID.String() {
		t.Fatalf("wrapped orchestration metadata not persisted: %+v (ok=%v, err=%v)", gotWrapped, ok, err)
	}

	// 2. End-to-end parallel batch barrier + independent peer reviewer pipeline.
	seedItem := func(workID protocol.RequestID, sess protocol.SessionID, title, batchID, reviewer string) assistant.Item {
		rev := uint64(1)
		_, it, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
			ID: workID, Revision: 1, Project: project, Title: title, State: protocol.ProjectTaskWorkInProgress,
			Team: &protocol.TeamSelection{ID: teamID, Revision: &rev}, SourceGroup: &teamID,
			Session: &sess, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
		}, teamKey)
		if err != nil {
			t.Fatalf("seed %s: %v", title, err)
		}
		it, err = store.AttachOrchestration(it.ID, batchID, assistant.BatchGoalReview, reviewer)
		if err != nil {
			t.Fatalf("attach orchestration %s: %v", title, err)
		}
		return it
	}

	itemA := seedItem(protocol.RequestID{0x71}, execSessA, "Logic review", "aula-xreview", reviewerID.String())
	itemB := seedItem(protocol.RequestID{0x72}, execSessB, "Security review", "aula-xreview", "")

	// Item B finishes first -> enters batch barrier silently (no synthesis wake yet, no individual report).
	itemB, err = store.StartTurnReview(itemB.ID, itemB.Revision, "Security found IDOR at handler.go:42")
	if err != nil {
		t.Fatal(err)
	}
	bWakeRaw, _ := json.Marshal(ownerPreReviewPayload{Item: itemB.ID, DeliveryVersion: itemB.DeliverySequence()})
	if err := handleOwnerPreReviewWake(t.Context(), host, native.WakeEvent{Topic: wakeTopicOwnerPreReview, Payload: bWakeRaw}); err != nil {
		t.Fatalf("handleOwnerPreReviewWake(B): %v", err)
	}
	if len(host.turns) != 0 || len(host.published) != 0 || len(host.deliveries) != 0 {
		t.Fatalf("expected item B to wait silently at batch barrier, got turns=%d published=%d deliveries=%d", len(host.turns), len(host.published), len(host.deliveries))
	}

	// Item A finishes -> has independent ReviewerRole, so wake routes to ReviewerRole's hidden session!
	itemA, err = store.StartTurnReview(itemA.ID, itemA.Revision, "Logic review found race at store.go:88")
	if err != nil {
		t.Fatal(err)
	}
	aWakeRaw, _ := json.Marshal(ownerPreReviewPayload{Item: itemA.ID, DeliveryVersion: itemA.DeliverySequence()})
	if err := handleOwnerPreReviewWake(t.Context(), host, native.WakeEvent{Topic: wakeTopicOwnerPreReview, Payload: aWakeRaw}); err != nil {
		t.Fatalf("handleOwnerPreReviewWake(A): %v", err)
	}
	if len(host.startedHidden) != 1 || host.startedHidden[0].Start.Association.ID != "role:"+reviewerID.String() {
		t.Fatalf("expected independent peer reviewer hidden session, got %+v", host.startedHidden)
	}
	if len(host.published) != 0 {
		t.Fatalf("batch synthesis must not fire before peer reviewer approves A: %+v", host.published)
	}

	// Peer reviewer calls complete_task_pre_review -> records PeerReviewedVersion and fires batch synthesis wake!
	peerInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{0x7a},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      ownerPreReviewAssociationKind,
				ID:        "role:" + reviewerID.String(),
			},
		},
	}
	peerInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	peerComplete, err := buildCompleteTaskPreReviewTool(catalogSpec(t, "complete_task_pre_review"), host, svc, peerInv, protocol.ProjectID{})
	if err != nil {
		t.Fatal(err)
	}
	peerArgs, _ := json.Marshal(map[string]any{
		"item":    itemA.ID,
		"outcome": "done",
		"summary": "复审确认 store.go:88 竞态属实。",
	})
	peerRes := peerComplete.Execute(t.Context(), native.ToolRequest{ID: "peer-1", Name: "complete_task_pre_review", Arguments: peerArgs})
	if peerRes.Error || peerRes.Failure != nil {
		t.Fatalf("peer reviewer complete_task_pre_review failed: %+v", peerRes)
	}
	if len(host.deliveries) != 0 {
		t.Fatalf("peer reviewer approval of batch member must not spam individual report: %+v", host.deliveries)
	}
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicBatchSynthesis {
		t.Fatalf("expected 1 batch synthesis wake after peer review passed, got %+v", host.published)
	}

	// Coordinator handles batch synthesis wake and calls complete_batch_synthesis -> ONE unified report in deskSess!
	if err := handleBatchSynthesisWake(t.Context(), host, native.WakeEvent{
		Topic:   wakeTopicBatchSynthesis,
		Payload: host.published[0].Payload,
	}); err != nil {
		t.Fatalf("handleBatchSynthesisWake: %v", err)
	}
	lastTurn := host.turns[len(host.turns)-1]
	if !strings.Contains(lastTurn.Message.Text, "CROSS-REVIEW") || !strings.Contains(lastTurn.Message.Text, "handler.go:42") || !strings.Contains(lastTurn.Message.Text, "store.go:88") {
		t.Fatalf("batch synthesis prompt missing sibling deliveries: %s", lastTurn.Message.Text)
	}

	synthInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{0x7b},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      ownerPreReviewAssociationKind,
				ID:        teamKey,
			},
		},
	}
	synthInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: batchSynthesisOriginLabel}
	synthTool, err := buildCompleteBatchSynthesisTool(catalogSpec(t, "complete_batch_synthesis"), host, svc, synthInv)
	if err != nil {
		t.Fatal(err)
	}
	synthArgs, _ := json.Marshal(map[string]any{
		"batch_id": "aula-xreview",
		"outcome":  "done",
		"summary":  "交叉审查完成：确认 1 处高危越权与 1 处并发竞态。",
		"sections": []map[string]string{
			{"title": "核心共识", "desc": "两项高危缺陷均已复核属实", "content": "- handler.go:42 IDOR\n- store.go:88 竞态"},
			{"title": "综合建议", "desc": "优先修复鉴权后再补并发锁", "content": "建议按优先级顺序分两步修复"},
		},
	})
	synthRes := synthTool.Execute(t.Context(), native.ToolRequest{ID: "syn-1", Name: "complete_batch_synthesis", Arguments: synthArgs})
	if synthRes.Error || synthRes.Failure != nil {
		t.Fatalf("complete_batch_synthesis failed: %+v", synthRes)
	}
	if len(host.deliveries) != 1 || !strings.Contains(host.deliveries[0].Text, "#T-2") || !strings.Contains(host.deliveries[0].Text, "#T-3") || !strings.Contains(host.deliveries[0].Text, "核心共识") {
		t.Fatalf("expected 1 unified synthesis delivery linking both tasks, got %+v", host.deliveries)
	}

	// 3. Verify request_member_opinions publishes wake and queues [members..., coordinator] into group chat.
	opinionsInv := &native.AgentInvocation{Session: protocol.Session{ID: deskSess}}
	opinionsInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	opinionsInv.Turn.Roles.SelectedRole = leadID
	opinionsInv.Turn.Roles.Profiles = host.roles
	opinionsTool, err := buildRequestMemberOpinionsTool(catalogSpec(t, "request_member_opinions"), host, opinionsInv, contactIdentity{key: teamKey, isGroupLead: true})
	if err != nil {
		t.Fatal(err)
	}
	opArgs, _ := json.Marshal(map[string]any{
		"members": []string{"reviewer", "security"},
		"topic":   "请分别简评两种鉴权方案的利弊",
	})
	opRes := opinionsTool.Execute(t.Context(), native.ToolRequest{ID: "op-1", Name: "request_member_opinions", Arguments: opArgs})
	if opRes.Error || opRes.Failure != nil {
		t.Fatalf("request_member_opinions failed: %+v", opRes)
	}
	if len(host.published) != 2 || host.published[1].Topic != wakeTopicMemberOpinions {
		t.Fatalf("expected member opinions wake published, got %+v", host.published)
	}
	turnsBefore := len(host.turns)
	if err := handleMemberOpinionsWake(t.Context(), host, native.WakeEvent{
		ID:      protocol.EventID{0x91},
		Topic:   wakeTopicMemberOpinions,
		Payload: host.published[1].Payload,
	}); err != nil {
		t.Fatalf("handleMemberOpinionsWake: %v", err)
	}
	if len(host.turns) != turnsBefore+1 || len(host.turns[turnsBefore].Message.References) != 3 {
		t.Fatalf("expected 1 group turn addressing 2 members + coordinator, got %+v", host.turns[turnsBefore:])
	}
}
