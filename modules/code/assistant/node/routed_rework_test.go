package assistantnode

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type reworkExecutorFixture struct {
	preReviewTestHost
	submits []string
	offline bool
	stops   []assistant.ExecutionStop
}

func (h *reworkExecutorFixture) QueueProjectTaskStop(_ context.Context, work protocol.RequestID, session protocol.SessionID) error {
	if h.offline {
		return errors.New("controller store unavailable")
	}
	h.stops = append(h.stops, assistant.ExecutionStop{Work: work, Session: session})
	return nil
}

func TestCancelledRemoteExecutionSurvivesCardDeletionUntilStopIsRecorded(t *testing.T) {
	path := t.TempDir()
	host := &reworkExecutorFixture{offline: true}
	svc := &BoardService{store: assistant.NewStore(path), host: host}
	task := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: protocol.ProjectID{3}, Session: new(protocol.SessionID{4}),
		Role: &protocol.RoleReference{ID: protocol.RoleID{9}, Revision: 1}, ExecutionNode: new(protocol.NodeID{2}),
		Turn: new(protocol.TurnID{2}), State: protocol.ProjectTaskWorkInProgress, Title: "Running task", Revision: 2}
	_, item, _, err := svc.store.ImportNodeWorkDetailed(host.LocalNodeID(), task)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = svc.store.MoveWithDelta(item.ID, item.Revision, assistant.Cancelled); err != nil {
		t.Fatal(err)
	}
	svc.deliverExecutionStops(t.Context())
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicRoutedStop {
		t.Fatal("failed stop handoff did not schedule a retry")
	}
	if _, _, err := svc.store.DeleteFinishedItems([]uint64{item.ID}); err != nil {
		t.Fatal(err)
	}
	svc.store, host.svc, host.offline = assistant.NewStore(path), svc, false
	for range 2 {
		if err := (module{}).OnWake(t.Context(), host, host.published[0]); err != nil {
			t.Fatal(err)
		}
	}
	if len(host.stops) != 1 || host.stops[0].Work != task.ID || host.stops[0].Session != *task.Session {
		t.Fatal("cancellation lost its original execution identity")
	}
}

func (h *reworkExecutorFixture) SubmitProjectTaskFollowUp(_ context.Context, work protocol.RequestID, revision uint64, message string) (protocol.TurnID, error) {
	h.submits = append(h.submits, work.String()+":"+message)
	if h.offline {
		return protocol.TurnID{}, errors.New("executor is offline")
	}
	if revision != 2 {
		return protocol.TurnID{}, errors.New("wrong executor delivery revision")
	}
	return protocol.TurnID{4}, nil
}

func TestRoutedReworkRestoresAfterRestartAndDisconnect(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	host := &reworkExecutorFixture{offline: true}
	store := assistant.NewStore(path)
	role := protocol.RoleReference{ID: protocol.RoleID{9}, Revision: 1}
	task := protocol.ProjectTaskWork{ID: protocol.RequestID{2}, Project: protocol.ProjectID{3}, Role: &role, Session: new(protocol.SessionID{4}),
		ExecutionNode: new(protocol.NodeID{2}), Turn: new(protocol.TurnID{2}), State: protocol.ProjectTaskWorkSubmitted,
		Detail: "First submission", Title: "Test task", Revision: 2, UpdatedAt: 20}
	_, initial, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), task)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReturnPreReviewWithDelta(initial.ID, initial.Revision, "Verify the missing case"); err != nil {
		t.Fatal(err)
	}
	// Reopen with only the saved decision; the process stopped before its first wake.
	host.svc = &BoardService{store: assistant.NewStore(path), host: host}
	if err := host.svc.restoreRoutedRework(ctx); err != nil || len(host.published) != 1 {
		t.Fatalf("restore wakes %v, error %v", host.published, err)
	}
	event := host.published[0]
	if err := (module{}).OnWake(ctx, host, event); err != nil || len(host.schedules) != 1 {
		t.Fatalf("offline retry schedules %v, error %v", host.schedules, err)
	}
	host.offline = false
	event.Schedule = new(protocol.ScheduleID{8})
	if err := (module{}).OnWake(ctx, host, event); err != nil || len(host.schedules) != 0 {
		t.Fatalf("reconnected retry schedules %v, error %v", host.schedules, err)
	}
	if len(host.submits) != 2 || host.submits[0] != host.submits[1] || !strings.Contains(host.submits[1], "Verify the missing case") {
		t.Fatalf("retries changed the submitted work or message: %v", host.submits)
	}
	task.FollowUpRevision, task.Revision, task.ReportTurn, task.ReportTurnStartedAt = 2, 3, new(protocol.TurnID{4}), 1
	task.Detail = "The missing case passed"
	_, item, effect, err := host.svc.store.ImportNodeWorkDetailed(host.LocalNodeID(), task)
	if err != nil || !effect.AppliedDelivery || item.Status != assistant.InReview || item.Delivery != task.Detail {
		t.Fatalf("revised delivery with skewed executor clock: %+v, %v", item, err)
	}
	if err := (module{}).OnWake(ctx, host, event); err != nil || len(host.submits) != 2 {
		t.Fatalf("stale wake sent again: %v, %v", host.submits, err)
	}
}

