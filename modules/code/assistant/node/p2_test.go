package assistantnode

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

type publishedWakeRecord struct {
	Topic     string
	Payload   json.RawMessage
	DedupeKey string
}

type p2FakeHost struct {
	fakeCommandCenterHost
	svc            *BoardService
	user           protocol.User
	publishedWakes []publishedWakeRecord
	queueTurnErr   error
}

func (h *p2FakeHost) CurrentUser(_ context.Context) (protocol.User, error) {
	if h.user.ID == (protocol.UserID{}) {
		return protocol.User{ID: protocol.UserID{1}, Local: true}, nil
	}
	return h.user, nil
}

func (h *p2FakeHost) CheckSessionAccess(_ context.Context, _ protocol.SessionID) error {
	return nil
}

func (h *p2FakeHost) authorizedProjects() map[protocol.ProjectID]string {
	return h.projects
}

func (h *p2FakeHost) boardService() *BoardService {
	return h.svc
}

var nextP2EventSeq atomic.Uint64

func testEventID() protocol.EventID {
	n := nextP2EventSeq.Add(1)
	return protocol.EventID{0x77, byte(n >> 8), byte(n)}
}

func (h *p2FakeHost) PublishWake(_ context.Context, topic string, payload json.RawMessage, dedupeKey string) (protocol.EventID, error) {
	h.publishedWakes = append(h.publishedWakes, publishedWakeRecord{
		Topic: topic, Payload: append(json.RawMessage(nil), payload...), DedupeKey: dedupeKey,
	})
	return testEventID(), nil
}

func (h *p2FakeHost) QueueModuleTurn(ctx context.Context, req native.ModuleTurn) (protocol.TurnID, error) {
	if h.queueTurnErr != nil {
		return protocol.TurnID{}, h.queueTurnErr
	}
	return h.fakeCommandCenterHost.QueueModuleTurn(ctx, req)
}

