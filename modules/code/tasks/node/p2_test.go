package tasksnode

import (
	"context"
	"encoding/json"
	"errors"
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
	publishErr     error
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
	if h.publishErr != nil {
		return protocol.EventID{}, h.publishErr
	}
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

func TestRemovedInspectionCannotRunOrDisplaceProjectReports(t *testing.T) {
	ctx := t.Context()
	project := protocol.ProjectID{1}
	store := assistant.NewStore(t.TempDir())
	host := &p2FakeHost{svc: &BoardService{store: store}}
	host.projects = map[protocol.ProjectID]string{project: "Shop"}
	host.schedules = map[string]native.WakeSchedule{}
	if _, err := store.SaveCharter(assistant.Charter{Project: project, Lead: assistant.LeadBot}, 0); err != nil {
		t.Fatal(err)
	}
	for _, topic := range []string{"brief", "heartbeat", "lead.report"} {
		key := map[string]string{"brief": "brief/", "heartbeat": "heartbeat/", "lead.report": "lead-report/"}[topic] + project.String()
		host.schedules[key] = native.WakeSchedule{Key: key, Revision: 1, Enabled: true, Topic: topic}
		payload, _ := json.Marshal(map[string]string{"project": project.String(), "lead": assistant.LeadBot})
		if err := (module{}).OnWake(ctx, host, native.WakeEvent{ID: testEventID(), Topic: topic, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	key := projectReportPrefix + "kept"
	host.schedules[key] = native.WakeSchedule{Key: key, Revision: 4, Enabled: true, Topic: projectReportTopic}
	for range 2 {
		if err := reconcileAllAssistantSchedules(ctx, host, store); err != nil {
			t.Fatal(err)
		}
	}
	if len(host.schedules) != 1 || host.schedules[key].Revision != 4 || len(host.turns) != 0 {
		t.Fatalf("schedules=%v turns=%v", host.schedules, host.turns)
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

func TestQuestionReachesInboxWithoutLeadOrScheduler(t *testing.T) {
	for _, failure := range []string{"timer", "publish", "checks only"} {
		t.Run(failure, func(t *testing.T) {
			store := assistant.NewStore(t.TempDir())
			pid := protocol.ProjectID{8}
			h := &p2FakeHost{}
			h.nodeID = protocol.NodeID{1}
			h.projects = map[protocol.ProjectID]string{pid: "Shop"}
			h.now = time.Now()
			svc := &BoardService{host: h, store: store}
			h.svc = svc
			if failure == "checks only" {
				if _, err := store.SaveDeliveryChecks(pid, "go test ./...", 0); err != nil {
					t.Fatal(err)
				}
				if direct, err := svc.directProjectTasks(pid); err != nil || !direct {
					t.Fatalf("delivery checks changed dispatch: %v %v", direct, err)
				}
			} else {
				if _, err := store.SaveCharter(assistant.Charter{Project: pid, Lead: assistant.LeadBot}, 0); err != nil {
					t.Fatal(err)
				}
				if failure == "timer" {
					h.setScheduleErr = errors.New("timer unavailable")
				} else {
					h.publishErr = errors.New("event unavailable")
				}
			}
			child := protocol.SessionID{20}
			w := protocol.ProjectTaskWork{ID: protocol.RequestID{1}, Project: pid, Worktree: protocol.WorktreeID{3}, Role: &protocol.RoleReference{ID: protocol.RoleID{5}, Revision: 1}, Session: &child, Title: "Billing", Message: "Check", State: protocol.ProjectTaskWorkNeedsInput, Detail: "Which currency?", Revision: 1, CreatedAt: h.now.UnixMilli(), UpdatedAt: h.now.UnixMilli()}
			for range 2 {
				svc.OnProjectTaskWorkReported(t.Context(), w)
			}
			inbox, err := store.ListInbox(pid, false)
			if err != nil || len(inbox) != 1 || inbox[0].Kind != assistant.InboxBlocked || len(h.schedules) != 0 || len(h.publishedWakes) != 0 {
				t.Fatalf("inbox=%v timers=%v events=%v err=%v", inbox, h.schedules, h.publishedWakes, err)
			}
		})
	}
}
