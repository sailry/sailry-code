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

func TestTaskTranscriptRechecksTheAssignedOwner(t *testing.T) {
	host, svc, store := newWorkHost(t, nil)
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 1, Project: protocol.ProjectID{1}, ExecutionNode: new(protocol.NodeID{9}),
		Session: new(protocol.SessionID{3}), Turn: new(protocol.TurnID{4}), Title: "Review", State: protocol.ProjectTaskWorkSubmitted,
		Detail: "Ready",
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	inv := &native.AgentInvocation{}
	inv.Session.Association = &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: ownerPreReviewAssociationKind, ID: item.Owner}
	tool, err := buildReadTaskSessionTool(catalogSpec(t, "read_task_session"), host, svc, inv, protocol.ProjectID{})
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]any{"item": item.ID})
	if err != nil {
		t.Fatal(err)
	}
	call := native.ToolRequest{ID: "read", Arguments: args}
	if err := tool.Prepare(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Reassign(item.ID, item.Revision, "role:next"); err != nil {
		t.Fatal(err)
	}
	result := tool.Execute(t.Context(), call)
	if result.Failure == nil || result.Failure.Code != protocol.ErrorCodePermissionDenied || result.Value != nil {
		t.Fatalf("previous owner read an executor session after reassignment: %+v", result)
	}
}

type preReviewTestHost struct {
	p2FakeHost
	sessionsByID   map[protocol.SessionID]protocol.Session
	latestDesk     map[string]protocol.SessionID
	transcripts    map[protocol.SessionID][]native.SessionTranscriptEntry
	startedHidden  []native.ModuleSessionStart
	hiddenReviewID protocol.SessionID
	nextEventSeq   byte
	nextTurnSeq    byte
	published      []native.WakeEvent
	stopped        []protocol.SessionID
	queueErr       error
}

func (h *preReviewTestHost) StopSession(_ context.Context, session protocol.SessionID) error {
	h.stopped = append(h.stopped, session)
	return nil
}