func TestP2HeartbeatScheduleReconcileAndZeroTurnPrecheck(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{2}
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   nodeID,
			now:      now,
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	charter, err := store.SaveCharter(assistant.Charter{
		Project:        proj,
		Lead:           assistant.LeadBot,
		Autonomy:       assistant.AutonomyPropose,
		Heartbeat:      30,
		DailyWakeLimit: 2,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Reconcile creates heartbeat/<project> every schedule; second reconcile is idempotent.
	if err := reconcileCharterSchedules(context.Background(), host, charter); err != nil {
		t.Fatal(err)
	}
	hbKey := heartbeatScheduleKey(proj)
	sched, ok := host.schedules[hbKey]
	if !ok || !sched.Enabled || sched.Topic != wakeTopicHeartbeat || sched.Timing.Kind != "every" {
		t.Fatalf("unexpected heartbeat schedule: %+v", host.schedules)
	}
	rev1 := sched.Revision
	host.now = now.Add(5 * time.Minute)
	if err := reconcileCharterSchedules(context.Background(), host, charter); err != nil {
		t.Fatal(err)
	}
	if host.schedules[hbKey].Revision != rev1 {
		t.Fatalf("idempotent heartbeat reconcile bumped revision: %d -> %d", rev1, host.schedules[hbKey].Revision)
	}

	// 2. Heartbeat on quiet board (even with an existing owned task once HeartbeatCursor has caught up)
	// spends ZERO model turns and ZERO budget (L6).
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Owned fresh task", Owner: "self"}); err != nil {
		t.Fatal(err)
	}
	pos, err := store.RecordPosition()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdvanceCharterHeartbeatCursor(proj, pos, 0); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(briefWakePayload{Project: proj.String()})
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 0 {
		t.Fatalf("quiet heartbeat spent %d turns; want 0", len(host.turns))
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 0 {
		t.Fatalf("quiet heartbeat consumed %d budget; want 0", used)
	}

	// 3. New board record triggers Heartbeat turn with Origin.Label == "Heartbeat" and IdempotencyKey == event.ID.
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Needs triage"}); err != nil {
		t.Fatal(err)
	}
	ev1 := testEventID()
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev1, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != "Heartbeat" || host.turns[0].IdempotencyKey != ev1.String() {
		t.Fatalf("unexpected heartbeat turn: %+v", host.turns)
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 1 {
		t.Fatalf("used budget = %d; want 1", used)
	}

	// 4. Budget cap (2/day): second change succeeds, third change degrades gracefully with 0 extra turns.
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Second change"}); err != nil {
		t.Fatal(err)
	}
	ev2 := testEventID()
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev2, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 2 {
		t.Fatalf("expected 2 turns before cap, got %d", len(host.turns))
	}
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Third change"}); err != nil {
		t.Fatal(err)
	}
	ev3 := testEventID()
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev3, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatalf("over-cap heartbeat returned error: %v", err)
	}
	if len(host.turns) != 2 {
		t.Fatalf("over-cap heartbeat queued extra turn: %d", len(host.turns))
	}

	// 5. Transient failure on an idempotent retry of ev1 must NOT release the already-committed budget slot!
	host.queueTurnErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "transient retry"}
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev1, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err == nil {
		t.Fatal("expected error from failing idempotent retry")
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 2 {
		t.Fatalf("failed idempotent retry corrupted committed budget: used=%d; want 2", used)
	}

	// 6. Failed fresh QueueModuleTurn releases its newly reserved budget slot cleanly.
	host.now = now.AddDate(0, 0, 1) // next UTC day
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err == nil {
		t.Fatal("expected error from failing QueueModuleTurn")
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 0 {
		t.Fatalf("failed turn did not release budget: used=%d", used)
	}
	host.queueTurnErr = nil

	// 7. Repeated heartbeats on an overdue needs_input item publish the blocked H3 notice ONCE (no spam).
	role := protocol.RoleReference{ID: [16]byte{9}, Revision: 1}
	child := protocol.SessionID{99}
	overdueAt := host.now.Add(-45 * time.Minute).UnixMilli()
	if _, _, _, err := store.ImportNodeWorkDetailed(nodeID, protocol.ProjectTaskWork{
		ID: protocol.RequestID{71}, Project: proj, Worktree: protocol.WorktreeID{72}, Role: &role,
		Session: &child, Title: "Overdue blocker", Message: "Fix", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Need secret", Revision: 1, CreatedAt: overdueAt, UpdatedAt: overdueAt,
	}); err != nil {
		t.Fatal(err)
	}
	// Resolve unowned todo so only the overdue needs_input item exists on the board.
	items, _ := store.List()
	for _, it := range items {
		if it.Status == assistant.Todo && it.Owner == "" {
			if _, err := store.Reassign(it.ID, it.Revision, "self"); err != nil {
				t.Fatal(err)
			}
		}
	}
	pubBefore := len(host.published)
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.published) != pubBefore+1 {
		t.Fatalf("expected 1 blocked H3 notice on first overdue heartbeat, got %d", len(host.published)-pubBefore)
	}
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.published) != pubBefore+1 {
		t.Fatalf("repeated overdue heartbeat republished H3 notice! delta=%d", len(host.published)-pubBefore)
	}

	// 8. Disabling heartbeat removes heartbeat/<project> schedule.
	charter.Heartbeat = 0
	if err := reconcileCharterSchedules(context.Background(), host, charter); err != nil {
		t.Fatal(err)
	}
	if _, exists := host.schedules[hbKey]; exists {
		t.Fatalf("disabled heartbeat schedule was not removed")
	}
}

