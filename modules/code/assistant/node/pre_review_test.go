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

type preReviewTestHost struct {
	p2FakeHost
	sessionsByID    map[protocol.SessionID]protocol.Session
	latestDesk      map[string]protocol.SessionID
	startedHidden   []native.ModuleSessionStart
	hiddenReviewID  protocol.SessionID
	nextEventSeq    byte
	nextTurnSeq     byte
	published       []native.WakeEvent
	queueErr        error
}

func (h *preReviewTestHost) StartModuleSession(_ context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	h.startedHidden = append(h.startedHidden, req)
	if h.hiddenReviewID == (protocol.SessionID{}) {
		h.hiddenReviewID = protocol.SessionID{0x88, 0x01}
	}
	return h.hiddenReviewID, nil
}

func (h *preReviewTestHost) PublishWake(_ context.Context, topic string, payload json.RawMessage, dedupeKey string) (protocol.EventID, error) {
	h.nextEventSeq++
	id := protocol.EventID{0x55, h.nextEventSeq}
	h.published = append(h.published, native.WakeEvent{
		ID:      id,
		Topic:   topic,
		Payload: append([]byte(nil), payload...),
	})
	return id, nil
}

func (h *preReviewTestHost) ReadSession(_ context.Context, id protocol.SessionID) (protocol.Session, error) {
	if s, ok := h.sessionsByID[id]; ok {
		return s, nil
	}
	return protocol.Session{}, invalidCall("session not found")
}

func (h *preReviewTestHost) LatestDirectorySession(_ context.Context, _, kind, identity string) (protocol.SessionID, error) {
	return h.latestDesk[kind+":"+identity], nil
}

func (h *preReviewTestHost) QueueModuleTurn(_ context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	if h.queueErr != nil {
		return protocol.TurnID{}, h.queueErr
	}
	h.nextTurnSeq++
	id := protocol.TurnID{0x77, h.nextTurnSeq}
	h.turns = append(h.turns, req)
	return id, nil
}

func (h *preReviewTestHost) LocalNodeID() protocol.NodeID {
	return protocol.NodeID{1}
}

func (h *preReviewTestHost) CheckProjectAccess(_ context.Context, _ protocol.ProjectID, _ bool) error {
	return nil
}

