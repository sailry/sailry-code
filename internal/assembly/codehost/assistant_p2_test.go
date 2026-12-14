package codehost_test

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistantnode "github.com/sailry/sailry-code/modules/code/tasks/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type toolCapturingScriptModel struct {
	*countingScriptModel
	mu         sync.Mutex
	offeredSet [][]string
}

func (m *toolCapturingScriptModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	names := make([]string, 0, len(call.Tools))
	for _, tool := range call.Tools {
		names = append(names, tool.GetName())
	}
	slices.Sort(names)
	m.mu.Lock()
	m.offeredSet = append(m.offeredSet, names)
	m.mu.Unlock()
	return m.countingScriptModel.Stream(ctx, call)
}

func (m *toolCapturingScriptModel) LastOfferedTools() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.offeredSet) == 0 {
		return nil
	}
	return slices.Clone(m.offeredSet[len(m.offeredSet)-1])
}

func TestAssistantP2HeartbeatBudgetAndLeadEvent(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	// Saturday 2026-11-28 09:00 UTC.
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))

	script := nodetest.NewScript()
	model := &toolCapturingScriptModel{
		countingScriptModel: &countingScriptModel{Script: script},
	}
	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionFull)
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// 1. Save Charter with Heartbeat=30m and DailyWakeLimit=2.
	charter, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project":           alpha.ID,
		"expected_revision": 0,
		"lead":              assistant.LeadBot,
		"goal":              "Keep Alpha reliable",
		"autonomy":          assistant.AutonomyPropose,
		"heartbeat":         30,
		"daily_wake_limit":  2,
	})
	if fault != nil || charter.Heartbeat != 30 || charter.DailyWakeLimit != 2 {
		t.Fatalf("charter_save failed: charter=%+v fault=%+v", charter, fault)
	}
	hbSchedules, err := spy.Host().ListWakeSchedules(t.Context(), "heartbeat/")
	if err != nil || len(hbSchedules) != 1 || hbSchedules[0].Key != "heartbeat/"+alpha.ID.String() || !hbSchedules[0].Enabled {
		t.Fatalf("expected 1 enabled heartbeat schedule, got %+v (%v)", hbSchedules, err)
	}

	// 2. Advance 31 minutes on a QUIET board (already-seen owned fresh todo, HeartbeatCursor caught up) -> ZERO model turns!
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Owned fresh task", "project": alpha.ID, "owner": "self",
	}); fault != nil {
		t.Fatalf("card_create owned failed: %+v", fault)
	}
	store := assistant.NewStore(profile)
	if pos, err := store.RecordPosition(); err != nil {
		t.Fatal(err)
	} else if _, err := store.AdvanceCharterHeartbeatCursor(alpha.ID, pos, 0); err != nil {
		t.Fatal(err)
	}
	eventsBefore := len(spy.Events())
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	waitP1b(t, 8*time.Second, "quiet heartbeat wake delivery", func() bool {
		return len(spy.Events()) > eventsBefore
	})
	time.Sleep(150 * time.Millisecond)
	if model.CallCount() != 0 {
		t.Fatalf("quiet heartbeat unexpectedly invoked model %d times", model.CallCount())
	}

	// 3. Add an UNOWNED todo -> next heartbeat fires -> queues "Heartbeat" turn (budget 1/2)!
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Unowned incident follow-up", "project": alpha.ID,
	}); fault != nil {
		t.Fatalf("card_create unowned failed: %+v", fault)
	}
	script.Reset(
		nodetest.Step{
			ID:   "hb-report",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "update", "health": "on_track", "summary": "Triaged unowned todo #2",
				"items": []uint64{2},
			}),
		},
		nodetest.Step{},
	)
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()

	waitP1b(t, 12*time.Second, "heartbeat report posted", func() bool {
		reps, err := store.ListReports(alpha.ID, 5)
		return err == nil && len(reps) >= 1 && reps[0].Summary == "Triaged unowned todo #2"
	})
	updatedCharter, ok, err := store.ReadCharter(alpha.ID)
	if err != nil || !ok || updatedCharter.Session == (protocol.SessionID{}) {
		t.Fatalf("lead session not bound after heartbeat: %+v ok=%v err=%v", updatedCharter, ok, err)
	}
	waitP1b(t, 10*time.Second, "heartbeat turn completion", func() bool {
		hist := readP1bConversation(t, owner, updatedCharter.Session)
		return len(hist.Page.Runs) == 1 && hist.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	hist := readP1bConversation(t, owner, updatedCharter.Session)
	if hist.Page.Runs[0].TurnOrigin == nil || hist.Page.Runs[0].TurnOrigin.Label != "Heartbeat" {
		t.Fatalf("unexpected heartbeat TurnOrigin: %+v", hist.Page.Runs[0].TurnOrigin)
	}
	if used, limit, _ := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); used != 1 || limit != 0 {
		t.Fatalf("wake budget after heartbeat #1 = %d/%d; want 1 with no cap", used, limit)
	}

	// 4. Worker reports fresh needs_input (<= 30m, propose) -> NO blocked inbox item yet, publishes lead.event -> "Lead triage" turn runs.
	rawSvc, ok := node.ServiceFor(spy.Host(), "tasks")
	if !ok {
		t.Fatal("assistant BoardService missing from Host")
	}
	boardSvc := rawSvc.(*assistantnode.BoardService)
	workerRole := nativeprotocol.RoleReference{ID: protocol.NewRoleID(), Revision: 1}
	workerSess1 := protocol.SessionID{0x51, 1}
	work1 := nativeprotocol.ProjectTaskWork{
		ID:        nativeprotocol.NewRequestID(),
		Project:   alpha.ID,
		Worktree:  nativeprotocol.WorktreeID(nativeprotocol.NewRequestID()),
		Role:      &workerRole,
		Session:   &workerSess1,
		Title:     "Fix billing webhook",
		Message:   "Handle duplicate retries",
		State:     nativeprotocol.ProjectTaskWorkNeedsInput,
		Detail:    "Should we return 200 or 409 on replay?",
		Revision:  1,
		CreatedAt: clock.Now().UnixMilli(),
		UpdatedAt: clock.Now().UnixMilli(),
	}
	script.Reset(nodetest.Step{})
	if !boardSvc.OnProjectTaskWorkReported(t.Context(), work1) {
		t.Fatal("OnProjectTaskWorkReported(needs_input) returned false")
	}
	// Fresh needs_input in propose project must NOT create a blocked inbox item directly.
	if inb, _ := store.ListInbox(alpha.ID, false); len(inb) != 0 {
		t.Fatalf("fresh needs_input created blocked inbox directly: %+v", inb)
	}
	waitP1b(t, 12*time.Second, "lead.event needs_input triage turn", func() bool {
		h := readP1bConversation(t, owner, updatedCharter.Session)
		return len(h.Page.Runs) == 2 && h.Page.Runs[1].Status == protocol.ConversationStatusCompleted
	})
	hist2 := readP1bConversation(t, owner, updatedCharter.Session)
	if hist2.Page.Runs[1].TurnOrigin == nil || hist2.Page.Runs[1].TurnOrigin.Label != "Lead triage" {
		t.Fatalf("unexpected lead.event TurnOrigin: %+v", hist2.Page.Runs[1].TurnOrigin)
	}
	if used, limit, _ := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); used != 2 || limit != 0 {
		t.Fatalf("wake budget after lead.event = %d/%d; want 2 with no cap", used, limit)
	}

	// 4b. Worker reports overdue needs_input (> 30m) -> creates blocked inbox item directly + H3 notice with ZERO model turns!
	callsBeforeOverdue := model.CallCount()
	workerSess2 := protocol.SessionID{0x51, 2}
	workOverdue := nativeprotocol.ProjectTaskWork{
		ID:        nativeprotocol.NewRequestID(),
		Project:   alpha.ID,
		Worktree:  nativeprotocol.WorktreeID(nativeprotocol.NewRequestID()),
		Role:      &workerRole,
		Session:   &workerSess2,
		Title:     "Stuck schema migration",
		Message:   "Migrate index",
		State:     nativeprotocol.ProjectTaskWorkNeedsInput,
		Detail:    "Need production approval",
		Revision:  1,
		CreatedAt: clock.Now().Add(-45 * time.Minute).UnixMilli(),
		UpdatedAt: clock.Now().Add(-45 * time.Minute).UnixMilli(),
	}
	if !boardSvc.OnProjectTaskWorkReported(t.Context(), workOverdue) {
		t.Fatal("OnProjectTaskWorkReported(overdue needs_input) returned false")
	}
	inbOverdue, _ := store.ListInbox(alpha.ID, false)
	if len(inbOverdue) != 1 || inbOverdue[0].Kind != assistant.InboxBlocked {
		t.Fatalf("overdue needs_input did not create blocked inbox item directly: %+v", inbOverdue)
	}
	if model.CallCount() != callsBeforeOverdue {
		t.Fatalf("overdue needs_input unexpectedly spent a model turn")
	}

	// 4c. Worker reports submitted delivery -> pre-review wake falls back (unregistered role) into review inbox item AND spends 0 extra model turns!
	callsBeforeDeliver := model.CallCount()
	work1Delivered := work1
	work1Delivered.State = nativeprotocol.ProjectTaskWorkSubmitted
	work1Delivered.Detail = "Webhook replay returns 200 idempotently."
	work1Delivered.Revision = 2
	work1Delivered.UpdatedAt = clock.Now().UnixMilli()
	if !boardSvc.OnProjectTaskWorkReported(t.Context(), work1Delivered) {
		t.Fatal("OnProjectTaskWorkReported(submitted) returned false")
	}
	waitP1b(t, 5*time.Second, "worker delivery review inbox item", func() bool {
		inbAfterDeliver, _ := store.ListInbox(alpha.ID, false)
		for _, it := range inbAfterDeliver {
			if it.Kind == assistant.InboxReview {
				return true
			}
		}
		return false
	})
	if model.CallCount() != callsBeforeDeliver {
		t.Fatalf("worker delivery fallback unexpectedly spent a model turn: before=%d after=%d", callsBeforeDeliver, model.CallCount())
	}

	// A saved legacy limit of two must not block the next changed heartbeat.
	callsBefore := model.CallCount()
	script.Reset(nodetest.Step{})
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	waitP1b(t, 12*time.Second, "heartbeat past legacy limit", func() bool {
		h := readP1bConversation(t, owner, updatedCharter.Session)
		return len(h.Page.Runs) == 3 && h.Page.Runs[2].Status == protocol.ConversationStatusCompleted
	})
	if used, limit, err := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); err != nil || used != 3 || limit != 0 || model.CallCount() <= callsBefore {
		t.Fatalf("third wake: used=%d limit=%d err=%v calls=%d (before=%d)", used, limit, err, model.CallCount(), callsBefore)
	}
}
