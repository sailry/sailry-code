package tasksnode

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestBatchBarrierSynthesisAndIndependentPeerReview(t *testing.T) {
	testPeerReviewBatch(t, "done")
}

func TestBatchSynthesisCannotOverrideFailedPeerReview(t *testing.T) {
	testPeerReviewBatch(t, "failed")
}

func testPeerReviewBatch(t *testing.T, verdict string) {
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
				Project: project,
				Title:   "Wrapped task", Owner: teamKey,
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
		Session: deskSession,
	}
	coordInv.Turn.Roles.Team = deskSession.Roles.Team
	coordInv.Turn.Roles.Profiles = host.roles
	coordInv.Turn.Roles.SelectedRole = leadID
	wrapped := wrapOrchestratedDispatchTool(baseTool, host, svc, coordInv, true)
	if !strings.Contains(string(wrapped.SchemaJSON), `"batch_id"`) || !strings.Contains(string(wrapped.SchemaJSON), `"reviewer_role"`) || !strings.Contains(string(wrapped.SchemaJSON), `"supersedes"`) {
		t.Fatalf("augmented dispatch schema missing orchestration properties: %s", string(wrapped.SchemaJSON))
	}
	selfReview, _ := json.Marshal(map[string]any{"project": project.String(), "title": "Review", "message": "Check behavior", "role": protocol.RoleReference{ID: reviewerID, Revision: 1}, "reviewer_role": reviewerID.String()})
	if res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "self", Name: "dispatch_project_task", Arguments: selfReview}); res.Failure == nil || createdItem != 0 {
		t.Fatalf("self-review reached dispatch: %+v", res)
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
	for _, outcome := range []string{"", "done", "confirm", "reply", "merge"} {
		args, _ := json.Marshal(map[string]any{"item": itemA.ID, "outcome": outcome, "summary": "Incomplete verification", "owner_ask": "Clarify the expected result"})
		if res := peerComplete.Execute(t.Context(), native.ToolRequest{Arguments: args}); res.Failure == nil {
			t.Fatalf("accepted unresolved peer decision: %q", outcome)
		}
	}
	stillPending, _, err := store.Item(itemA.ID)
	if err != nil || !stillPending.NeedsPeerReview() || len(host.published) != 0 {
		t.Fatalf("peer review bypassed: %+v %v", stillPending, err)
	}
	peerArgs, _ := json.Marshal(map[string]any{
		"item":    itemA.ID,
		"outcome": verdict,
		"summary": "Checked store.go:88",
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
	synthInv.Message.ExternalSender = lastTurn.Message.ExternalSender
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
	// Even a trusted coordinator invocation may not choose another batch in its group.
	otherArgs := json.RawMessage(`{"batch_id":"wrap-test-1","outcome":"done","summary":"wrong batch"}`)
	if res := synthTool.Execute(t.Context(), native.ToolRequest{Arguments: otherArgs}); res.Failure == nil {
		t.Fatalf("trusted wake switched batches: %+v", res)
	}
	// Other projects and groups may reuse the same batch ID and remain untouched.
	for i, scope := range []assistant.BatchScope{{Project: project, Group: "team:" + protocol.TeamID{99}.String()}, {Project: protocol.ProjectID{98}, Group: teamKey}} {
		outsider, e := store.Create(assistant.Draft{Project: scope.Project, Owner: scope.Group, Title: fmt.Sprintf("outside %d", i)})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.AttachOrchestration(outsider.ID, "aula-xreview", assistant.BatchGoalReview, "", scope); e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() {
			row, _, e := store.Item(outsider.ID)
			if e != nil || row.Status != assistant.Todo {
				t.Errorf("foreign batch changed: %+v %v", row, e)
			}
		})
	}
	// A board edit invalidates both the model completion and the direct fallback.
	before, _, e := store.BatchReadyForSynthesis("aula-xreview", itemB.BatchScope())
	if e != nil {
		t.Fatal(e)
	}
	current, _, e := store.Item(itemB.ID)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.SetProgress(current.ID, current.Revision, "new evidence"); e != nil {
		t.Fatal(e)
	}
	if res := synthTool.Execute(t.Context(), native.ToolRequest{Arguments: synthArgs}); res.Failure == nil {
		t.Fatal("stale snapshot completed by model")
	}
	if e = svc.fallbackFinalizeBatchSynthesis(t.Context(), host, "aula-xreview", before); e == nil {
		t.Fatal("stale snapshot completed by fallback")
	}
	if len(host.deliveries) != 0 {
		t.Fatal("stale report delivered")
	}
	fresh, ready, e := store.BatchReadyForSynthesis("aula-xreview", itemB.BatchScope())
	if e != nil || !ready {
		t.Fatalf("fresh scope: %v %v", ready, e)
	}
	synthInv.Message.ExternalSender = &protocol.ConversationExternalSender{ExternalID: batchSynthesisSenderPrefix + project.String() + ":" + batchDeliverySignature(fresh) + ":aula-xreview"}
	synthRes := synthTool.Execute(t.Context(), native.ToolRequest{ID: "syn-1", Name: "complete_batch_synthesis", Arguments: synthArgs})
	if synthRes.Error || synthRes.Failure != nil {
		t.Fatalf("complete_batch_synthesis failed: %+v", synthRes)
	}
	if len(host.deliveries) != 1 || !strings.Contains(host.deliveries[0].Text, "#T-2") || !strings.Contains(host.deliveries[0].Text, "#T-3") || !strings.Contains(host.deliveries[0].Text, "核心共识") {
		t.Fatalf("expected 1 unified synthesis delivery linking both tasks, got %+v", host.deliveries)
	}

	after, _, err := store.Item(itemA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if verdict == "failed" {
		if after.Status != assistant.Failed || after.PreReviewStatus != assistant.PreReviewFailed || after.PeerReviewedVersion != 0 || !after.BatchSynthesized {
			t.Fatalf("peer failure lost after synthesis: %+v", after)
		}
		sibling, _, err := store.Item(itemB.ID)
		if err != nil || sibling.Status != assistant.Done {
			t.Fatalf("unrelated sibling blocked: %+v %v", sibling, err)
		}
		return
	}
	if after.Status != assistant.Done || after.PeerReviewedVersion == 0 {
		t.Fatalf("peer approval lost: %+v", after)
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

func TestDispatchSupersedesAndCancelTask(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	project := protocol.ProjectID{0x71}
	botRole := protocol.RoleID{0x72}
	otherRole := protocol.RoleID{0x73}
	deskSess := protocol.SessionID{0x74}
	oldExecSess := protocol.SessionID{0x75}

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
				projects: map[protocol.ProjectID]string{project: "sailry-website"},
				roles: []protocol.RoleProfile{
					{ID: botRole, Revision: 1, Key: "frontend", Name: "前端工程师"},
					{ID: otherRole, Revision: 1, Key: "backend", Name: "后端工程师"},
				},
			},
		},
		sessionsByID: map[protocol.SessionID]protocol.Session{
			deskSess: deskSession,
		},
		latestDesk: map[string]protocol.SessionID{
			assistant.BotDeskAssociation + ":" + botRole.String(): deskSess,
		},
	}
	host.now = now
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	botKey := "role:" + botRole.String()
	otherKey := "role:" + otherRole.String()
	_, oldCard, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.RequestID{0x81}, Revision: 1, Project: project, Title: "官网第一版",
		State:     protocol.ProjectTaskWorkInProgress,
		Role:      &protocol.RoleReference{ID: botRole, Revision: 1},
		Session:   &oldExecSess,
		CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}, botKey)
	if err != nil {
		t.Fatal(err)
	}
	oldCard, err = store.StartTurnReviewAtCommit(oldCard.ID, oldCard.Revision, "v1 delivery", "abc1234")
	if err != nil {
		t.Fatal(err)
	}
	oldCard, _, err = store.CompletePreReviewStructuredWithDelta(oldCard.ID, oldCard.Revision, "v1 summary", assistant.OwnerActionReply, "请确认是否合并 v1", nil)
	if err != nil {
		t.Fatal(err)
	}

	otherCard, err := store.Create(assistant.Draft{
		Project: project,
		Title:   "后端接口",
		Owner:   otherKey,
	})
	if err != nil {
		t.Fatal(err)
	}

	dmInv := &native.AgentInvocation{
		Session: deskSession,
	}
	dmInv.Turn.Roles.Profiles = host.roles[:1]
	dmInv.Turn.Roles.SelectedRole = botRole

	// 1. DM dispatch wrapper exposes supersedes (not group-only batch_id), validates ownership, strips supersedes, and cancels old card on success.
	var innerArgs map[string]any
	baseTool := native.Tool{
		SchemaJSON: json.RawMessage(`{"type":"object","properties":{"project":{"type":"string"},"title":{"type":"string"},"message":{"type":"string"},"item":{"type":"integer"}},"required":["project","title","message"],"additionalProperties":false}`),
		Execute: func(_ context.Context, call native.ToolRequest) native.ToolResult {
			_ = json.Unmarshal(call.Arguments, &innerArgs)
			card, err := store.Create(assistant.Draft{Project: project, Title: "官网第二版", Owner: botKey})
			if err != nil {
				return native.ToolResult{Error: true}
			}
			return native.ToolResult{Value: map[string]any{"item": card.ID}}
		},
	}
	wrapped := wrapOrchestratedDispatchTool(baseTool, host, svc, dmInv, false)
	if !strings.Contains(string(wrapped.SchemaJSON), `"supersedes"`) || strings.Contains(string(wrapped.SchemaJSON), `"batch_id"`) {
		t.Fatalf("DM dispatch schema mismatch: %s", string(wrapped.SchemaJSON))
	}

	// Reject superseding another Bot's card.
	badOwnerArgs, _ := json.Marshal(map[string]any{
		"project": project.String(), "title": "v2", "message": "redo", "supersedes": otherCard.ID,
	})
	if res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "s-bad-owner", Name: "dispatch_project_task", Arguments: badOwnerArgs}); !res.Error && res.Failure == nil {
		t.Fatalf("expected error superseding another Bot's task, got %+v", res)
	}

	// Reject self-supersede (item == supersedes).
	selfArgs, _ := json.Marshal(map[string]any{
		"project": project.String(), "title": "v2", "message": "redo", "item": oldCard.ID, "supersedes": oldCard.ID,
	})
	if res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "s-self", Name: "dispatch_project_task", Arguments: selfArgs}); !res.Error && res.Failure == nil {
		t.Fatalf("expected error on self-supersede, got %+v", res)
	}

	// Reject supersedes in background wake turns.
	bgInv := *dmInv
	bgInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	bgWrapped := wrapOrchestratedDispatchTool(baseTool, host, svc, &bgInv, false)
	supArgs, _ := json.Marshal(map[string]any{
		"project": project.String(), "title": "官网第二版", "message": "从主分支重做", "supersedes": oldCard.ID,
	})
	if res := bgWrapped.Execute(t.Context(), native.ToolRequest{ID: "s-bg", Name: "dispatch_project_task", Arguments: supArgs}); !res.Error && res.Failure == nil {
		t.Fatalf("expected error superseding from background turn, got %+v", res)
	}

	// Succeeds in interactive DM turn: strips supersedes, starts v2, cancels v1, clears OwnerAsk.
	res := wrapped.Execute(t.Context(), native.ToolRequest{ID: "s-ok", Name: "dispatch_project_task", Arguments: supArgs})
	if res.Error || res.Failure != nil {
		t.Fatalf("superseding dispatch failed: %+v", res)
	}
	if _, leaked := innerArgs["supersedes"]; leaked {
		t.Fatalf("supersedes leaked to inner Harness tool: %+v", innerArgs)
	}
	receipt, _ := json.Marshal(res.Value)
	if !strings.Contains(string(receipt), `"superseded_item":`) || !strings.Contains(string(receipt), `"superseded_status":"cancelled"`) {
		t.Fatalf("expected superseded receipt fields, got %s", string(receipt))
	}
	afterOld, ok, err := store.Item(oldCard.ID)
	if err != nil || !ok || afterOld.Status != assistant.Cancelled || afterOld.OwnerAsk != "" {
		t.Fatalf("superseded card was not cancelled cleanly: %+v (ok=%v, err=%v)", afterOld, ok, err)
	}
	if len(host.stopped) != 1 || host.stopped[0] != oldExecSess {
		t.Fatalf("expected superseded execution session %v to be stopped, got %+v", oldExecSess, host.stopped)
	}

	// 2. cancel_task cancels an owned unfinished card (and rejects finished/wrong-revision/non-owner/background calls).
	dropCard, err := store.Create(assistant.Draft{Project: project, Title: "临时调研", Owner: botKey})
	if err != nil {
		t.Fatal(err)
	}
	cancelTool, err := buildCancelTaskTool(catalogSpec(t, "cancel_task"), host, svc, dmInv, protocol.ProjectID{})
	if err != nil {
		t.Fatal(err)
	}
	// Wrong revision rejected.
	wrongRevArgs, _ := json.Marshal(map[string]any{"item": dropCard.ID, "revision": dropCard.Revision + 9})
	if cres := cancelTool.Execute(t.Context(), native.ToolRequest{ID: "c-rev", Name: "cancel_task", Arguments: wrongRevArgs}); !cres.Error && cres.Failure == nil {
		t.Fatalf("expected revision conflict, got %+v", cres)
	}
	// Other Bot's card rejected.
	otherCancelArgs, _ := json.Marshal(map[string]any{"item": otherCard.ID})
	if cres := cancelTool.Execute(t.Context(), native.ToolRequest{ID: "c-other", Name: "cancel_task", Arguments: otherCancelArgs}); !cres.Error && cres.Failure == nil {
		t.Fatalf("expected ownership rejection, got %+v", cres)
	}
	// Valid cancel without revision succeeds.
	okCancelArgs, _ := json.Marshal(map[string]any{"item": dropCard.ID, "reason": "老板要求取消"})
	cres := cancelTool.Execute(t.Context(), native.ToolRequest{ID: "c-ok", Name: "cancel_task", Arguments: okCancelArgs})
	if cres.Error || cres.Failure != nil {
		t.Fatalf("cancel_task failed: %+v", cres)
	}
	afterDrop, ok, err := store.Item(dropCard.ID)
	if err != nil || !ok || afterDrop.Status != assistant.Cancelled {
		t.Fatalf("cancelled card state mismatch: %+v (ok=%v, err=%v)", afterDrop, ok, err)
	}
	records, err := store.History(dropCard.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundReason := false
	for _, rec := range records {
		if rec.Kind == assistant.RecordMoved && rec.Status == assistant.Cancelled && rec.Text == "老板要求取消" {
			foundReason = true
		}
	}
	if !foundReason {
		t.Fatalf("cancel_task reason was not recorded in task records: %+v", records)
	}
	// Already-finished card rejected.
	if cres := cancelTool.Execute(t.Context(), native.ToolRequest{ID: "c-again", Name: "cancel_task", Arguments: okCancelArgs}); !cres.Error && cres.Failure == nil {
		t.Fatalf("expected error cancelling already-cancelled card, got %+v", cres)
	}

	// Cancelling the last pending sibling in a batch triggers batch synthesis.
	batchDone, err := store.Create(assistant.Draft{Project: project, Title: "Batch sibling 1", Owner: botKey})
	if err != nil {
		t.Fatal(err)
	}
	if batchDone, err = store.AttachOrchestration(batchDone.ID, "batch-cancel-barrier", assistant.BatchGoalReview, ""); err != nil {
		t.Fatal(err)
	}
	if batchDone, err = store.Move(batchDone.ID, batchDone.Revision, assistant.InReview); err != nil {
		t.Fatal(err)
	}
	if _, err = store.RecordPeerReviewPassed(batchDone.ID, batchDone.Revision, batchDone.DeliveryVersion, "Sibling 1 done"); err != nil {
		t.Fatal(err)
	}
	batchCancel, err := store.Create(assistant.Draft{Project: project, Title: "Batch sibling 2", Owner: botKey})
	if err != nil {
		t.Fatal(err)
	}
	if batchCancel, err = store.AttachOrchestration(batchCancel.ID, "batch-cancel-barrier", assistant.BatchGoalReview, ""); err != nil {
		t.Fatal(err)
	}
	if batchCancel, err = store.Move(batchCancel.ID, batchCancel.Revision, assistant.InProgress); err != nil {
		t.Fatal(err)
	}
	wakesBefore := len(host.published)
	bcArgs, _ := json.Marshal(map[string]any{"item": batchCancel.ID, "reason": "no longer needed"})
	if cres := cancelTool.Execute(t.Context(), native.ToolRequest{ID: "c-batch", Name: "cancel_task", Arguments: bcArgs}); cres.Error || cres.Failure != nil {
		t.Fatalf("cancel_task on batch sibling failed: %+v", cres)
	}
	triggered := false
	for _, w := range host.published[wakesBefore:] {
		if w.Topic == wakeTopicBatchSynthesis {
			triggered = true
		}
	}
	if !triggered {
		t.Fatalf("cancelling last pending batch sibling did not trigger batch synthesis wake: %+v", host.published[wakesBefore:])
	}
}