func TestP2NeedsInputRoutingAndLeadEventTriage(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	projPropose := protocol.ProjectID{10}
	projObserve := protocol.ProjectID{11}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID: nodeID,
			now:    now,
			projects: map[protocol.ProjectID]string{
				projPropose: "ProposeProj",
				projObserve: "ObserveProj",
			},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	if _, err := store.SaveCharter(assistant.Charter{Project: projPropose, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyPropose}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveCharter(assistant.Charter{Project: projObserve, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyObserve}, 0); err != nil {
		t.Fatal(err)
	}

	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	child1 := protocol.SessionID{21}
	work1 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{31}, Project: projPropose, Worktree: protocol.WorktreeID{41}, Role: &role,
		Session: &child1, Title: "Fix billing", Message: "Fix", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which currency?", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}

	// 1. Fresh needs_input in propose project publishes lead.event (NO blocked inbox item yet!).
	if !svc.OnProjectTaskWorkReported(context.Background(), work1) {
		t.Fatal("OnProjectTaskWorkReported returned false")
	}
	if len(host.publishedWakes) != 1 || host.publishedWakes[0].Topic != wakeTopicLeadEvent ||
		host.publishedWakes[0].DedupeKey != leadEventDedupeKey(projPropose) {
		t.Fatalf("expected deduped lead.event wake, got %+v", host.publishedWakes)
	}
	if inb, _ := store.ListInbox(projPropose, false); len(inb) != 0 {
		t.Fatalf("fresh propose needs_input must not create blocked inbox item directly: %+v", inb)
	}

	// 2. Handling lead.event within 30m queues a Lead triage turn.
	if err := handleLeadEventWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicLeadEvent, Payload: host.publishedWakes[0].Payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != "Lead triage" {
		t.Fatalf("expected 1 Lead triage turn, got %+v", host.turns)
	}

	// 3. After > 30 minutes, lead.event escalates directly to blocked inbox in Go with ZERO extra turns.
	host.now = now.Add(35 * time.Minute)
	if err := handleLeadEventWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicLeadEvent, Payload: host.publishedWakes[0].Payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 {
		t.Fatalf("overdue needs_input should not queue extra turn, turns=%d", len(host.turns))
	}
	inb, _ := store.ListInbox(projPropose, false)
	if len(inb) != 1 || inb[0].Kind != assistant.InboxBlocked {
		t.Fatalf("expected blocked inbox item after 30m, got %+v", inb)
	}

	// 4. Observe project creates blocked inbox item directly without publishing lead.event.
	child2 := protocol.SessionID{22}
	work2 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{32}, Project: projObserve, Worktree: protocol.WorktreeID{42}, Role: &role,
		Session: &child2, Title: "Observe blocker", Message: "Check", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Need prod key", Revision: 1, CreatedAt: host.now.UnixMilli(), UpdatedAt: host.now.UnixMilli(),
	}
	wakesBefore := len(host.publishedWakes)
	svc.OnProjectTaskWorkReported(context.Background(), work2)
	if len(host.publishedWakes) != wakesBefore {
		t.Fatalf("observe project unexpectedly published lead.event: %+v", host.publishedWakes[wakesBefore:])
	}
	inbObs, _ := store.ListInbox(projObserve, false)
	if len(inbObs) != 1 || inbObs[0].Kind != assistant.InboxBlocked {
		t.Fatalf("expected direct blocked inbox item for observe project, got %+v", inbObs)
	}

	// 5. Delivery keeps automatic review inbox item AND publishes lead.event; if accepted before OnWake -> 0 turns.
	work1Delivered := work1
	work1Delivered.State = protocol.ProjectTaskWorkSubmitted
	work1Delivered.Detail = "Billing fixed and tested."
	work1Delivered.Revision = 2
	work1Delivered.UpdatedAt = host.now.UnixMilli()
	svc.OnProjectTaskWorkReported(context.Background(), work1Delivered)
	if len(host.publishedWakes) != wakesBefore+1 {
		t.Fatalf("expected lead.event published on delivery, wakes=%+v", host.publishedWakes)
	}
	// Accept task before OnWake runs -> OnWake sees delivery already handled -> 0 turns!
	items, _ := store.List()
	var item1 assistant.Item
	for _, it := range items {
		if it.WorkID == work1.ID {
			item1 = it
		}
	}
	if _, err := store.Accept(item1.ID, item1.Revision, "Looks good"); err != nil {
		t.Fatal(err)
	}
	turnsBefore := len(host.turns)
	if err := handleLeadEventWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicLeadEvent, Payload: host.publishedWakes[len(host.publishedWakes)-1].Payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != turnsBefore {
		t.Fatalf("already-accepted delivery unexpectedly queued turn: %+v", host.turns[turnsBefore:])
	}
}

