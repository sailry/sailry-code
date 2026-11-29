package codehost_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantReview1DeleteRecreateCharterNeverReusesLeadSession(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	script := nodetest.NewScript()
	model := &toolCapturingScriptModel{
		countingScriptModel: &countingScriptModel{Script: script},
	}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      codehost.Assembly(),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	newLead := saveAssistantBot(t, owner, "New Lead")
	roleID := protocol.NewRoleID()
	nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "worker", "name": "Worker", "revision": 0,
			"description": "Executes tasks", "read_only": false, "skills": []string{}, "instructions": "",
		},
	}))

	// 1. Create charter (Gen 1, Bot) and start its lead session S1 via Bot message_project_lead.
	c1, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Original charter", "autonomy": assistant.AutonomyAct,
	})
	if fault != nil || c1.LeadGeneration != 1 {
		t.Fatalf("charter_save #1 = (%+v, %+v)", c1, fault)
	}
	script.Reset(
		nodetest.Step{
			ID:   "msg-s1",
			Tool: "message_project_lead",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(), "message": "Hello Gen 1.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	botTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Sailry Bot", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Message Alpha lead."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, botTurn, nil)
	res1 := readAssistantToolResult[struct {
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}](t, owner, botTurn, "msg-s1", "message_project_lead")
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: res1.Turn, Session: res1.Session}, nil)
	s1 := res1.Session

	// 2. Delete charter and immediately recreate with a DIFFERENT lead (another Bot) within the 7-day idempotency window!
	if _, fault := callAssistantBoard[map[string]any](t, owner, "charter_delete", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": c1.Revision,
	}); fault != nil {
		t.Fatalf("charter_delete failed: %+v", fault)
	}
	c2, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.BotLead(newLead.ID),
		"goal": "Recreated charter", "autonomy": assistant.AutonomyAct,
	})
	if fault != nil || c2.LeadGeneration != 2 {
		t.Fatalf("recreated charter = (%+v, %+v); want LeadGeneration=2", c2, fault)
	}

	// 3. Message the recreated charter's lead: MUST create a DISTINCT session S2 != S1 for the new Bot!
	script.Reset(
		nodetest.Step{
			ID:   "msg-s2",
			Tool: "message_project_lead",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(), "message": "Hello recreated lead.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
	)
	botTurn2 := submitAssistantTurn(t, owner, botTurn.Session, "Message Alpha new lead.")
	assistantAwaitTurn(t, owner, botTurn2, nil)
	res2 := readAssistantToolResult[struct {
		Session protocol.SessionID `json:"session"`
		Turn    protocol.TurnID    `json:"turn"`
	}](t, owner, botTurn2, "msg-s2", "message_project_lead")
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: res2.Turn, Session: res2.Session}, nil)
	s2 := res2.Session
	if s2 == (protocol.SessionID{}) || s2 == s1 {
		t.Fatalf("delete+recreate charter reused old lead session: s1=%s s2=%s", s1, s2)
	}

	// 4. Old lead session S1 receives ZERO lead tools!
	script.Reset(nodetest.Step{})
	oldTurn := submitAssistantTurn(t, owner, s1, "Do I still have lead tools?")
	assistantAwaitTurn(t, owner, oldTurn, nil)
	for _, forbidden := range []string{"dispatch_project_task", "post_project_report", "escalate_to_owner", "list_project_tasks"} {
		if slices.Contains(model.LastOfferedTools(), forbidden) {
			t.Fatalf("old deleted-charter session S1 still received tool %q: %v", forbidden, model.LastOfferedTools())
		}
	}

	// 5. Force-binding a mismatched-roster session onto a charter: charter_bind_session MUST reject it
	//    even when charter.Session == req.Session, AND ToolsForTurn grants ZERO lead tools & ZERO standing approvals!
	beta := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Beta", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", beta.ID, map[string]any{
		"project": beta.ID, "expected_revision": 0, "lead": assistant.BotLead(newLead.ID),
		"goal": "Beta bot lead", "autonomy": assistant.AutonomyAct,
	}); fault != nil {
		t.Fatalf("charter_save Beta failed: %+v", fault)
	}
	// Create a role-execution project_lead session for Beta (wrong roster for a Bot lead,
	// which runs with model execution).
	script.Reset(nodetest.Step{})
	wrongBetaTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Beta Wrong Roster", "config": cfg, "use_explicit_config": true,
		"execution": "team", "role": map[string]any{"id": roleID, "revision": 1},
		"message":     protocol.ConversationInput{Text: "Hello wrong roster."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + beta.ID.String()},
	}))
	assistantAwaitTurn(t, owner, wrongBetaTurn, nil)
	// Force-bind the wrong-roster session in the store directly (simulating stale/pre-fix binding).
	store := assistant.NewStore(profile)
	if _, err := store.BindCharterSession(beta.ID, wrongBetaTurn.Session); err != nil {
		t.Fatalf("force-bind failed: %v", err)
	}
	// charter_bind_session MUST still reject it via Host.ReadSession roster check!
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_bind_session", beta.ID, map[string]any{
		"project": beta.ID, "session": wrongBetaTurn.Session,
	}); fault == nil || fault.Code != nativeprotocol.ErrorCodePermissionDenied {
		t.Fatalf("charter_bind_session accepted already-bound mismatched session: fault=%+v", fault)
	}
	// And running a turn on that bound mismatched session receives ZERO lead tools!
	script.Reset(nodetest.Step{})
	mismatchTurn := submitAssistantTurn(t, owner, wrongBetaTurn.Session, "Check tools with mismatched roster.")
	assistantAwaitTurn(t, owner, mismatchTurn, nil)
	for _, forbidden := range []string{"dispatch_project_task", "post_project_report", "escalate_to_owner", "list_project_tasks"} {
		if slices.Contains(model.LastOfferedTools(), forbidden) {
			t.Fatalf("bound mismatched-roster act session received tool %q: %v", forbidden, model.LastOfferedTools())
		}
	}
}

