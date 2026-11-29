package codehost_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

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