func TestInteractiveDeskOwnerCanReturnRoutedTaskForRework(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	roleID := protocol.RoleID{9}
	host := &reworkExecutorFixture{}
	host.roles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Executor Bot", Key: "exec"}}
	store := assistant.NewStore(path)
	svc := &BoardService{store: store, host: host}
	host.svc = svc

	roleRef := protocol.RoleReference{ID: roleID, Revision: 1}
	task := protocol.ProjectTaskWork{
		ID: protocol.RequestID{5}, Project: protocol.ProjectID{7}, Role: &roleRef,
		Session: new(protocol.SessionID{8}), ExecutionNode: new(protocol.NodeID{2}),
		Turn: new(protocol.TurnID{3}), State: protocol.ProjectTaskWorkSubmitted,
		Detail: "Routed submission", Title: "Routed task", Revision: 2, UpdatedAt: 50,
	}
	_, initial, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), task)
	if err != nil {
		t.Fatal(err)
	}
	initial, _, err = store.CompletePreReviewWithAskDelta(initial.ID, initial.Revision, "Needs owner sign-off", "Check edge case")
	if err != nil {
		t.Fatal(err)
	}

	deskInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: protocol.SessionID{0x44},
			Association: &protocol.ConversationAssociation{
				Namespace: "sailry-code",
				Kind:      assistant.BotDeskAssociation,
				ID:        roleID.String(),
			},
		},
	}
	deskInv.Turn.Roles.Profiles = []protocol.RoleProfile{{ID: roleID, Revision: 1, Name: "Executor Bot"}}
	reworkTool, err := buildReturnTaskForReworkTool(catalogSpec(t, "return_task_for_rework"), host, svc, deskInv, protocol.ProjectID{})
	if err != nil {
		t.Fatalf("buildReturnTaskForReworkTool: %v", err)
	}
	args, _ := json.Marshal(map[string]any{"item": initial.ID, "feedback": "Add retry backoff on timeout"})
	res := reworkTool.Execute(ctx, native.ToolRequest{ID: "interactive-rw", Name: "return_task_for_rework", Arguments: args})
	if res.Error || res.Failure != nil {
		t.Fatalf("interactive return_task_for_rework on routed task failed: %+v", res)
	}
	if len(host.published) != 1 || host.published[0].Topic != wakeTopicRoutedRework {
		t.Fatalf("expected 1 routed rework wake, got %+v", host.published)
	}
	if err := (module{}).OnWake(ctx, host, host.published[0]); err != nil {
		t.Fatalf("OnWake routed rework: %v", err)
	}
	if len(host.submits) != 1 || !strings.Contains(host.submits[0], "Add retry backoff on timeout") {
		t.Fatalf("expected SubmitProjectTaskFollowUp with interactive feedback, got %+v", host.submits)
	}
}