func TestP2OwnerDigestWakePrecheckAndSchedule(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{5}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)

	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   nodeID,
			now:      now,
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	// Unconfigured (zero-revision, Enabled=false) Owner Digest fails closed with 0 turns even with a report!
	if _, err := store.SaveCharter(assistant.Charter{Project: proj, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.PostReport(assistant.Report{
		Project: proj, Kind: assistant.ReportKindUpdate, Health: assistant.HealthOnTrack, Summary: "Pre-enable report",
	}, false); err != nil {
		t.Fatal(err)
	}
	if err := handleOwnerDigestWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicDigest, Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 0 {
		t.Fatalf("unconfigured owner digest spent %d turns; want 0", len(host.turns))
	}

	if _, err := store.SaveOwnerDigestConfig(assistant.OwnerDigestConfig{
		Enabled: true, Hour: 9, Minute: 0, Timezone: "UTC",
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := reconcileOwnerDigestSchedule(context.Background(), host, store); err != nil {
		t.Fatal(err)
	}
	if sched, ok := host.schedules[digestScheduleKey]; !ok || !sched.Enabled || sched.Topic != wakeTopicDigest {
		t.Fatalf("unexpected digest schedule: %+v", host.schedules)
	}

	// Enabled with new report => queues Owner digest turn into main Bot session and advances cursor.
	evID := testEventID()
	if err := handleOwnerDigestWake(context.Background(), host, native.WakeEvent{
		ID: evID, Topic: wakeTopicDigest, Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 || host.turns[0].Origin.Label != "Owner digest" ||
		host.turns[0].IdempotencyKey != evID.String() || !strings.Contains(host.turns[0].Message.Text, "list_project_reports") {
		t.Fatalf("unexpected owner digest turn: %+v", host.turns)
	}

	// Second wake with no new reports or inbox items => 0 additional turns!
	if err := handleOwnerDigestWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicDigest, Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 1 {
		t.Fatalf("second no-change digest spent an extra turn: %d", len(host.turns))
	}
}

func TestP2ProposeMeetingMinutesToolAndEndMeetingGating(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	nodeID := protocol.NodeID{1}
	proj := protocol.ProjectID{7}
	groupSess := protocol.SessionID{9}
	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:   nodeID,
			now:      time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC),
			projects: map[protocol.ProjectID]string{proj: "Alpha"},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	catalog, err := loadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var spec native.ToolSpec
	for _, s := range catalog.Tools {
		if s.Name == "propose_meeting_minutes" {
			spec = s
			break
		}
	}
	if spec.Name == "" {
		t.Fatal("propose_meeting_minutes missing from tools.json")
	}

	// Non-group chat (team DM) must be rejected.
	dmInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID:          protocol.SessionID{88},
			Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "team:00000000-0000-4000-8000-000000000001"},
		},
	}
	if isGroupChatAssociation(dmInv.Session.Association) {
		t.Fatal("team DM misclassified as group chat")
	}

	// The built-in Bot chat is a continuous office, not a meeting.
	botInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID:          protocol.SessionID{89},
			Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "group_chat", ID: "sailry"},
		},
	}
	botTool, err := buildProposeMeetingMinutesTool(spec, host, svc, botInv)
	if err != nil {
		t.Fatal(err)
	}
	if res := botTool.Execute(context.Background(), native.ToolRequest{ID: "m0", Name: "propose_meeting_minutes",
		Arguments: json.RawMessage(`{"title":"x","summary":"y"}`)}); res.Failure == nil || res.Failure.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("minutes in the built-in Bot chat = %+v, want permission denied", res.Failure)
	}

	groupInv := &native.AgentInvocation{
		Session: protocol.Session{
			ID: groupSess,
			Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: "named_group_chat",
				ID: "group:00112233445566778899aabbccddeeff", Members: &protocol.GroupChatMembers{}},
		},
	}
	tool, err := buildProposeMeetingMinutesTool(spec, host, svc, groupInv)
	if err != nil {
		t.Fatal(err)
	}
	if !tool.ReadOnly || tool.Binding == nil || !tool.Binding.DiscussionAllowed {
		t.Fatalf("propose_meeting_minutes must be ReadOnly + DiscussionAllowed: %+v", tool.Binding)
	}
	res := tool.Execute(context.Background(), native.ToolRequest{
		ID:   "m1",
		Name: "propose_meeting_minutes",
		Arguments: json.RawMessage(`{
			"title":"Architecture sync",
			"summary":"Agreed on v3 schema.",
			"decisions":["Keep v1/v2 migration lossless"],
			"todos":[{"title":"Add migration tests","project":"` + proj.String() + `","owner":"self"}]
		}`),
	})
	if res.Failure != nil {
		t.Fatalf("propose_meeting_minutes failed: %+v", res.Failure)
	}
	// Board MUST still have 0 items until owner confirms!
	if items, _ := store.List(); len(items) != 0 {
		t.Fatalf("propose_meeting_minutes auto-created board items: %+v", items)
	}
	if mins, _ := store.ListMeetingMinutes(groupSess, false); len(mins) != 1 || len(mins[0].Todos) != 1 {
		t.Fatalf("expected 1 pending meeting minutes entry, got %+v", mins)
	}

	// Verify End meeting turn detection.
	endInv := *groupInv
	endInv.Run.TurnOrigin = &protocol.TurnOrigin{Module: "assistant", Label: endMeetingOriginLabel}
	if !isEndMeetingTurn(&endInv) {
		t.Fatal("isEndMeetingTurn returned false for End meeting turn")
	}
}