func (h *preReviewTestHost) ReadSessionTranscript(_ context.Context, session protocol.SessionID, limit int) ([]native.SessionTranscriptEntry, error) {
	entries := h.transcripts[session]
	if limit > 0 && len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	return append([]native.SessionTranscriptEntry(nil), entries...), nil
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

func TestPreReviewReworkInstructionHasNoRoundLimit(t *testing.T) {
	var item assistant.Item
	if err := json.Unmarshal([]byte(`{"id":7,"pre_review_round":255}`), &item); err != nil {
		t.Fatal(err)
	}
	item.PreReviewRound++
	item.PreReviewStatus = assistant.PreReviewReturned
	item.PreReviewNote = "Check the result again."
	if got := taskReworkInstruction(item); got != "[Pre-review rework requested for #T-7 (round 256)]\n\nCheck the result again." {
		t.Fatalf("unexpected rework instruction: %q", got)
	}
}

func TestOwnerPreReviewLifecycleNoAutomaticReworkAndFallback(t *testing.T) {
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

	base := &preReviewTestHost{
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
			execSess: {ID: execSess, Config: protocol.SessionConfig{Permission: protocol.PermissionSmart}},
		},
		latestDesk: map[string]protocol.SessionID{
			assistant.SquadDeskAssociation + ":" + teamID.String(): deskSess,
		},
	}
	host := newIsolatedPreReviewHost(t, base)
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
	// A desktop refresh can import this revision into the shared store before
	// the delivery observer runs. The owner still receives the pre-review.
	if err := store.ImportNodeWork(host.LocalNodeID(), []protocol.ProjectTaskWork{workDel1}); err != nil {
		t.Fatal(err)
	}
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

	// 4. Hidden review sessions can read, clarify, and report.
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
	var readTool, inputTool, completeTool native.Tool
	for _, tl := range hiddenTools {
		switch tl.Definition.Name {
		case "read_task_session":
			readTool = tl
		case "request_task_input":
			inputTool = tl
		case "return_task_for_rework":
			t.Fatal("hidden review exposed rework")
		case "complete_task_pre_review":
			completeTool = tl
		}
	}
	if len(hiddenTools) != 3 || readTool.Execute == nil || inputTool.Execute == nil || completeTool.Execute == nil {
		t.Fatalf("expected only 3 review tools on hidden pre-review session, got %d tools", len(hiddenTools))
	}
	host.transcripts = map[protocol.SessionID][]native.SessionTranscriptEntry{
		execSess: {
			{Sequence: 1, Author: "assistant", Text: "Implemented cache without tests", Tools: []string{"edit_file: cache.go"}},
		},
	}
	readArgs, _ := json.Marshal(map[string]any{"item": item.ID, "limit": 5})
	readRes := readTool.Execute(t.Context(), native.ToolRequest{ID: "rd-1", Name: "read_task_session", Arguments: readArgs})
	if readRes.Error {
		t.Fatalf("read_task_session error: %+v", readRes)
	}

	// 5. Even a direct server invocation cannot return work from a hidden turn.
	reworkTool, err := buildReturnTaskForReworkTool(catalogSpec(t, "return_task_for_rework"), host, svc, leadInv, protocol.ProjectID{})
	if err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"item": item.ID, "feedback": "Add unit tests for cache eviction"})
	call := native.ToolRequest{ID: "rw-hidden", Name: "return_task_for_rework", Arguments: args}
	if err := reworkTool.Prepare(t.Context(), call); !faultIs(err, protocol.ErrorCodePermissionDenied) {
		t.Fatalf("hidden rework prepared: %v", err)
	}
	if result := reworkTool.Execute(t.Context(), call); result.Failure == nil || result.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("hidden rework executed: %+v", result)
	}
	if current, ok, err := store.Item(item.ID); err != nil || !ok || current.Revision != item.Revision ||
		current.PreReviewRound != 0 || current.PreReviewStatus != assistant.PreReviewPending || len(host.turns) != 1 {
		t.Fatalf("hidden review restarted execution: %+v err=%v", current, err)
	}

	// 6. Owner calls complete_task_pre_review WITH owner_ask -> stays InReview with OwnerAsk set, posts clean report to deskSess.
	passArgs, _ := json.Marshal(map[string]any{
		"item":      item.ID,
		"summary":   "缓存实现已交付，尚未补充单测。",
		"done":      []string{"实现缓存层"},
		"skipped":   []string{"驱逐单测", "压测"},
		"next":      "确认后合并",
		"owner_ask": "请确认并合并缓存分支",
	})
	res := completeTool.Execute(t.Context(), native.ToolRequest{ID: "pass-1", Name: "complete_task_pre_review", Arguments: passArgs})
	if res.Error {
		t.Fatalf("complete_task_pre_review error: %+v", res)
	}
	finalItem, _, _ := store.Item(item.ID)
	if finalItem.Status != assistant.InReview || finalItem.PreReviewStatus != assistant.PreReviewPassed || finalItem.OwnerAsk != "请确认并合并缓存分支" {
		t.Fatalf("after complete_task_pre_review(with owner_ask): %+v", finalItem)
	}
	if len(host.deliveries) != 1 || host.deliveries[0].Session != deskSess || !strings.Contains(host.deliveries[0].Text, "实现缓存层") || !strings.Contains(host.deliveries[0].Text, "限制与待确认") ||
		!strings.Contains(host.deliveries[0].Text, fmt.Sprintf(" r%d", finalItem.Revision)) || !strings.Contains(host.deliveries[0].Text, finalItem.OwnerAsk) {
		t.Fatalf("expected 1 structured Chinese delivery post to deskSess, got %+v", host.deliveries)
	}
	// A duplicate/stale pre-review turn cannot finalize the same delivery a second time.
	dupRes := completeTool.Execute(t.Context(), native.ToolRequest{ID: "pass-dup", Name: "complete_task_pre_review", Arguments: passArgs})
	if !dupRes.Error && dupRes.Failure == nil {
		t.Fatalf("expected duplicate pre-review completion to be rejected, got %+v", dupRes)
	}

	// 6b. Interactive boss confirmation via accept_task completes the task to Done and clears OwnerAsk.
	interactiveInv := &native.AgentInvocation{Session: deskSession}
	interactiveInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	interactiveInv.Turn.Roles.SelectedRole = leadID
	acceptTool, err := buildAcceptTaskTool(catalogSpec(t, "accept_task"), host, svc, interactiveInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildAcceptTaskTool: %v", err)
	}
	if acceptTool.ReadOnly || acceptTool.Concurrent || !acceptTool.Approval || acceptTool.Binding == nil || !acceptTool.Binding.DiscussionAllowed || acceptTool.Binding.Operation != nil {
		t.Fatalf("accept_task must request one user decision for this write: %+v", acceptTool)
	}
	unversioned, _ := json.Marshal(map[string]any{"item": finalItem.ID, "note": "Approved"})
	oldCall := native.ToolRequest{ID: "unversioned", Name: "accept_task", Arguments: unversioned}
	if err := acceptTool.Prepare(t.Context(), oldCall); !faultIs(err, protocol.ErrorCodeInvalidRequest) {
		t.Fatalf("unversioned confirmation prepared: %v", err)
	}
	if result := acceptTool.Execute(t.Context(), oldCall); result.Failure == nil || result.Failure.Code != protocol.ErrorCodeInvalidRequest {
		t.Fatalf("unversioned acceptance executed: %+v", result)
	}
	acceptArgs, _ := json.Marshal(map[string]any{"item": finalItem.ID, "revision": finalItem.Revision, "note": "已确认，请合并"})
	acceptCall := native.ToolRequest{ID: "acc-1", Name: "accept_task", Arguments: acceptArgs}
	if err := acceptTool.Prepare(t.Context(), acceptCall); err != nil {
		t.Fatal(err)
	}
	if ares := acceptTool.Execute(t.Context(), acceptCall); ares.Error {
		t.Fatalf("accept_task failed: %+v", ares)
	}
	acceptedItem, _, _ := store.Item(item.ID)
	if acceptedItem.Status != assistant.Done || acceptedItem.OwnerAsk != "" {
		t.Fatalf("after accept_task: %+v, want Done with empty OwnerAsk", acceptedItem)
	}

	// A successful review turn which only produced text leaves the decision with the owner.
	if _, err := store.Deliver(acceptedItem.ID, acceptedItem.Revision, "Fresh delivery"); err != nil {
		// Reopen to InProgress first since acceptedItem is Done.
		if _, merr := store.Move(acceptedItem.ID, acceptedItem.Revision, assistant.InProgress); merr != nil {
			t.Fatal(merr)
		}
		reopened, _, _ := store.Item(acceptedItem.ID)
		if _, derr := store.Deliver(reopened.ID, reopened.Revision, "Fresh delivery"); derr != nil {
			t.Fatal(derr)
		}
	}
	cur, _, _ := store.Item(acceptedItem.ID)
	cur, err = store.StartPreReview(cur.ID, cur.Revision)
	if err != nil {
		t.Fatal(err)
	}
	trackedTurn := protocol.TurnID{0x99, 0x01}
	if err := store.RecordPreReviewTurn(cur.ID, cur.Revision, trackedTurn); err != nil {
		t.Fatal(err)
	}
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session:   host.hiddenReviewID,
		Turn:      trackedTurn,
		Status:    "completed",
		ReplyText: "初审完成，已全部完成。",
	})
	undecided, _, _ := store.Item(cur.ID)
	if undecided.Status != assistant.InReview || !undecided.NeedsOwnerReview() || undecided.OwnerAction != assistant.OwnerActionReply ||
		undecided.OwnerAsk != fallbackPreReviewOwnerAsk || undecided.Delivery != cur.Delivery {
		t.Fatalf("text-only reviewer lost the delivery or the owner's decision: %+v", undecided)
	}
	reviews, err := store.ListInbox(project, false)
	if err != nil || len(reviews) != 1 || reviews[0].Kind != assistant.InboxReview || reviews[0].Item != undecided.ID {
		t.Fatalf("missing owner review for the text-only turn: %+v, %v", reviews, err)
	}
	if len(host.deliveries) != 2 || !strings.Contains(host.deliveries[1].Text, fallbackPreReviewOwnerAsk) ||
		!strings.Contains(host.deliveries[1].Text, fmt.Sprintf(" r%d", undecided.Revision)) {
		t.Fatalf("missing versioned fallback report in the owner chat: %+v", host.deliveries)
	}

	// 8. Failed/interrupted pre-review turn MUST NOT auto-accept to Done; keeps InReview with fallback OwnerAsk.
	if _, err := store.Move(undecided.ID, undecided.Revision, assistant.InProgress); err != nil {
		t.Fatal(err)
	}
	reopened2, _, _ := store.Item(undecided.ID)
	reopened2, err = store.Deliver(reopened2.ID, reopened2.Revision, "Unverified risky delivery")
	if err != nil {
		t.Fatal(err)
	}
	reopened2, err = store.StartPreReview(reopened2.ID, reopened2.Revision)
	if err != nil {
		t.Fatal(err)
	}
	failedTurn := protocol.TurnID{0x99, 0x02}
	if err := store.RecordPreReviewTurn(reopened2.ID, reopened2.Revision, failedTurn); err != nil {
		t.Fatal(err)
	}
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session: host.hiddenReviewID,
		Turn:    failedTurn,
		Status:  protocol.ConversationStatusFailed,
	})
	failedFinal, _, _ := store.Item(reopened2.ID)
	if failedFinal.Status != assistant.InReview || failedFinal.PreReviewStatus != assistant.PreReviewPassed || failedFinal.OwnerAsk == "" {
		t.Fatalf("failed pre-review turn auto-accepted or dropped OwnerAsk: %+v", failedFinal)
	}
	openReviews, err := store.ListInbox(project, false)
	if err != nil || len(openReviews) != 1 || openReviews[0].Kind != assistant.InboxReview || openReviews[0].Item != failedFinal.ID {
		t.Fatalf("expected fallback InboxReview for failed pre-review turn, got %+v (%v)", openReviews, err)
	}
}