func TestAssistantReview2And6ModelBriefWakeRestartReplayAndSnapshotCursor(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	script := nodetest.NewScript()
	model := &countingScriptModel{Script: script}
	spy := &spyWakeModule{}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = owner.Stop(context.Background())
		}
	})

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	cfg.Mode = protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)

	alpha := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Alpha", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project": alpha.ID, "expected_revision": 0, "lead": assistant.LeadBot,
		"goal": "Daily brief durability", "autonomy": assistant.AutonomyPropose,
	}); fault != nil {
		t.Fatalf("charter_save failed: %+v", fault)
	}
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", alpha.ID, map[string]any{
		"title": "Ship release notes", "project": alpha.ID, "owner": "self",
	}); fault != nil {
		t.Fatalf("card_create failed: %+v", fault)
	}

	// Trigger a brief wake directly through OnWake so we control the exact WakeEvent.ID
	// and can replay the exact same event after a real Node restart!
	briefEventID := nativeprotocol.EventID(nativeprotocol.NewRequestID())
	briefPayload, _ := json.Marshal(map[string]string{"project": alpha.ID.String()})
	script.Reset(
		nodetest.Step{
			ID:   "post-real-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind":    "brief",
				"health":  "on_track",
				"summary": "Real model brief for release notes.",
			}),
		},
		nodetest.Step{},
	)
	if err := spy.OnWake(t.Context(), spy.Host(), node.WakeEvent{
		ID: briefEventID, Topic: "brief", Payload: briefPayload,
	}); err != nil {
		t.Fatalf("OnWake(brief) failed: %v", err)
	}

	store := assistant.NewStore(profile)
	waitP1b(t, 10*time.Second, "model brief posted and WakeHandled recorded", func() bool {
		reps, _ := store.ListReports(alpha.ID, 5)
		handled, _ := store.HasWakeHandled(briefEventID.String(), "brief")
		return len(reps) == 1 && reps[0].Summary == "Real model brief for release notes." && handled
	})

	// Stop Node and restart a fresh Node on the exact same profile!
	if err := owner.Stop(context.Background()); err != nil {
		t.Fatalf("Stop owner failed: %v", err)
	}
	stopped = true

	spy2 := &spyWakeModule{}
	owner2 := nodetest.Start(t, profile, nil, node.Options{
		Assembly:      assemblyWithAssistantSpy(spy2),
		DispatchClock: clock,
		Model:         func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner2.Stop(context.Background()) })

	// Replay the exact same briefEventID after Node restart (cursor has already advanced -> HasChanges is false!).
	// OnWake MUST be a complete no-op: MUST NOT write "No changes since the last brief." and MUST NOT close the real brief!
	if err := spy2.OnWake(t.Context(), spy2.Host(), node.WakeEvent{
		ID: briefEventID, Topic: "brief", Payload: briefPayload,
	}); err != nil {
		t.Fatalf("replayed OnWake(brief) after restart failed: %v", err)
	}

	restartedStore := assistant.NewStore(profile)
	reps, err := restartedStore.ListReports(alpha.ID, 10)
	if err != nil || len(reps) != 1 || reps[0].Summary != "Real model brief for release notes." {
		t.Fatalf("replayed brief wake after restart overwrote real brief: %+v (%v)", reps, err)
	}
	openInbox, err := restartedStore.ListInbox(alpha.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	var foundRealBrief bool
	for _, it := range openInbox {
		if it.Kind == assistant.InboxBrief && it.Report == reps[0].ID {
			foundRealBrief = true
		}
	}
	if !foundRealBrief {
		t.Fatalf("real brief inbox item was wrongly closed after replay: open=%+v", openInbox)
	}
}
