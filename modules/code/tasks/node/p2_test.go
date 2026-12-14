package tasksnode

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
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

type pauseDuringInspectionHost struct {
	*p2FakeHost
	pause func()
}

func (h *pauseDuringInspectionHost) StartModuleSession(ctx context.Context, req native.ModuleSessionStart) (protocol.SessionID, error) {
	id, err := h.p2FakeHost.StartModuleSession(ctx, req)
	if h.pause != nil {
		h.pause()
		h.pause = nil
	}
	return id, err
}

func TestPauseBeforeInspectionAdmissionKeepsDigestAndUsage(t *testing.T) {
	for _, topic := range []string{wakeTopicHeartbeat, wakeTopicBrief} {
		t.Run(topic, func(t *testing.T) {
			store := assistant.NewStore(t.TempDir())
			project := protocol.ProjectID{2}
			base := &p2FakeHost{fakeCommandCenterHost: fakeCommandCenterHost{
				nodeID: protocol.NodeID{1}, now: time.Now(), projects: map[protocol.ProjectID]string{project: "Demo"},
			}}
			charter, err := store.SaveCharter(assistant.Charter{
				Project: project, Lead: assistant.LeadBot, Autonomy: assistant.AutonomyPropose, Heartbeat: 30, DailyWakeLimit: 2,
			}, 0)
			if err != nil {
				t.Fatal(err)
			}
			host := &pauseDuringInspectionHost{p2FakeHost: base, pause: func() {
				charter.InspectionPaused = true
				if _, err := store.SaveCharter(charter, charter.Revision); err != nil {
					t.Fatal(err)
				}
			}}
			host.svc = &BoardService{host: host, store: store}
			if _, err := store.Create(assistant.Draft{Node: host.nodeID, Project: project, Title: "Needs triage"}); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(briefWakePayload{Project: project.String()})
			event := native.WakeEvent{ID: testEventID(), Topic: topic, Payload: raw}
			handle := handleHeartbeatWake
			if topic == wakeTopicBrief {
				handle = handleBriefWake
			}
			if err := handle(t.Context(), host, event); err != nil {
				t.Fatal(err)
			}
			current, _, err := store.ReadCharter(project)
			if err != nil || !current.InspectionPaused || len(host.turns) != 0 || current.HeartbeatCursor != 0 || current.Cursor != 0 {
				t.Fatalf("paused inspection: %v turns=%d cursors=%d/%d", err, len(host.turns), current.HeartbeatCursor, current.Cursor)
			}
			if used, _, err := store.ProjectWakeUsageToday(project, host.Now()); err != nil || used != 0 {
				t.Fatalf("paused inspection recorded usage: %d %v", used, err)
			}
			if _, found, err := store.LookupPendingBriefWake(project, eventIDKey(event.ID), protocol.TurnID{}); err != nil || found {
				t.Fatalf("pending brief after pause: %v %v", found, err)
			}
			current.InspectionPaused = false
			if _, err := store.SaveCharter(current, current.Revision); err != nil {
				t.Fatal(err)
			}
			event.ID = testEventID()
			if err := handle(t.Context(), host, event); err != nil || len(host.turns) != 1 {
				t.Fatalf("resume inspection: %v turns=%d", err, len(host.turns))
			}
		})
	}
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
	// spends zero model turns and records no usage.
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
		t.Fatalf("quiet heartbeat recorded %d turns; want 0", used)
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
		t.Fatalf("usage = %d; want 1", used)
	}

	// 4. A saved legacy limit of two must not block the third heartbeat.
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
		t.Fatalf("expected 2 turns, got %d", len(host.turns))
	}
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Third change"}); err != nil {
		t.Fatal(err)
	}
	ev3 := testEventID()
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev3, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err != nil {
		t.Fatal(err)
	}
	if len(host.turns) != 3 || host.turns[2].IdempotencyKey != ev3.String() {
		t.Fatalf("third heartbeat not queued: %+v", host.turns)
	}

	// 5. Failure on an idempotent retry must not roll back committed usage.
	if _, err := store.Create(assistant.Draft{Node: nodeID, Project: proj, Title: "Pending change"}); err != nil {
		t.Fatal(err)
	}
	host.queueTurnErr = &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "transient retry"}
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: ev1, Topic: wakeTopicHeartbeat, Payload: payload,
	}); err == nil {
		t.Fatal("expected error from failing idempotent retry")
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 3 {
		t.Fatalf("failed idempotent retry corrupted usage: used=%d; want 3", used)
	}

	// 6. Failed fresh QueueModuleTurn rolls back its newly recorded usage.
	host.now = now.AddDate(0, 0, 1) // next UTC day
	if err := handleHeartbeatWake(context.Background(), host, native.WakeEvent{
		ID: testEventID(), Topic: wakeTopicHeartbeat, Payload: payload,
	}); err == nil {
		t.Fatal("expected error from failing QueueModuleTurn")
	}
	if used, _, _ := store.ProjectWakeUsageToday(proj, host.Now()); used != 0 {
		t.Fatalf("failed turn did not roll back usage: used=%d", used)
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
	role := protocol.RoleReference{ID: [16]byte{5}, Revision: 1}
	child1 := protocol.SessionID{21}
	work1 := protocol.ProjectTaskWork{
		ID: protocol.RequestID{31}, Project: projPropose, Worktree: protocol.WorktreeID{41}, Role: &role,
		Session: &child1, Title: "Fix billing", Message: "Fix", State: protocol.ProjectTaskWorkNeedsInput,
		Detail: "Which currency?", Revision: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
	}

	// 1. Fresh needs_input in propose project publishes lead.event (NO blocked inbox item yet!).
	if err := store.ImportNodeWork(nodeID, []protocol.ProjectTaskWork{work1}); err != nil {
		t.Fatal(err)
	}
	if !svc.OnProjectTaskWorkReported(context.Background(), work1) {
		t.Fatal("OnProjectTaskWorkReported returned false")
	}
	svc.OnProjectTaskWorkReported(context.Background(), work1)
	card, found, err := store.ItemByAssignment(child1)
	if _, scheduled := host.schedules[needsInputScheduleKey(card.ID, work1.Revision)]; !scheduled || !found || err != nil {
		t.Fatalf("recovered question has no escalation timer: card %d, scheduled %v, error %v", card.ID, scheduled, err)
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

	// A project without a charter never starts a project wake.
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

func TestRetiredDailyReportScheduleAndSailryPointer(t *testing.T) {
	store := assistant.NewStore(t.TempDir())
	host := &p2FakeHost{
		fakeCommandCenterHost: fakeCommandCenterHost{
			nodeID:    protocol.NodeID{1},
			now:       time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC),
			schedules: map[string]native.WakeSchedule{retiredDigestScheduleKey: {Key: retiredDigestScheduleKey, Revision: 1, Enabled: true, Topic: "digest"}},
		},
	}
	svc := &BoardService{host: host, store: store}
	host.svc = svc

	if err := reconcileAllAssistantSchedules(context.Background(), host, store); err != nil {
		t.Fatal(err)
	}
	if _, ok := host.schedules[retiredDigestScheduleKey]; ok {
		t.Fatalf("the retired daily report schedule survived: %+v", host.schedules)
	}

	retired, active := protocol.SessionID{70}, protocol.SessionID{71}
	old := protocol.Session{ID: retired, Association: &protocol.ConversationAssociation{Namespace: "sailry-code", Kind: BotAssociationKind, ID: "bot:legacy"}}
	current := protocol.Session{ID: active, Association: buildSailrySessionStart().Association}
	current.Roles.Execution = protocol.ConversationExecutionModel
	host.storedSessions = map[protocol.SessionID]protocol.Session{retired: old, active: current}
	if _, err := store.BindSailryChat(protocol.SessionID{}, retired); err != nil {
		t.Fatal(err)
	}
	input := protocol.DefaultConversationInput()
	input.Text = "Ship the release notes"
	session, _, err := queueSailryInput(context.Background(), host, svc, input, native.TurnOrigin{Label: "Feishu"}, "feishu-1")
	if err != nil || session != active || len(host.sessions) != 0 || len(host.turns) != 1 || host.turns[0].Session != active {
		t.Fatalf("a stale Sailry pointer was not moved to the active discussion: %v %v %+v", session, err, host.turns)
	}
	if chat, err := store.ReadSailryChat(); err != nil || chat.Session != active {
		t.Fatalf("Sailry pointer = %+v (%v); want %v", chat, err, active)
	}
}