func TestUnmergedDeliveryRequiresItsOwnPreReviewDecision(t *testing.T) {
	project, main, tree := protocol.ProjectID{1}, protocol.WorktreeID{2}, protocol.WorktreeID{3}
	host, svc, store := newWorktreeTestHost(t, project, main, tree)
	host.remote = protocol.NodeID{9}
	host.mainStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("main"), Head: new("base")}
	host.taskStatus = protocol.GitStatus{Kind: protocol.RepositoryKindReady, Branch: new("task/fix"), Head: new("first")}
	_, first, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Revision: 2, ExecutionNode: &host.remote, Project: project,
		Worktree: tree, Branch: "task/fix", ManagedWorktree: true, Title: "Fix", State: protocol.ProjectTaskWorkSubmitted,
		Session: new(protocol.SessionID{5}), Turn: new(protocol.TurnID{6}), Detail: "First delivery",
	}, "role:lead")
	if err != nil {
		t.Fatal(err)
	}
	oldTurn, currentTurn := protocol.TurnID{7}, protocol.TurnID{8}
	svc.beginPreReviewQueue()
	if err := store.RecordPreReviewTurn(first.ID, first.Revision, oldTurn); err != nil {
		t.Fatal(err)
	}
	svc.finishPreReviewQueue(oldTurn, first.ID, nil)
	second, err := store.Deliver(first.ID, first.Revision, "Revised fix on the isolated branch")
	if err != nil {
		t.Fatal(err)
	}
	second, err = store.StartPreReview(second.ID, second.Revision)
	if err != nil {
		t.Fatal(err)
	}
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Turn: oldTurn, Status: protocol.ConversationStatusCompleted, ReplyText: "First delivery looks good",
	})
	if current, _, err := store.Item(first.ID); err != nil || current != second {
		t.Fatalf("obsolete review changed the revised delivery: %+v, %v", current, err)
	}
	if err := store.RecordPreReviewTurn(second.ID, second.Revision, currentTurn); err != nil {
		t.Fatal(err)
	}
	const summary = "I could not verify the change."
	event := native.TurnCompletionEvent{Turn: currentTurn, Status: protocol.ConversationStatusCompleted, ReplyText: summary}
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, event)
	svc.handleOwnerPreReviewTurnCompleted(t.Context(), host, event)
	got, _, err := store.Item(first.ID)
	if err != nil || got.Status != assistant.InReview || !got.NeedsOwnerReview() || got.OwnerAction != assistant.OwnerActionReply ||
		got.OwnerAsk != fallbackPreReviewOwnerAsk || got.Revision != second.Revision+1 || got.Delivery != second.Delivery || got.PreReviewNote != summary {
		t.Fatalf("unmerged delivery lost its pending decision: %+v, %v", got, err)
	}
	inbox, err := store.ListInbox(project, false)
	if err != nil || len(inbox) != 1 || inbox[0].Kind != assistant.InboxReview || inbox[0].Item != got.ID || inbox[0].Body != summary {
		t.Fatalf("missing owner review of the revised delivery: %+v, %v", inbox, err)
	}
	receipt, err := store.TaskMerge(first.ID)
	if err != nil || receipt != (assistant.TaskMerge{}) || len(host.commands) != 0 || len(host.forwarded) != 0 || *host.mainStatus.Head != "base" || host.removed {
		t.Fatalf("text-only review changed Git: receipt=%+v local=%v remote=%v err=%v", receipt, host.commands, host.forwarded, err)
	}
}

