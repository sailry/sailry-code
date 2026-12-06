package tasksnode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestOwnerLifecycleEventsAndSourceGroupIMSync(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{0x71}
	proj := protocol.ProjectID{0x72}
	leadID := protocol.RoleID{0x73}
	devID := protocol.RoleID{0x74}
	groupID := protocol.TeamID{0x75}
	groupSess := protocol.SessionID{0x76}
	execSess := protocol.SessionID{0x77}
	turnID := protocol.TurnID{0x78}
	now := time.Date(2026, 12, 1, 13, 30, 0, 0, time.UTC)

	lead := protocol.RoleProfile{ID: leadID, Name: "Group Lead", Revision: 1}
	dev := protocol.RoleProfile{ID: devID, Name: "Fullstack Dev", Revision: 1}
	host := &fakeCommandCenterHost{
		nodeID:   nodeID,
		now:      now,
		projects: map[protocol.ProjectID]string{proj: "Platform"},
		roles:    []protocol.RoleProfile{lead, dev},
		teams:    []protocol.TeamProfile{{ID: groupID, Revision: 1, Name: "Dev Squad", Lead: &leadID, Members: []protocol.RoleID{leadID, devID}}},
		directorySessions: map[string]protocol.SessionID{
			groupID.String(): groupSess,
		},
		storedSessions: map[protocol.SessionID]protocol.Session{
			groupSess: {
				ID: groupSess,
				Association: &protocol.ConversationAssociation{
					Namespace: "sailry-code",
					Kind:      assistant.SquadDeskAssociation,
					ID:        groupID.String(),
				},
			},
			execSess: {ID: execSess, Project: &proj},
		},
	}

	svc := &BoardService{store: store, host: host}

	// Bind an external IM channel to the Group (team:<groupID>), NOT the specialist Bot.
	src, err := store.SaveProjectSource(assistant.ProjectSource{
		Project:            proj,
		Kind:               assistant.SourceKindChannel,
		Driver:             "weixin",
		Target:             "owner-wx",
		TargetRecipient:    "team:" + groupID.String(),
		Enabled:            true,
		AllowOwnerCommands: true,
		OwnerExternalID:    "owner-wx",
		Config:             map[string]string{"bot_token": "tok_fixture", "bot_id": "bot@im.bot"},
	}, 0)
	if err != nil {
		t.Fatalf("SaveProjectSource: %v", err)
	}
	if _, err := store.IngestSourceReport(nodeID, src, assistant.SourceReport{
		Role:       assistant.ExternalMemberOwner,
		SourceID:   src.ID,
		EventID:    "evt-init",
		ExternalID: "msg-init",
		Target:     "owner-wx",
		Title:      "init",
		Body:       "hello",
	}, true, now.UnixMilli()); err != nil {
		t.Fatalf("IngestSourceReport: %v", err)
	}
	if err := store.RecordSourceTurn(src, "evt-init", protocol.TurnID{1}, groupSess); err != nil {
		t.Fatalf("RecordSourceTurn: %v", err)
	}

	// Lead dispatches a task to specialist devID while Lead stays Owner.
	devRef := protocol.RoleReference{ID: devID, Revision: 1}
	work := protocol.ProjectTaskWork{
		ID:          protocol.NewRequestID(),
		Project:     proj,
		Role:        &devRef,
		Source:      &groupSess,
		SourceGroup: &groupID,
		Session:     &execSess,
		Title:       "Fix model timeout",
		Message:     "Investigate timeout",
		State:       protocol.ProjectTaskWorkInProgress,
		Detail:      "Reproduced timeout in retry loop",
		Revision:    1,
		CreatedAt:   now.UnixMilli(),
		UpdatedAt:   now.UnixMilli(),
	}
	_, item, _, err := store.ImportNodeWorkDetailedWithOwner(nodeID, work, "role:"+leadID.String())
	if err != nil {
		t.Fatalf("ImportNodeWorkDetailedWithOwner: %v", err)
	}
	if item.Owner != "role:"+leadID.String() || item.WorkExecutor != "role:"+devID.String() {
		t.Fatalf("Owner=%q WorkExecutor=%q, want Owner=lead WorkExecutor=dev", item.Owner, item.WorkExecutor)
	}
	speaker, speakerRole := svc.resolveTaskSpeaker(context.Background(), item)
	if speaker != "Group Lead" || speakerRole == nil || *speakerRole != leadID {
		t.Fatalf("resolveTaskSpeaker = (%q, %v), want Group Lead", speaker, speakerRole)
	}

	// 1. Progress update routes to Group external Bot via SourceGroup.
	svc.notifyOwnerIMTaskEvent(context.Background(), item, protocol.TaskFeedbackProgress, "Step 1 done")
	eff, ok, err := store.ClaimSourceEffect(src, "claim-progress")
	if err != nil || !ok || eff == nil || !strings.Contains(eff.Summary, "进展更新") {
		t.Fatalf("progress IM effect = (%+v, %v, %v)", eff, ok, err)
	}
	if _, err := store.AckSourceEffect(src, "claim-progress", eff.ID, "succeeded", "r1"); err != nil {
		t.Fatal(err)
	}

	// 2. Execution session failure escalates to Inbox (InboxBlocked), posts Lead-signed desk alert, and queues IM alert.
	failEv := native.TurnCompletionEvent{
		Session:   execSess,
		Turn:      turnID,
		Status:    "failed",
		ReplyText: "provider returned HTTP 503",
	}
	svc.handleTaskExecutionTurnCompleted(context.Background(), host, failEv)
	// Duplicate call must be ignored cleanly.
	svc.handleTaskExecutionTurnCompleted(context.Background(), host, failEv)

	inboxItems, err := store.ListInbox(proj, false)
	if err != nil {
		t.Fatalf("ListInbox: %v", err)
	}
	foundBlocked := false
	for _, inb := range inboxItems {
		if inb.Kind == assistant.InboxBlocked && inb.Item == item.ID && inb.State == assistant.InboxOpen {
			foundBlocked = true
		}
	}
	if !foundBlocked {
		t.Fatalf("expected open InboxBlocked item after task failure, got %+v", inboxItems)
	}
	if len(host.deliveries) != 1 || host.deliveries[0].SpeakerRole == nil || *host.deliveries[0].SpeakerRole != leadID || !strings.Contains(host.deliveries[0].Text, "Execution failed") {
		t.Fatalf("expected 1 Lead-signed failure alert in group desk, got %+v", host.deliveries)
	}
	eff, ok, err = store.ClaimSourceEffect(src, "claim-fail")
	if err != nil || !ok || eff == nil || !strings.Contains(eff.Summary, "Execution failed") {
		t.Fatalf("failure IM alert = (%+v, %v, %v)", eff, ok, err)
	}
	if _, err := store.AckSourceEffect(src, "claim-fail", eff.ID, "succeeded", "r2"); err != nil {
		t.Fatal(err)
	}

	// 3. Approval pending creates InboxApproval, posts Lead-signed risk-assessed desk notice, and queues IM approval via SourceGroup.
	approvalID := protocol.ApprovalID{0x79}
	appEv := native.ApprovalPendingEvent{
		Session:   execSess,
		Turn:      turnID,
		Approval:  protocol.ConversationApproval{ID: approvalID, Session: execSess, Turn: turnID},
		Tool:      "run_command",
		Arguments: json.RawMessage(`{"command":"go test ./..."}`),
	}
	svc.handleTaskApprovalPending(context.Background(), host, appEv)

	inboxItems, err = store.ListInbox(proj, false)
	if err != nil {
		t.Fatalf("ListInbox after approval: %v", err)
	}
	foundApproval := false
	for _, inb := range inboxItems {
		if inb.Kind == assistant.InboxApproval && inb.Item == item.ID && strings.Contains(inb.Body, "低风险") {
			foundApproval = true
		}
	}
	if !foundApproval {
		t.Fatalf("expected InboxApproval with risk hint, got %+v", inboxItems)
	}
	if len(host.deliveries) != 1 {
		t.Fatalf("approval escalation must NOT post approval alerts to group desk, got %+v", host.deliveries)
	}
	eff, ok, err = store.ClaimSourceEffect(src, "claim-approval")
	if err != nil || !ok || eff == nil || !strings.Contains(eff.Summary, "风险评估") {
		t.Fatalf("approval IM alert = (%+v, %v, %v)", eff, ok, err)
	}

	// 4. After starting a newer group session (archiving the old one), ongoing
	// task reports and alerts must land ONLY in the latest active group session.
	newGroupSess := protocol.SessionID{0x79}
	oldSess := host.storedSessions[groupSess]
	oldSess.Archived = true
	host.storedSessions[groupSess] = oldSess
	host.directorySessions[groupID.String()] = newGroupSess
	host.deliveries = nil
	svc.postSignedTaskDelivery(context.Background(), item, protocol.TaskFeedbackDelivered, "Final verified report")
	svc.postSignedTaskAlert(context.Background(), item, "turn:later:failed", "Transient failure")
	if len(host.deliveries) != 2 {
		t.Fatalf("expected 2 posts to new group session, got %+v", host.deliveries)
	}
	for i, d := range host.deliveries {
		if d.Session != newGroupSess {
			t.Fatalf("post %d routed to %s, want latest active session %s (not archived %s)", i, d.Session, newGroupSess, groupSess)
		}
	}
}