var _ native.ProjectTaskFollowUpHost = (*reworkExecutorFixture)(nil)

func TestCardReturnDispatchesOnceToTheAssignedExecutor(t *testing.T) {
	for _, remote := range []bool{false, true} {
		name := "local"
		if remote {
			name = "routed"
		}
		t.Run(name, func(t *testing.T) {
			project, session := protocol.ProjectID{3}, protocol.SessionID{4}
			host := &reworkExecutorFixture{}
			host.projects = map[protocol.ProjectID]string{project: "Project"}
			store := assistant.NewStore(t.TempDir())
			svc := &BoardService{store: store, host: host}
			host.svc = svc
			work := protocol.ProjectTaskWork{ID: protocol.NewRequestID(), Project: project, Session: &session,
				Turn: new(protocol.TurnID{2}), ModelExecutor: true, State: protocol.ProjectTaskWorkSubmitted,
				Detail: "First submission", Title: "Rework", Revision: 2, UpdatedAt: 20}
			if remote {
				work.ExecutionNode = new(protocol.NodeID{9})
			}
			_, card, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), work)
			if err != nil {
				t.Fatal(err)
			}
			const note = "Verify the retry after a disconnect."
			ctx := sdktest.WithModuleCallEnvironment(t.Context(), host, "")
			call := func(revision uint64, feedback string) (assistant.Item, error) {
				t.Helper()
				input, err := json.Marshal(map[string]any{"item": card.ID, "revision": revision, "note": feedback})
				if err != nil {
					t.Fatal(err)
				}
				output, err := svc.Call(ctx, protocol.NodeID{}, protocol.NewRequestID(), protocol.NativeModuleCall{
					Module: assistantModuleID, Scope: protocol.NativeModuleScopeProfile, Action: "card_return", Input: input,
				})
				var result assistant.Item
				if err == nil {
					err = json.Unmarshal(output, &result)
				}
				return result, err
			}
			host.user = protocol.User{ID: protocol.UserID{8}, State: "active"}
			if _, err := call(card.Revision, note); !faultIs(err, protocol.ErrorCodePermissionDenied) {
				t.Fatalf("return by another user: %v", err)
			}
			host.user = protocol.User{ID: protocol.UserID{1}, Local: true}
			returned, err := call(card.Revision, note)
			if err != nil || returned.Status != assistant.InProgress || returned.ReviewNote != note {
				t.Fatalf("owner return: %+v, %v", returned, err)
			}
			if _, err := call(card.Revision, note); !faultIs(err, protocol.ErrorCodeConflict) {
				t.Fatalf("stale review revision: %v", err)
			}
			if noop, err := call(returned.Revision, note); err != nil || noop.Revision != returned.Revision {
				t.Fatalf("same instruction: %+v, %v", noop, err)
			}
			if remote {
				if _, err := call(returned.Revision, "Change an outstanding request"); !faultIs(err, protocol.ErrorCodeConflict) {
					t.Fatalf("replaced an outstanding executor instruction: %v", err)
				}
				if len(host.published) != 1 || len(host.turns) != 0 || host.published[0].Topic != wakeTopicRoutedRework {
					t.Fatalf("routed return created wakes %v, turns %v", host.published, host.turns)
				}
				if err := (module{}).OnWake(ctx, host, host.published[0]); err != nil || len(host.submits) != 1 || !strings.Contains(host.submits[0], note) {
					t.Fatalf("routed follow-up: %v, %v", host.submits, err)
				}
			} else if len(host.published) != 0 || len(host.turns) != 1 || host.turns[0].Session != session ||
				!host.turns[0].AutoStart || !strings.Contains(host.turns[0].Message.Text, note) {
				t.Fatalf("local return created wakes %v, turns %v", host.published, host.turns)
			}
		})
	}
}

type lostReworkReplyHost struct{ preReviewTestHost }