func TestEventDrivenTurnCompletionWakesOwnerAndIgnoresManualStop(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	project := protocol.ProjectID{0x11, 0x01}
	teamID := protocol.TeamID{0x21, 0x01}
	leadID := protocol.RoleID{0x31, 0x01}
	workerID := protocol.RoleID{0x31, 0x02}
	deskSess := protocol.SessionID{0x41, 0x01}
	execSess := protocol.SessionID{0x41, 0x02}
	teamKey := "team:" + teamID.String()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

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

	base := &preReviewTestHost{
		p2FakeHost: p2FakeHost{
			fakeCommandCenterHost: fakeCommandCenterHost{
				projects: map[protocol.ProjectID]string{project: "sailry-code"},
				roles: []protocol.RoleProfile{
					{ID: leadID, Revision: 1, Name: "Lead Bot", Key: "lead"},
					{ID: workerID, Revision: 1, Name: "Dev Bot", Key: "dev"},
				},
				teams: []protocol.TeamProfile{
					{ID: teamID, Revision: 1, Name: "Dev Squad", Lead: &leadID, Members: []protocol.RoleID{leadID, workerID}},
				},
			},
		},
		sessionsByID: map[protocol.SessionID]protocol.Session{deskSess: deskSession, execSess: {ID: execSess, Config: protocol.SessionConfig{Permission: protocol.PermissionSmart}}},
		latestDesk:   map[string]protocol.SessionID{assistant.SquadDeskAssociation + ":" + teamID.String(): deskSess},
		transcripts: map[protocol.SessionID][]native.SessionTranscriptEntry{
			execSess: {
				{Sequence: 1, Author: "assistant", Text: "Should we drop legacy tokens or keep them for 30 days?", Tools: []string{"read_file: auth.go"}},
			},
		},
	}
	host := newIsolatedPreReviewHost(t, base)
	host.now = now
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	workID := protocol.NewRequestID()
	startTurn := protocol.TurnID{0x61, 0x01}
	workStart := protocol.ProjectTaskWork{
		ID: workID, Revision: 1, Project: project, Title: "Auth token cleanup",
		Message: "Clean up old auth tokens", State: protocol.ProjectTaskWorkInProgress,
		Source: &deskSess, Session: &execSess, Turn: &startTurn,
		Team: &protocol.TeamSelection{ID: teamID}, SourceGroup: &teamID,
		CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}
	svc.OnProjectTaskWorkReported(t.Context(), workStart)
	item, found, err := store.ItemByAssignment(execSess)
	if err != nil || !found {
		t.Fatalf("expected bound item, got (%+v, %v, %v)", item, found, err)
	}

	// 1. User manually stops execution -> silently ignored (no wake, no alert, no blocked inbox).
	svc.handleTaskExecutionTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session: execSess,
		Turn:    protocol.TurnID{0x61, 0x02},
		Status:  protocol.ConversationStatusCancelled,
	})
	if len(host.published) != 0 || len(host.deliveries) != 0 {
		t.Fatalf("manual stop should be silent, got published=%+v deliveries=%+v", host.published, host.deliveries)
	}
	if inboxes, _ := store.ListInbox(project, false); len(inboxes) != 0 {
		t.Fatalf("manual stop should not create inbox items, got %+v", inboxes)
	}
	if stoppedItem, ok, err := store.Item(item.ID); err != nil || !ok || stoppedItem.Status != assistant.Failed {
		t.Fatalf("manual stop should mark task Failed, got (%+v, %v, %v)", stoppedItem, ok, err)
	}

	// 2. Execution turn finishes with status=completed without calling report_project_task ->
	// wakes owner Bot in hidden session (no "stalled" error), and Bot can call request_task_input.
	svc.handleTaskExecutionTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session:   execSess,
		Turn:      protocol.TurnID{0x61, 0x03},
		Status:    protocol.ConversationStatusCompleted,
		ReplyText: "Should we drop legacy tokens or keep them for 30 days?",
	})
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicOwnerPreReview {
		t.Fatalf("expected 1 owner.pre_review wake on turn completion, got %+v", host.published)
	}
	if err := handleOwnerPreReviewWake(t.Context(), host, host.published[0]); err != nil {
		t.Fatalf("handleOwnerPreReviewWake: %v", err)
	}
	if len(host.turns) != 1 || !strings.Contains(host.turns[0].Message.Text, "Should we drop legacy tokens") {
		t.Fatalf("expected hidden review turn with execution reply, got %+v", host.turns)
	}
	hiddenInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: host.hiddenReviewID,
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      ownerPreReviewAssociationKind,
				ID:        teamKey,
			},
		},
	}
	hiddenInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: assistantModuleID, Label: ownerPreReviewOriginLabel}
	hiddenInv.Turn.Roles.Team = &protocol.TeamReference{ID: teamID, Revision: 1}
	hiddenInv.Turn.Roles.SelectedRole = leadID
	tools, err := (module{}).ToolsForTurn(t.Context(), host, hiddenInv)
	if err != nil {
		t.Fatalf("ToolsForTurn: %v", err)
	}
	var inputTool, completeTool native.Tool
	for _, tl := range tools {
		switch tl.Definition.Name {
		case "request_task_input":
			inputTool = tl
		case "return_task_for_rework":
			t.Fatal("hidden review exposed rework")
		case "complete_task_pre_review":
			completeTool = tl
		}
	}
	qArgs, _ := json.Marshal(map[string]any{"item": item.ID, "question": "旧 token 是直接清理，还是保留 30 天？（建议保留 30 天）"})
	qRes := inputTool.Execute(t.Context(), native.ToolRequest{ID: "ask-1", Name: "request_task_input", Arguments: qArgs})
	if qRes.Error {
		t.Fatalf("request_task_input error: %+v", qRes)
	}
	afterAsk, _, _ := store.Item(item.ID)
	if afterAsk.Status != assistant.InProgress || afterAsk.NeedsInput == "" || afterAsk.PreReviewStatus != "" {
		t.Fatalf("after request_task_input = %+v", afterAsk)
	}
	if len(host.deliveries) != 1 || !strings.Contains(host.deliveries[0].Text, "旧 token") {
		t.Fatalf("expected signed question posted to desk, got %+v", host.deliveries)
	}

	// 3. A failed execution is reported once and only an interactive request
	// can restart the existing execution session.
	failure := native.TurnCompletionEvent{
		Session: execSess, Turn: protocol.TurnID{0x61, 0x04}, Status: protocol.ConversationStatusFailed,
		Error: "upstream timeout", ReplyText: "failed while running go test",
	}
	svc.handleTaskExecutionTurnCompleted(t.Context(), host, failure)
	svc.handleTaskExecutionTurnCompleted(t.Context(), host, failure)
	failed, found, err := store.Item(item.ID)
	if err != nil || !found || failed.Status != assistant.Failed || !strings.Contains(failed.FailureReason, failure.Error) ||
		failed.NeedsInput != "" || failed.PreReviewStatus != "" || failed.PreReviewRound != 0 {
		t.Fatalf("execution failure: %+v err=%v", failed, err)
	}
	if len(host.published) != 1 || len(host.turns) != 1 || len(host.deliveries) != 2 || !strings.Contains(host.deliveries[1].Text, failure.Error) {
		t.Fatalf("unexpected failure handling: wakes=%d turns=%d posts=%+v", len(host.published), len(host.turns), host.deliveries)
	}
	deskInv := &native.AgentInvocation{Session: deskSession}
	deskInv.Turn.Roles.Team = deskSession.Roles.Team
	deskInv.Turn.Roles.SelectedRole = leadID
	interactiveRework, err := buildReturnTaskForReworkTool(catalogSpec(t, "return_task_for_rework"), host, svc, deskInv, protocol.ProjectID{})
	if err != nil {
		t.Fatal(err)
	}
	rwArgs, _ := json.Marshal(map[string]any{"item": item.ID, "feedback": "Retry go test after transient timeout."})
	rwRes := interactiveRework.Execute(t.Context(), native.ToolRequest{ID: "retry-1", Name: "return_task_for_rework", Arguments: rwArgs})
	if rwRes.Error || rwRes.Failure != nil || len(host.turns) != 2 || host.turns[1].Session != execSess || !strings.Contains(host.turns[1].Message.Text, "Retry go test") {
		t.Fatalf("explicit rework: %+v turns=%+v", rwRes, host.turns)
	}
	resumed, found, err := store.Item(item.ID)
	if err != nil || !found || resumed.Status != assistant.InProgress || resumed.PreReviewRound != 0 || resumed.FailureReason != "" {
		t.Fatalf("interactive retry: %+v err=%v", resumed, err)
	}

	// 4. Complete task via complete_task_pre_review(no owner_ask -> Done); subsequent manual turns are ignored.
	cur, _, _ := store.Item(item.ID)
	cur, err = store.StartTurnReview(cur.ID, cur.Revision, "All tests passed.")
	if err != nil {
		t.Fatal(err)
	}
	cArgs, _ := json.Marshal(map[string]any{"item": cur.ID, "summary": "已完成旧 token 清理", "done": []string{"保留 30 天并补充单测"}, "next": "已全部完成"})
	cRes := completeTool.Execute(t.Context(), native.ToolRequest{ID: "done-1", Name: "complete_task_pre_review", Arguments: cArgs})
	if cRes.Error {
		t.Fatalf("complete_task_pre_review error: %+v", cRes)
	}
	publishedBefore := len(host.published)
	svc.handleTaskExecutionTurnCompleted(t.Context(), host, native.TurnCompletionEvent{
		Session:   execSess,
		Turn:      protocol.TurnID{0x61, 0x05},
		Status:    protocol.ConversationStatusCompleted,
		ReplyText: "Casual follow-up after task Done",
	})
	if len(host.published) != publishedBefore {
		t.Fatalf("turn on Done task must not trigger new wakes, got %d vs %d", len(host.published), publishedBefore)
	}

	// 5. Verify explicit outcome="failed" and outcome="merge" / "reply" via complete_task_pre_review.
	for i, tc := range []struct {
		outcome         string
		managedWorktree bool
		ask             string
		wantStatus      assistant.Status
		wantAction      string
	}{
		{"reply", false, "发现 8 个问题，是否安排修复？", assistant.InReview, assistant.OwnerActionReply},
		{"merge", false, "主目录改完不需要合并按钮。", assistant.InReview, assistant.OwnerActionReply},
		{"merge", true, "代码和单测均已通过，请确认合并。", assistant.InReview, assistant.OwnerActionMerge},
		{"failed", false, "依赖服务不可达，无法继续执行。", assistant.Failed, ""},
	} {
		wID := protocol.RequestID{0x70, byte(i + 1)}
		sID := protocol.SessionID{0x71, byte(i + 1)}
		tID := protocol.TurnID{0x72, byte(i + 1)}
		rev := uint64(1)
		work := protocol.ProjectTaskWork{
			ID: wID, Revision: 1, Project: project, Title: "Outcome " + tc.outcome, State: protocol.ProjectTaskWorkInProgress,
			Team: &protocol.TeamSelection{ID: teamID, Revision: &rev}, SourceGroup: &teamID,
			Session: &sID, Turn: &tID, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
		}
		if tc.managedWorktree {
			work.Worktree = protocol.WorktreeID{0x73, byte(i + 1)}
			work.Branch = "task/fix-auth"
			work.ManagedWorktree = true
			work.DeliveryCommit = "reviewed"
			work.State, work.Detail = protocol.ProjectTaskWorkSubmitted, "run summary"
		}
		_, card, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), work, teamKey)
		if err != nil {
			t.Fatalf("seed %s card: %v", tc.outcome, err)
		}
		if _, err := store.StartTurnReview(card.ID, card.Revision, "run summary"); err != nil {
			t.Fatalf("StartTurnReview %s: %v", tc.outcome, err)
		}
		args, _ := json.Marshal(map[string]any{
			"item":      card.ID,
			"outcome":   tc.outcome,
			"summary":   "审查完成",
			"owner_ask": tc.ask,
		})
		res := completeTool.Execute(t.Context(), native.ToolRequest{ID: "out-" + tc.outcome, Name: "complete_task_pre_review", Arguments: args})
		if res.Error {
			t.Fatalf("complete_task_pre_review(%s) failed: %+v", tc.outcome, res)
		}
		after, ok, err := store.Item(card.ID)
		if err != nil || !ok {
			t.Fatalf("reload %s: %v", tc.outcome, err)
		}
		if after.Status != tc.wantStatus || after.OwnerAction != tc.wantAction {
			t.Fatalf("outcome=%s got (status=%s, action=%q), want (%s, %q)", tc.outcome, after.Status, after.OwnerAction, tc.wantStatus, tc.wantAction)
		}
		if tc.outcome == "failed" && after.FailureReason != tc.ask {
			t.Fatalf("outcome=failed failure_reason=%q, want %q", after.FailureReason, tc.ask)
		}
		if tc.outcome == "failed" {
			host.sessionsByID[sID] = protocol.Session{ID: sID, Config: protocol.SessionConfig{Permission: protocol.PermissionSmart}}
			// Verify interactive owner can resume a Failed task on its existing execution session.
			resumeArgs, _ := json.Marshal(map[string]any{
				"item":     after.ID,
				"feedback": "继续基于已完成子代理结果完成汇总输出。",
			})
			resumeRes := interactiveRework.Execute(t.Context(), native.ToolRequest{ID: "resume-failed", Name: "return_task_for_rework", Arguments: resumeArgs})
			if resumeRes.Error || resumeRes.Failure != nil {
				t.Fatalf("interactive owner resuming failed task failed: %+v", resumeRes)
			}
			resumed, ok, err := store.Item(after.ID)
			if err != nil || !ok || resumed.Status != assistant.InProgress || resumed.FailureReason != "" {
				t.Fatalf("resumed failed task = %+v (ok=%v, err=%v)", resumed, ok, err)
			}
		}
	}

	// 6. Verify structured sections on complete_task_pre_review persist and round-trip.
	secWorkID := protocol.RequestID{0x79, 0x01}
	secSessID := protocol.SessionID{0x79, 0x02}
	secTurnID := protocol.TurnID{0x79, 0x03}
	secRev := uint64(1)
	_, secCard, _, err := store.ImportNodeWorkDetailedWithOwner(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: secWorkID, Revision: 1, Project: project, Title: "Structured report", State: protocol.ProjectTaskWorkInProgress,
		Team: &protocol.TeamSelection{ID: teamID, Revision: &secRev}, SourceGroup: &teamID,
		Session: &secSessID, Turn: &secTurnID, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}, teamKey)
	if err != nil {
		t.Fatalf("seed structured report card: %v", err)
	}
	if _, err := store.StartTurnReview(secCard.ID, secCard.Revision, "raw delivery"); err != nil {
		t.Fatalf("StartTurnReview structured: %v", err)
	}
	secArgs, _ := json.Marshal(map[string]any{
		"item":    secCard.ID,
		"outcome": "done",
		"summary": "审查完成，发现 2 项问题。",
		"sections": []map[string]string{
			{"title": "结论", "content": "核心链路正常，存在 2 处边界风险。"},
			{"title": "重点发现", "content": "- auth.go:42 缺少空值检查\n- store.go:88 未关闭游标"},
		},
	})
	secRes := completeTool.Execute(t.Context(), native.ToolRequest{ID: "sec-1", Name: "complete_task_pre_review", Arguments: secArgs})
	if secRes.Error {
		t.Fatalf("complete_task_pre_review with sections failed: %+v", secRes)
	}
	secAfter, ok, err := store.Item(secCard.ID)
	if err != nil || !ok || secAfter.ReportSections.Len() != 2 || secAfter.ReportSections.Items()[0].Title != "结论" {
		t.Fatalf("expected 2 persisted report sections, got %+v (ok=%v, err=%v)", secAfter.ReportSections, ok, err)
	}
}

