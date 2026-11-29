package assistant

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestManualDoneRetainsLateFormalDeliveryUntilReviewed(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	session := protocol.SessionID{4}
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	owner := "role:" + role.ID.String()
	workID := protocol.RequestID{6}
	turn := protocol.TurnID{7}
	worktree := protocol.WorktreeID{8}

	// Start a task and manually move it to Done before the agent submits.
	work := protocol.ProjectTaskWork{
		ID: workID, Project: project, Worktree: worktree, Role: &role,
		Session: &session, Turn: &turn, Title: "Manual done card", Message: "Do the work",
		State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 120,
	}
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	moved, err := store.Move(items[0].ID, items[0].Revision, Done)
	if err != nil || moved.Status != Done || moved.PendingDelivery != "" {
		t.Fatalf("manual move to done = %+v, %v", moved, err)
	}
	// Reassigning owner after manual Done must NOT break late-delivery detection.
	reassigned, err := store.Reassign(moved.ID, moved.Revision, "self")
	if err != nil {
		t.Fatal(err)
	}

	// Late formal delivery arrives from the execution session.
	work.State = protocol.ProjectTaskWorkSubmitted
	work.Detail = "Completed docs and verified keyboard focus."
	work.Revision = 2
	work.UpdatedAt = reassigned.UpdatedAt + 20
	work.ReportTurn = &turn
	work.ReportTurnStartedAt = reassigned.UpdatedAt + 10
	_, after, effect, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !effect.AppliedLateDelivery || after.Status != Done || after.PendingDelivery != work.Detail || after.Delivery != "" {
		t.Fatalf("late delivery after manual done + reassign = item:%+v effect:%+v err:%v", after, effect, err)
	}

	// Moving out of Done must clear stale PendingDelivery.
	movedOut, err := store.Move(after.ID, after.Revision, InProgress)
	if err != nil || movedOut.PendingDelivery != "" || movedOut.PendingDeliveryTurn != (protocol.TurnID{}) {
		t.Fatalf("moving out of Done stranded PendingDelivery: %+v, %v", movedOut, err)
	}
	movedBackDone, err := store.Move(movedOut.ID, movedOut.Revision, Done)
	if err != nil || movedBackDone.PendingDelivery != "" {
		t.Fatalf("moving back to Done resurrected stale PendingDelivery: %+v, %v", movedBackDone, err)
	}

	// Receive another late delivery on a new turn, then Return it.
	turn2 := protocol.TurnID{9}
	work.Revision = 3
	work.Detail = "Second late delivery."
	work.ReportTurn = &turn2
	work.ReportTurnStartedAt = movedBackDone.UpdatedAt + 10
	work.UpdatedAt = movedBackDone.UpdatedAt + 20
	_, got, effect, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !effect.AppliedLateDelivery || got.PendingDelivery != work.Detail {
		t.Fatalf("second late delivery = %+v effect=%+v err=%v", got, effect, err)
	}
	returned, err := store.Return(got.ID, got.Revision, "Please cover narrow viewports too.")
	if err != nil {
		t.Fatal(err)
	}
	if returned.Status != InProgress || returned.PendingDelivery != "" || returned.Delivery != work.Detail || returned.ReviewNote != "Please cover narrow viewports too." {
		t.Fatalf("return late delivery = %+v", returned)
	}

	// Manually move to Done again and receive a third late delivery, then formally Accept it.
	moved3, err := store.Move(returned.ID, returned.Revision, Done)
	if err != nil {
		t.Fatal(err)
	}
	turn3 := protocol.TurnID{10}
	work.Revision = 4
	work.Detail = "Updated with narrow viewport verification."
	work.ReportTurn = &turn3
	work.ReportTurnStartedAt = moved3.UpdatedAt + 10
	work.UpdatedAt = moved3.UpdatedAt + 20
	if err := store.ImportNodeWork(node, []protocol.ProjectTaskWork{work}); err != nil {
		t.Fatal(err)
	}
	items, _ = store.List()
	accepted, err := store.Accept(items[0].ID, items[0].Revision, "Verified.")
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Status != Done || accepted.PendingDelivery != "" || accepted.Delivery != work.Detail {
		t.Fatalf("accept late delivery = %+v", accepted)
	}
	_ = owner
}

