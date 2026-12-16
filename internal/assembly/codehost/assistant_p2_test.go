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

func TestAssistantLeadEventWithoutRecurringInspections(t *testing.T) {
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

	// A project lead handles events without recurring schedules.
	charter, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project":           alpha.ID,
		"expected_revision": 0,
		"lead":              assistant.LeadBot,
		"goal":              "Keep Alpha reliable",
		"autonomy":          assistant.AutonomyPropose,
		"daily_wake_limit":  2,
	})
	if fault != nil || charter.DailyWakeLimit != 2 {
		t.Fatalf("charter_save failed: charter=%+v fault=%+v", charter, fault)
	}
	if schedules, err := spy.Host().ListWakeSchedules(t.Context(), "heartbeat/"); err != nil || len(schedules) != 0 {
		t.Fatalf("unexpected schedule %v %v", schedules, err)
	}
	store := assistant.NewStore(profile)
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
	var updatedCharter assistant.Charter
	waitP1b(t, 12*time.Second, "lead.event needs_input triage turn", func() bool {
		updatedCharter, _, _ = store.ReadCharter(alpha.ID)
		if updatedCharter.Session == (protocol.SessionID{}) {
			return false
		}
		h := readP1bConversation(t, owner, updatedCharter.Session)
		return len(h.Page.Runs) == 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	hist2 := readP1bConversation(t, owner, updatedCharter.Session)
	if hist2.Page.Runs[0].TurnOrigin == nil || hist2.Page.Runs[0].TurnOrigin.Label != "Lead triage" {
		t.Fatalf("unexpected lead.event TurnOrigin: %+v", hist2.Page.Runs[0].TurnOrigin)
	}
	if used, limit, _ := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); used != 1 || limit != 0 {
		t.Fatalf("wake budget after lead.event = %d/%d; want 1 with no cap", used, limit)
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

}