func (h *lostReworkReplyHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	for _, admitted := range h.turns {
		if admitted.IdempotencyKey == req.IdempotencyKey && admitted.Session == req.Session && admitted.Message.Text == req.Message.Text {
			return protocol.TurnID{7}, nil
		}
	}
	_, err := h.preReviewTestHost.QueueModuleTurn(ctx, req)
	if err != nil {
		return protocol.TurnID{}, err
	}
	return protocol.TurnID{}, &protocol.Fault{Code: protocol.ErrorCodeOutcomeUnknown, Message: "turn admitted but reply lost"}
}

func TestLocalReworkRetriesTheSameAdmissionAfterRestart(t *testing.T) {
	ctx := t.Context()
	project, session := protocol.ProjectID{3}, protocol.SessionID{4}
	dir := t.TempDir()
	host := &lostReworkReplyHost{}
	store := assistant.NewStore(dir)
	svc := &BoardService{store: store, host: host}
	host.svc = svc
	_, card, _, err := store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: project, Session: &session, ModelExecutor: true, Revision: 2,
		Turn: new(protocol.TurnID{2}), State: protocol.ProjectTaskWorkSubmitted, Detail: "Ready", Title: "Review",
	})
	if err != nil {
		t.Fatal(err)
	}
	returned, receipt, err := svc.returnTaskForRework(ctx, host, card, "Run the missing check.", false)
	if err != nil || returned.LocalReworkRevision != returned.Revision || receipt.Queued == (protocol.EventID{}) || len(host.published) != 1 || len(host.turns) != 1 {
		t.Fatalf("return after lost admission reply = %+v, %+v, %v", returned, receipt, err)
	}
	event := host.published[0]
	host.published = nil
	svc.store = assistant.NewStore(dir)
	if err := svc.restoreRoutedRework(ctx); err != nil || len(host.published) != 1 || string(event.Payload) != string(host.published[0].Payload) {
		t.Fatalf("recovery changed the saved decision: %v, %v", host.published, err)
	}
	for range 2 {
		if err := (module{}).OnWake(ctx, host, event); err != nil {
			t.Fatal(err)
		}
	}
	saved, found, err := svc.store.Item(card.ID)
	if err != nil || !found || saved.LocalReworkRevision != 0 || saved.Revision != returned.Revision || len(host.turns) != 1 ||
		host.turns[0].Session != session || host.turns[0].IdempotencyKey == "" || !strings.Contains(host.turns[0].Message.Text, returned.ReviewNote) {
		t.Fatalf("admission replayed or lost the return: %+v, %v, %v", saved, host.turns, err)
	}
}

func TestRejectedLocalReworkRecordsTheAdmissionFailure(t *testing.T) {
	host := &preReviewTestHost{}
	svc := &BoardService{store: assistant.NewStore(t.TempDir()), host: host}
	host.svc = svc
	_, card, _, err := svc.store.ImportNodeWorkDetailed(host.LocalNodeID(), protocol.ProjectTaskWork{
		ID: protocol.NewRequestID(), Project: protocol.ProjectID{3}, Session: new(protocol.SessionID{4}), ModelExecutor: true, Revision: 2,
		Turn: new(protocol.TurnID{2}), State: protocol.ProjectTaskWorkSubmitted, Detail: "Ready", Title: "Review",
	})
	if err != nil {
		t.Fatal(err)
	}
	host.queueErr = &protocol.Fault{Code: protocol.ErrorCodeNotFound, Message: "execution session was removed"}
	if _, _, err := svc.returnTaskForRework(t.Context(), host, card, "Check again", false); !faultIs(err, protocol.ErrorCodeNotFound) {
		t.Fatalf("lost the admission failure: %v", err)
	}
	saved, _, err := svc.store.Item(card.ID)
	if err != nil || saved.Status != assistant.Failed || saved.LocalReworkRevision != 0 || !strings.Contains(saved.FailureReason, "session was removed") {
		t.Fatalf("task claimed to be running after admission failed: %+v, %v", saved, err)
	}
	if err := svc.restoreRoutedRework(t.Context()); err != nil || len(host.published) != 0 || len(host.turns) != 0 {
		t.Fatalf("replayed a refused admission: %v, %v, %v", host.published, host.turns, err)
	}
}