func TestPeerReviewHiddenSessionInheritsGroupModelAndRotatesOnDrift(t *testing.T) {
	leadID := protocol.RoleID{0x81}
	reviewerID := protocol.RoleID{0x82}
	teamID := protocol.TeamID{0x83}
	provOld := protocol.ProviderID{0x84}
	provNew := protocol.ProviderID{0x85}
	reusedSess := protocol.SessionID{0x86}
	freshSess := protocol.SessionID{0x87}

	host := &sessionContinueTestHost{
		nextSess: reusedSess,
		priorSession: &protocol.Session{
			ID:     reusedSess,
			Config: protocol.SessionConfig{Provider: provOld, Model: "stale-model"},
		},
		roles: []protocol.RoleProfile{
			{ID: leadID, Revision: 1, Key: "lead", Name: "Lead", Model: &protocol.RoleModel{Provider: provNew, Model: "lead-model"}},
			{ID: reviewerID, Revision: 1, Key: "reviewer", Name: "Reviewer"}, // no standalone Role.Model
		},
		teams: []protocol.TeamProfile{
			{ID: teamID, Revision: 1, Name: "Dev Group", Lead: &leadID, Members: []protocol.RoleID{leadID, reviewerID}},
		},
	}
	item := assistant.Item{
		ID:           91,
		SourceGroup:  "team:" + teamID.String(),
		ReviewerRole: "role:" + reviewerID.String(),
	}
	// First StartModuleSession returns reusedSess (with stale-model); drift check
	// must trigger a second fresh StartModuleSession (ReuseActiveAssociations empty)
	// with reviewerID inheriting Lead's model (provNew / lead-model).
	sid, err := resolveOwnerPreReviewSession(t.Context(), host, item, item.ReviewerRole)
	if err != nil {
		t.Fatalf("resolveOwnerPreReviewSession: %v", err)
	}
	_ = sid
	_ = freshSess
	if len(host.started) != 2 {
		t.Fatalf("expected drift rotation to issue 2 StartModuleSession calls (reuse + fresh), got %d", len(host.started))
	}
	for i, req := range host.started {
		got, ok := req.Start.Models[reviewerID]
		if !ok || got.Provider != provNew || got.Model != "lead-model" {
			t.Fatalf("call %d missing inherited group lead model on peer reviewer: %+v", i, req.Start.Models)
		}
	}
	if len(host.started[0].ReuseActiveAssociations) != 1 || len(host.started[1].ReuseActiveAssociations) != 0 {
		t.Fatalf("expected call 0 reuse and call 1 fresh rotation, got reuse=%d fresh=%d",
			len(host.started[0].ReuseActiveAssociations), len(host.started[1].ReuseActiveAssociations))
	}
}

