package codehost_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistantnode "github.com/sailry/sailry-code/modules/code/assistant/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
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

func TestAssistantP2HeartbeatBudgetLeadEventDigestAndGroupMinutes(t *testing.T) {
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
	if used, limit, _ := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); used != 1 || limit != 2 {
		t.Fatalf("wake budget after heartbeat #1 = %d/%d; want 1/2", used, limit)
	}

	// 4. Worker reports fresh needs_input (<= 30m, propose) -> NO blocked inbox item yet, publishes lead.event -> "Lead triage" turn runs (budget 2/2)!
	rawSvc, ok := node.ServiceFor(spy.Host(), "assistant")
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
	if used, limit, _ := store.ProjectWakeUsageToday(alpha.ID, clock.Now()); used != 2 || limit != 2 {
		t.Fatalf("wake budget after lead.event = %d/%d; want 2/2", used, limit)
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

	// 4c. Worker reports submitted delivery -> creates review inbox item (for owner acceptance) AND publishes lead.event (capped by 2/2 budget -> 0 extra turns)!
	work1Delivered := work1
	work1Delivered.State = nativeprotocol.ProjectTaskWorkSubmitted
	work1Delivered.Detail = "Webhook replay returns 200 idempotently."
	work1Delivered.Revision = 2
	work1Delivered.UpdatedAt = clock.Now().UnixMilli()
	if !boardSvc.OnProjectTaskWorkReported(t.Context(), work1Delivered) {
		t.Fatal("OnProjectTaskWorkReported(submitted) returned false")
	}
	inbAfterDeliver, _ := store.ListInbox(alpha.ID, false)
	hasReview := false
	for _, it := range inbAfterDeliver {
		if it.Kind == assistant.InboxReview {
			hasReview = true
		}
	}
	if !hasReview {
		t.Fatalf("worker delivery did not create review inbox item: %+v", inbAfterDeliver)
	}

	// 5. Next heartbeat hits per-project daily cap (2/2) -> degrades gracefully with ZERO model calls!
	callsAtCap := model.CallCount()
	eventsBeforeCap := len(spy.Events())
	clock.Advance(31 * time.Minute)
	owner.CheckSchedules()
	waitP1b(t, 8*time.Second, "capped heartbeat wake delivery", func() bool {
		return len(spy.Events()) > eventsBeforeCap
	})
	time.Sleep(150 * time.Millisecond)
	if model.CallCount() != callsAtCap {
		t.Fatalf("over-cap heartbeat spent a model turn: before=%d after=%d", callsAtCap, model.CallCount())
	}

	// 6. Owner Digest schedule ("digest"): configure for 11:00 UTC daily -> fires at 11:00 UTC -> Bot calls list_project_reports!
	digestCfg, fault := callAssistantBoard[assistant.OwnerDigestConfig](t, owner, "digest_config_save", protocol.ProjectID{}, map[string]any{
		"expected_revision": 0,
		"enabled":           true,
		"hour":              11,
		"minute":            0,
		"timezone":          "UTC",
	})
	if fault != nil || !digestCfg.Enabled {
		t.Fatalf("digest_config_save failed: %+v fault=%+v", digestCfg, fault)
	}
	digestScheds, err := spy.Host().ListWakeSchedules(t.Context(), "digest")
	if err != nil || len(digestScheds) != 1 || digestScheds[0].Key != "digest" || !digestScheds[0].Enabled {
		t.Fatalf("expected 1 enabled digest schedule, got %+v (%v)", digestScheds, err)
	}

	script.Reset(
		nodetest.Step{
			ID:        "digest-list",
			Tool:      "list_project_reports",
			Arguments: nodetest.Arguments(map[string]any{}),
		},
		nodetest.Step{},
	)
	// Clock is around 10:33 UTC -> advance 30m past 11:00 UTC.
	clock.Advance(30 * time.Minute)
	owner.CheckSchedules()

	var afterDigest assistant.OwnerDigestConfig
	waitP1b(t, 12*time.Second, "owner digest turn and cursor update", func() bool {
		c, err := store.ReadOwnerDigestConfig()
		if err != nil || c.Session == (protocol.SessionID{}) || c.LastReportID == 0 {
			return false
		}
		afterDigest = c
		h := readP1bConversation(t, owner, c.Session)
		return len(h.Page.Runs) >= 1 && h.Page.Runs[0].Status == protocol.ConversationStatusCompleted
	})
	digestHist := readP1bConversation(t, owner, afterDigest.Session)
	if digestHist.Page.Runs[0].TurnOrigin == nil || digestHist.Page.Runs[0].TurnOrigin.Label != "Owner digest" {
		t.Fatalf("unexpected owner digest TurnOrigin: %+v", digestHist.Page.Runs[0].TurnOrigin)
	}

	// Advance 24h to next day's digest with NO new reports or new inbox items -> ZERO model calls for digest!
	// First disable heartbeat so only digest fires on the 24h jump.
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project":           alpha.ID,
		"expected_revision": updatedCharter.Revision,
		"lead":              assistant.LeadBot,
		"goal":              "Keep Alpha reliable",
		"autonomy":          assistant.AutonomyPropose,
		"heartbeat":         0,
		"daily_wake_limit":  2,
	}); fault != nil {
		t.Fatalf("disable heartbeat failed: %+v", fault)
	}
	callsBeforeQuietDigest := model.CallCount()
	eventsBeforeQuietDigest := len(spy.Events())
	clock.Advance(24 * time.Hour)
	owner.CheckSchedules()
	waitP1b(t, 8*time.Second, "quiet owner digest wake delivery", func() bool {
		return len(spy.Events()) > eventsBeforeQuietDigest
	})
	time.Sleep(150 * time.Millisecond)
	if model.CallCount() != callsBeforeQuietDigest {
		t.Fatalf("no-change owner digest spent model calls: before=%d after=%d", callsBeforeQuietDigest, model.CallCount())
	}

	// 7. Group-chat End meeting RPC: queues "End meeting" turn, withholds board write tools, proposes minutes without auto-creating board items!
	// Reject missing group_key and reject lead session even with group_key="sailry".
	if _, fault := callAssistantBoard[map[string]any](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session": afterDigest.Session,
	}); fault == nil {
		t.Fatal("expected group_end_meeting to require group_key")
	}
	if _, fault := callAssistantBoard[map[string]any](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session":   updatedCharter.Session,
		"group_key": "sailry",
	}); fault == nil {
		t.Fatal("expected group_end_meeting to reject project lead session")
	}

	// End meeting is for named group chats only; the built-in Bot chat that
	// received the digest is refused.
	if _, fault := callAssistantBoard[map[string]any](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session": afterDigest.Session, "group_key": "sailry",
	}); fault == nil {
		t.Fatal("expected group_end_meeting to reject the built-in Bot chat")
	}
	groupSession, groupKey := startNamedGroupMeeting(t, spy.Host(), store, "p2-group-meeting")

	script.Reset(
		nodetest.Step{
			ID:   "end-meeting-propose",
			Tool: "propose_meeting_minutes",
			Arguments: nodetest.Arguments(map[string]any{
				"title":     "Reliability Review",
				"summary":   "Reviewed Alpha delivery and agreed on two follow-ups.",
				"decisions": []string{"Keep daily wake cap at 2"},
				"todos": []map[string]any{
					{"title": "Add alert dashboard", "project": alpha.ID.String(), "owner": "self"},
					{"title": "Trim stale logs", "project": alpha.ID.String()},
				},
			}),
		},
		nodetest.Step{},
	)
	itemsBeforeMeeting, _ := store.List()
	endRes, fault := callAssistantBoard[struct {
		OK      bool               `json:"ok"`
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}](t, owner, "group_end_meeting", protocol.ProjectID{}, map[string]any{
		"session":   groupSession,
		"group_key": groupKey,
	})
	if fault != nil || !endRes.OK || endRes.Turn == (protocol.TurnID{}) {
		t.Fatalf("group_end_meeting failed: res=%+v fault=%+v", endRes, fault)
	}
	var pendingMinutes assistant.MeetingMinutes
	waitP1b(t, 12*time.Second, "propose_meeting_minutes persisted", func() bool {
		mins, err := store.ListMeetingMinutes(groupSession, false)
		if err != nil || len(mins) != 1 {
			return false
		}
		pendingMinutes = mins[0]
		return true
	})

	// Verify structural tool gating: End meeting turn MUST NOT offer board-mutating or dispatch tools!
	offered := model.LastOfferedTools()
	for _, forbidden := range []string{"create_project_todo", "assign_task_owner", "dispatch_project_task", "message_project_lead"} {
		if slices.Contains(offered, forbidden) {
			t.Fatalf("End meeting turn offered forbidden write tool %q: %v", forbidden, offered)
		}
	}
	if !slices.Contains(offered, "propose_meeting_minutes") {
		t.Fatalf("End meeting turn did not offer propose_meeting_minutes: %v", offered)
	}

	// Verify ZERO board items were auto-created before confirmation!
	itemsAfterPropose, _ := store.List()
	if len(itemsAfterPropose) != len(itemsBeforeMeeting) {
		t.Fatalf("End meeting auto-created board items! before=%d after=%d", len(itemsBeforeMeeting), len(itemsAfterPropose))
	}

	// Confirm ONLY todo #1 -> creates exactly 1 board item!
	confirmRes, fault := callAssistantBoard[struct {
		Minutes assistant.MeetingMinutes `json:"minutes"`
		Created []assistant.Item         `json:"created"`
	}](t, owner, "minutes_confirm", protocol.ProjectID{}, map[string]any{
		"id":       pendingMinutes.ID,
		"todo_ids": []uint64{1},
	})
	if fault != nil || confirmRes.Minutes.State != assistant.MeetingMinutesConfirmed ||
		len(confirmRes.Created) != 1 || confirmRes.Created[0].Title != "Add alert dashboard" {
		t.Fatalf("minutes_confirm failed: res=%+v fault=%+v", confirmRes, fault)
	}

	// Also verify command_center_list surfaces wake_usage, digest_config, and minutes cleanly.
	ccRes, fault := callAssistantBoard[struct {
		DigestConfig *assistant.OwnerDigestConfig `json:"digest_config"`
		WakeUsage    map[protocol.ProjectID]int   `json:"wake_usage"`
		Minutes      []assistant.MeetingMinutes   `json:"minutes"`
	}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
	if fault != nil || ccRes.DigestConfig == nil || !ccRes.DigestConfig.Enabled || len(ccRes.Minutes) != 1 {
		t.Fatalf("command_center_list missing P2 fields: res=%+v fault=%+v", ccRes, fault)
	}
	// Verify JSON does not accidentally omit fields or corrupt strings.
	raw, _ := json.Marshal(ccRes)
	if !strings.Contains(string(raw), "Reliability Review") {
		t.Fatalf("command_center_list missing minutes title: %s", raw)
	}
}