func TestManualCardWithoutWorkIDPreStartReassignAndBindStart(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	owner := "role:" + role.ID.String()

	// Manually created card starts with owner "self", then is reassigned before Bot dispatches it.
	card, err := store.Create(Draft{Node: node, Project: project, Title: "Manual backlog task", Description: "Brief", Owner: "self"})
	if err != nil || card.WorkID != (protocol.RequestID{}) {
		t.Fatalf("created = %+v, %v", card, err)
	}
	card, err = store.Reassign(card.ID, card.Revision, owner)
	if err != nil {
		t.Fatal(err)
	}
	workID, err := store.CheckProjectTaskCardStart(context.Background(), node, project, card.ID, card.Revision, nil)
	if err != nil || workID != (protocol.RequestID{}) {
		t.Fatalf("check card start = %v, %v", workID, err)
	}
	// Foreign task ID on a WorkID-less card is rejected.
	foreign := protocol.RequestID{99}
	if _, err := store.CheckProjectTaskCardStart(context.Background(), node, project, card.ID, card.Revision, &foreign); err == nil {
		t.Fatal("foreign task ID on WorkID-less card was allowed")
	}
	// Stale revision is rejected at check time.
	if _, err := store.CheckProjectTaskCardStart(context.Background(), node, project, card.ID, card.Revision+1, nil); err == nil {
		t.Fatal("stale revision was allowed to start")
	}

	// Bind committed Node execution onto the same card without duplicating it.
	assignedWorkID := protocol.RequestID{9}
	session := protocol.SessionID{10}
	turn := protocol.TurnID{11}
	work := protocol.ProjectTaskWork{
		ID: assignedWorkID, Project: project, Worktree: protocol.WorktreeID{12}, Role: &role,
		Session: &session, Turn: &turn, Title: card.Title, Message: card.Description,
		State: protocol.ProjectTaskWorkQueued, Revision: 1, CreatedAt: 100, UpdatedAt: 100,
	}
	if bound, err := store.BindProjectTaskCardStart(context.Background(), node, project, card.ID, card.Revision, work); err != nil || !bound {
		t.Fatalf("bind = %v, %v", bound, err)
	}
	// Idempotent replay succeeds cleanly.
	if bound, err := store.BindProjectTaskCardStart(context.Background(), node, project, card.ID, card.Revision, work); err != nil || bound {
		t.Fatalf("idempotent bind = %v, %v", bound, err)
	}
	// Subsequent needs_input and submitted reports MUST apply (NOT fenced by pre-start Reassign!).
	work.Revision = 2
	work.State = protocol.ProjectTaskWorkNeedsInput
	work.Detail = "Need DB URL confirmation"
	work.UpdatedAt = 200
	_, afterNeed, effNeed, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !effNeed.AppliedNeedsInput || afterNeed.Status != InProgress || afterNeed.NeedsInput != work.Detail {
		t.Fatalf("pre-start reassign fenced needs_input: item=%+v effect=%+v err=%v", afterNeed, effNeed, err)
	}
	work.Revision = 3
	work.State = protocol.ProjectTaskWorkSubmitted
	work.Detail = "Delivered cleanly"
	work.UpdatedAt = 300
	_, afterSub, effSub, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || !effSub.AppliedDelivery || afterSub.Status != InReview || afterSub.Delivery != work.Detail {
		t.Fatalf("pre-start reassign fenced submitted delivery: item=%+v effect=%+v err=%v", afterSub, effSub, err)
	}
	items, err := store.List()
	if err != nil || len(items) != 1 || items[0].WorkID != assignedWorkID || items[0].Assignment != session || items[0].WorkExecutor != owner {
		t.Fatalf("bound card state = %+v, %v", items, err)
	}
}