func TestOwnerPreReviewLifecycleReworkCapAndFallback(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0x10, 0x01}
	teamID := protocol.TeamID{0x20, 0x01}
	leadID := protocol.RoleID{0x30, 0x01}
	workerID := protocol.RoleID{0x30, 0x02}
	deskSess := protocol.SessionID{0x40, 0x01}
	execSess := protocol.SessionID{0x40, 0x02}

	teamKey := "team:" + teamID.String()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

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
				projects: map[protocol.ProjectID]string{project: "Demo"},
				roles: []protocol.RoleProfile{
					{ID: leadID, Revision: 1, Name: "Coordinator", Key: "coord"},
					{ID: workerID, Revision: 1, Name: "Engineer", Key: "eng"},
				},
				teams: []protocol.TeamProfile{
					{ID: teamID, Revision: 1, Name: "Dev Squad", Lead: &leadID, Members: []protocol.RoleID{leadID, workerID}},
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

	// 1. Create a group-owned task executed by workerID.
	workStart := protocol.ProjectTaskWork{
		ID:          protocol.RequestID{1},
		Project:     project,
		Role:        &protocol.RoleReference{ID: workerID, Revision: 1},
		Session:     &execSess,
		Source:      &deskSess,
		SourceGroup: &teamID,
		Title:       "Implement cache",
		State:       protocol.ProjectTaskWorkInProgress,
		Detail:      "Started implementation",
		Revision:    1,
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
	}
	svc.OnProjectTaskWorkReported(t.Context(), workStart)

	// 2. Submit delivery -> should enter PreReviewPending, publish owner.pre_review wake,
	// and defer raw desk delivery post until owner pre-reviews.
	host.deliveries = nil
	workDel1 := workStart
	workDel1.Revision = 2
	workDel1.State = protocol.ProjectTaskWorkSubmitted
	workDel1.Detail = "Implemented cache without tests"
	workDel1.UpdatedAt = now.UnixMilli() + 1000
	svc.OnProjectTaskWorkReported(t.Context(), workDel1)

	item, found, err := store.ItemByAssignment(execSess)
	if err != nil || !found {
		t.Fatalf("ItemByAssignment = (%+v, %v, %v)", item, found, err)
	}
	if item.Status != assistant.InReview || item.PreReviewStatus != assistant.PreReviewPending {
		t.Fatalf("after delivery: status=%s preReview=%s, want in_review/pending", item.Status, item.PreReviewStatus)
	}
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicOwnerPreReview {
		t.Fatalf("published wakes = %+v, want 1 owner.pre_review wake", host.published)
	}
	if len(host.deliveries) != 0 {
		t.Fatalf("expected raw desk delivery deferred during pre-review, got %d deliveries", len(host.deliveries))
	}

	// 3. Handle owner.pre_review wake -> creates/reuses hidden silent owner_pre_review session (NEVER polluting deskSess).
	if err := handleOwnerPreReviewWake(t.Context(), host, host.published[0]); err != nil {
		t.Fatalf("handleOwnerPreReviewWake: %v", err)
	}
	if len(host.startedHidden) != 1 || !host.startedHidden[0].Start.Silent || host.startedHidden[0].Start.Association == nil || host.startedHidden[0].Start.Association.Kind != ownerPreReviewAssociationKind {
		t.Fatalf("startedHidden = %+v, want 1 Silent owner_pre_review session", host.startedHidden)
	}
	if len(host.turns) != 1 || host.turns[0].Session != host.hiddenReviewID || host.turns[0].Session == deskSess || host.turns[0].Origin.Label != ownerPreReviewOriginLabel {
		t.Fatalf("queued turns = %+v, want 1 owner pre-review turn on hidden session %s (not deskSess %s)", host.turns, host.hiddenReviewID, deskSess)
	}
	if !strings.Contains(host.turns[0].Message.Text, "Implemented cache without tests") {
		t.Fatalf("pre-review prompt missing delivery text: %q", host.turns[0].Message.Text)
	}

	// 4. Hidden owner_pre_review session receives ONLY return_task_for_rework and complete_task_pre_review.
	hiddenSession := protocol.Session{
		ID: host.hiddenReviewID,
		Association: &protocol.ConversationAssociation{
			Namespace: "sailry-code",
			Kind:      ownerPreReviewAssociationKind,
			ID:        teamKey,
		},
	}
	leadInv := &native.AgentInvocation{
		Session: hiddenSession,
	}
	leadInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	leadInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	leadInv.Turn.Roles.SelectedRole = leadID
	hiddenTools, err := (module{}).ToolsForTurn(t.Context(), host, leadInv)
	if err != nil {
		t.Fatalf("ToolsForTurn on hidden pre-review session: %v", err)
	}
	var reworkTool, completeTool native.Tool
	for _, tl := range hiddenTools {
		switch tl.Definition.Name {
		case "return_task_for_rework":
			reworkTool = tl
		case "complete_task_pre_review":
			completeTool = tl
		}
	}
	if len(hiddenTools) != 2 || reworkTool.Execute == nil || completeTool.Execute == nil {
		t.Fatalf("expected ONLY return_task_for_rework and complete_task_pre_review on hidden pre-review session, got %d tools", len(hiddenTools))
	}

	for round := 1; round <= maxAutoPreReviewRounds; round++ {
		args, _ := json.Marshal(map[string]any{"item": item.ID, "feedback": "Add unit tests for cache eviction"})
		res := reworkTool.Execute(t.Context(), native.ToolRequest{ID: "rw-" + string(rune('0'+round)), Name: "return_task_for_rework", Arguments: args})
		if res.Error {
			t.Fatalf("round %d return_task_for_rework error: %+v", round, res)
		}
		updated, _, _ := store.Item(item.ID)
		if updated.Status != assistant.InProgress || updated.PreReviewRound != uint8(round) || updated.PreReviewStatus != assistant.PreReviewReturned {
			t.Fatalf("round %d item = %+v", round, updated)
		}
		lastTurn := host.turns[len(host.turns)-1]
		if lastTurn.Session != execSess || !strings.Contains(lastTurn.Message.Text, "Add unit tests for cache eviction") {
			t.Fatalf("round %d rework turn = %+v", round, lastTurn)
		}
		// Simulate re-delivery for next round.
		if _, err := store.Deliver(updated.ID, updated.Revision, "Added unit tests round "+string(rune('0'+round))); err != nil {
			t.Fatalf("re-deliver round %d: %v", round, err)
		}
		item, _, _ = store.Item(item.ID)
	}

	// 5. Round 3 auto-rework MUST be rejected by loop cap.
	capArgs, _ := json.Marshal(map[string]any{"item": item.ID, "feedback": "One more tweak"})
	if err := reworkTool.Prepare(t.Context(), native.ToolRequest{ID: "rw-3", Name: "return_task_for_rework", Arguments: capArgs}); err == nil || !strings.Contains(err.Error(), "rework limit") {
		t.Fatalf("expected rework limit error on round 3, got: %v", err)
	}

	// 6. Owner calls complete_task_pre_review -> sets PreReviewPassed, keeps InReview (NEVER Done), updates InboxReview body.
	passArgs, _ := json.Marshal(map[string]any{"item": item.ID, "summary": "初审通过：缓存实现与单测已验证。"})
	res := completeTool.Execute(t.Context(), native.ToolRequest{ID: "pass-1", Name: "complete_task_pre_review", Arguments: passArgs})
	if res.Error {
		t.Fatalf("complete_task_pre_review error: %+v", res)
	}
	finalItem, _, _ := store.Item(item.ID)
	if finalItem.Status != assistant.InReview || finalItem.PreReviewStatus != assistant.PreReviewPassed || finalItem.PreReviewNote != "初审通过：缓存实现与单测已验证。" {
		t.Fatalf("after complete_task_pre_review: %+v", finalItem)
	}
	if len(host.deliveries) != 1 || host.deliveries[0].Session != deskSess || !strings.Contains(host.deliveries[0].Text, "初审通过：缓存实现与单测已验证。") {
		t.Fatalf("expected 1 clean signed delivery post to deskSess after complete_task_pre_review, got %+v", host.deliveries)
	}

	// 7. Liveness fallback: if pre-review turn completes without calling either tool,
	// handleOwnerPreReviewTurnCompleted finalizes PreReviewStatus to passed.
	if _, err := store.Deliver(finalItem.ID, finalItem.Revision, "Fresh delivery"); err != nil {
		t.Fatal(err)
	}
	cur, _, _ := store.Item(finalItem.ID)
	if _, err := store.StartPreReview(cur.ID, cur.Revision); err != nil {
		t.Fatal(err)
	}
	trackedTurn := protocol.TurnID{0x99, 0x01}
	svc.trackPreReviewTurn(trackedTurn, cur.ID)
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session:   deskSess,
		Turn:      trackedTurn,
		Status:    "completed",
		ReplyText: "初审完成，可以验收。",
	})
	autoFinal, _, _ := store.Item(cur.ID)
	if autoFinal.Status != assistant.InReview || autoFinal.PreReviewStatus != assistant.PreReviewPassed || autoFinal.PreReviewNote != "初审完成，可以验收。" {
		t.Fatalf("liveness fallback item = %+v (owner=%s)", autoFinal, teamKey)
	}
}