func TestExecutionFailureReportsWithoutAutomaticReview(t *testing.T) {
	for _, scenario := range []string{"interrupted", "reported before completion", "remote batch", "interrupted batch"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			project, team := protocol.ProjectID{1}, protocol.TeamID{2}
			exec, turn := protocol.SessionID{3}, protocol.TurnID{4}
			host := &preReviewTestHost{latestDesk: map[string]protocol.SessionID{assistant.SquadDeskAssociation + ":" + team.String(): {5}}}
			store := assistant.NewStore(t.TempDir())
			svc := &BoardService{host: host, store: store}
			host.svc = svc
			work := protocol.ProjectTaskWork{
				ID: protocol.NewRequestID(), Revision: 1, Project: project, Title: "Run checks", State: protocol.ProjectTaskWorkInProgress,
				Team: &protocol.TeamSelection{ID: team}, SourceGroup: &team, Session: &exec, Turn: &turn,
			}
			if scenario == "remote batch" {
				work.ExecutionNode = new(protocol.NodeID{8})
			}
			_, item, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(scenario, "batch") {
				item, err = store.AttachOrchestration(item.ID, "checks", assistant.BatchGoalParallel, protocol.RoleID{9}.String())
				if err != nil {
					t.Fatal(err)
				}
			}
			ev := native.TurnCompletionEvent{Session: exec, Turn: turn, Status: protocol.ConversationStatusInterrupted, Error: "Worker unavailable"}
			if scenario == "reported before completion" || scenario == "remote batch" {
				ev.Status = protocol.ConversationStatusFailed
				work.State, work.Detail, work.Revision, work.ReportTurn = protocol.ProjectTaskWorkFailed, ev.Error, 2, &turn
				if !svc.OnProjectTaskWorkReported(ctx, work) || !svc.OnProjectTaskWorkReported(ctx, work) {
					t.Fatal("failure receipt was not handled")
				}
			}
			if scenario != "remote batch" {
				svc.handleTaskExecutionTurnCompleted(ctx, host, ev)
				svc.handleTaskExecutionTurnCompleted(ctx, host, ev)
			}
			after, ok, err := store.Item(item.ID)
			if err != nil || !ok || after.Status != assistant.Failed || !strings.Contains(after.FailureReason, ev.Error) ||
				after.PreReviewStatus != "" || after.PreReviewRound != 0 || len(host.startedHidden) != 0 || len(host.turns) != 0 {
				t.Fatalf("execution restarted or not marked failed: %+v err=%v", after, err)
			}
			inbox, err := store.ListInbox(project, false)
			if err != nil || len(inbox) != 1 || inbox[0].Kind != assistant.InboxBlocked || !strings.Contains(inbox[0].Body, ev.Error) {
				t.Fatalf("expected one failure notice: %+v err=%v", inbox, err)
			}
			if item.BatchID != "" {
				if len(host.published) != 1 || host.published[0].Topic != wakeTopicBatchSynthesis || len(host.deliveries) != 0 {
					t.Fatalf("batch failure should release only synthesis: %+v posts=%+v", host.published, host.deliveries)
				}
			} else if len(host.published) != 0 || len(host.deliveries) != 1 || !strings.Contains(host.deliveries[0].Text, ev.Error) {
				t.Fatalf("expected a single failure alert: wakes=%+v posts=%+v", host.published, host.deliveries)
			}
		})
	}
}