func TestReadOwnerTaskSummaryMultiExternalRefsAndPerSinkDedup(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	pAllowed := protocol.ProjectID{2}
	pHidden := protocol.ProjectID{3}
	owner := "role:05000000-0000-0000-0000-000000000000"

	feishuRef := protocol.ExternalRef{Provider: "feishu", Kind: "chat", ID: "oc_1", Key: "om_1"}
	c1, err := store.Create(Draft{Node: node, Project: pAllowed, Title: "Allowed task", Owner: owner, ExternalRefs: []protocol.ExternalRef{feishuRef}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Draft{Node: node, Project: pHidden, Title: "Hidden task", Owner: owner}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Draft{Node: node, Title: "Projectless task", Owner: owner}); err != nil {
		t.Fatal(err)
	}

	// Attaching a GitHub issue retains the Feishu ref too (multi-ref support).
	ghRef := protocol.ExternalRef{Provider: "github", Kind: "issue", ID: "88", Key: "#88", URL: "https://github.com/sailry/sailry/issues/88"}
	attached, err := store.AttachExternalRef(c1.ID, c1.Revision, ghRef)
	if err != nil || attached.ExternalRefs.Len() != 2 || attached.ExternalRefs.At(0) != feishuRef || attached.ExternalRefs.At(1) != ghRef {
		t.Fatalf("attach external ref = %+v, %v", attached.ExternalRefs.Slice(), err)
	}

	// Local caller includes projectless tasks; non-local caller excludes projectless tasks.
	summaries, total, err := store.ReadOwnerTaskSummary(node, owner, map[protocol.ProjectID]string{pAllowed: "Beacon"}, true, 10)
	if err != nil || total != 2 || len(summaries) != 2 {
		t.Fatalf("local owner summaries = %+v total=%d err=%v", summaries, total, err)
	}
	remoteSummaries, remoteTotal, err := store.ReadOwnerTaskSummary(node, owner, map[protocol.ProjectID]string{pAllowed: "Beacon"}, false, 10)
	if err != nil || remoteTotal != 1 || len(remoteSummaries) != 1 || remoteSummaries[0].Project != pAllowed {
		t.Fatalf("remote owner summaries leaked projectless/hidden card = %+v total=%d err=%v", remoteSummaries, remoteTotal, err)
	}

	// Per-sink deduplication: transient error on sink2 must NOT suppress retry,
	// while sink1 (already succeeded) must NOT receive a duplicate.
	var delivered1, delivered2 []protocol.TaskFeedbackEvent
	failOnce := true
	sink1 := feedbackSinkFunc(func(_ context.Context, ev protocol.TaskFeedbackEvent) error {
		delivered1 = append(delivered1, ev)
		return nil
	})
	sink2 := feedbackSinkFunc(func(_ context.Context, ev protocol.TaskFeedbackEvent) error {
		if failOnce {
			failOnce = false
			return errors.New("transient feishu timeout")
		}
		delivered2 = append(delivered2, ev)
		return nil
	})
	dispatcher := NewFeedbackDispatcher(sink1, sink2)
	ev := BuildFeedbackEvent(attached, protocol.TaskFeedbackAssigned, "Assigned", "", 1000)
	if err := dispatcher.Emit(context.Background(), ev); err == nil {
		t.Fatal("expected first Emit to report sink2 failure")
	}
	if err := dispatcher.Emit(context.Background(), ev); err != nil {
		t.Fatalf("retry Emit failed: %v", err)
	}
	if len(delivered1) != 1 || len(delivered2) != 1 || len(delivered1[0].ExternalRefs) != 2 {
		t.Fatalf("per-sink dedup mismatch: s1=%d s2=%d refs=%+v", len(delivered1), len(delivered2), delivered1[0].ExternalRefs)
	}

	// Large (>8 KiB) report details and long multiline titles are normalized and truncated
	// so BuildFeedbackEvent always satisfies TaskFeedbackEvent.Validate().
	hugeItem := attached
	hugeItem.Title = strings.Repeat("多行标题\n", 100)
	hugeEv := BuildFeedbackEvent(hugeItem, protocol.TaskFeedbackDelivered, "Ready for review", strings.Repeat("d", 10*1024), 2000)
	if err := hugeEv.Validate(); err != nil {
		t.Fatalf("large/multiline feedback event failed validation: %v", err)
	}
	if len(hugeEv.Title) > 512 || len(hugeEv.Detail) > 8192 {
		t.Fatalf("bounds exceeded: title=%d detail=%d", len(hugeEv.Title), len(hugeEv.Detail))
	}
}

func TestPendingStartManualMoveFencesSubsequentReports(t *testing.T) {
	store := NewStore(t.TempDir())
	node := protocol.NodeID{1}
	project := protocol.ProjectID{2}
	session := protocol.SessionID{4}
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	owner := "role:" + role.ID.String()
	workID := protocol.RequestID{6}
	turn := protocol.TurnID{7}
	worktree := protocol.WorktreeID{8}

	draft := Draft{Node: node, Project: project, Title: "Pending start fence", Owner: owner}
	item, err := store.Create(draft)
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.NewRequest(node, protocol.Command{Kind: "start_project_task", Data: &protocol.StartProjectTaskInput{
		Task: &workID, Project: project, Role: &role, Title: item.Title, Message: item.Title,
	}})
	item, err = store.BeginStart(item.ID, item.Revision, draft, workID, req)
	if err != nil {
		t.Fatal(err)
	}
	// Move card back to Todo while start is pending.
	item, err = store.Move(item.ID, item.Revision, InProgress)
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Move(item.ID, item.Revision, Todo)
	if err != nil {
		t.Fatal(err)
	}
	// Rev 1 binds Assignment while fenced.
	work := protocol.ProjectTaskWork{
		ID: workID, Project: project, Worktree: worktree, Role: &role,
		Session: &session, Turn: &turn, Title: item.Title, Message: item.Title,
		State: protocol.ProjectTaskWorkInProgress, Revision: 1, CreatedAt: 100, UpdatedAt: 120,
	}
	_, rev1, _, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || rev1.Status != Todo {
		t.Fatalf("rev 1 broke pending-start fence: item=%+v err=%v", rev1, err)
	}
	// Rev 2 (Submitted) must STILL stay fenced by the pending-start manual move!
	work.Revision = 2
	work.State = protocol.ProjectTaskWorkSubmitted
	work.Detail = "Should stay fenced"
	work.UpdatedAt = 200
	_, rev2, eff2, err := store.ImportNodeWorkDetailed(node, work)
	if err != nil || rev2.Status != Todo || eff2.AppliedDelivery {
		t.Fatalf("rev 2 bypassed pending-start fence: item=%+v eff=%+v err=%v", rev2, eff2, err)
	}
}

type feedbackSinkFunc func(context.Context, protocol.TaskFeedbackEvent) error

func (f feedbackSinkFunc) EmitTaskFeedback(ctx context.Context, ev protocol.TaskFeedbackEvent) error {
	return f(ctx, ev)
}
