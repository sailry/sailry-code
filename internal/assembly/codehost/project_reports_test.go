package codehost_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/jonboulle/clockwork"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestProjectReportScheduledPrivateDelivery(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 12, 16, 8, 58, 0, 0, time.UTC))
	const reply = "[#T-14](sailry-task://14) is ready for review."
	model := &countingScriptModel{Script: nodetest.NewScript(nodetest.Step{Text: reply})}
	spy := &spyWakeModule{}
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: assemblyWithAssistantSpy(spy), DispatchClock: clock,
		Model: func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	seedP1bNodeDefaults(t, owner, nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk))
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = nativeprotocol.NewRoleID(), "reporter", "Reporter"
	role = nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))
	p, fault := callAssistantBoard[assistant.ReportPlan](t, owner, "project_report_save", protocol.ProjectID{}, assistant.ReportPlan{
		Name: "Daily brief", Bot: "role:" + role.ID.String(), Instructions: "Summarize blockers.", Frequency: "daily", Hour: 17, Timezone: "Asia/Shanghai",
	})
	if fault != nil || p.Next != clock.Now().Add(2*time.Minute).UnixMilli() {
		t.Fatalf("schedule: %+v %v", p, fault)
	}
	store := assistant.NewStore(profile)
	var delivery assistant.ReportDelivery
	waitP1b(t, 10*time.Second, "private Bot report", func() bool {
		clock.Advance(time.Second * 5)
		ds, err := store.ReportDeliveries()
		if err != nil {
			t.Fatal(err)
		}
		if len(ds) == 0 {
			return false
		}
		if len(ds) != 1 || ds[0].State == "failed" {
			t.Fatalf("deliveries: %+v", ds)
		}
		delivery = ds[0]
		return delivery.State == "sent"
	})
	if prompts := model.Prompts(); len(prompts) != 1 || !strings.Contains(prompts[0], "Write the scheduled project report") || !strings.Contains(prompts[0], "+08:00") || !strings.Contains(prompts[0], "sailry-task://N") {
		t.Fatal("missing report context")
	}
	session, err := spy.Host().ReadSession(t.Context(), delivery.Session)
	if err != nil || delivery.Body != reply || delivery.PlanID != p.ID || session.Association == nil || session.Association.Kind != assistant.BotDeskAssociation || session.Association.ID != role.ID.String() {
		t.Fatalf("wrong private report: %+v %+v %v", delivery, session.Association, err)
	}

	// A later interactive message in the very same Bot chat must see the
	// task scheduler's plan and history, and be able to pause it.
	model.Reset(
		nodetest.Step{ID: "reports", Tool: "list_project_reports", Arguments: nodetest.Arguments(map[string]any{})},
		nodetest.Step{ID: "pause", Tool: "manage_project_report", Arguments: nodetest.Arguments(map[string]any{"action": "pause", "id": p.ID, "revision": p.Revision})},
		nodetest.Step{Text: "Paused."},
	)
	query := submitAssistantTurn(t, owner, delivery.Session, "Read the latest report and pause this plan.")
	assistantAwaitTurn(t, owner, query, func(protocol.ConversationApproval) string { return "approve" })
	page := readAssistantToolResult[assistant.ProjectReports](t, owner, query, "reports", "list_project_reports")
	if len(page.Plans) != 1 || page.Plans[0].ID != p.ID || len(page.Deliveries) != 1 || page.Deliveries[0].Body != reply {
		t.Fatalf("wrong report query: %+v", page)
	}
	paused := readAssistantToolResult[assistant.ReportPlan](t, owner, query, "pause", "manage_project_report")
	if paused.ID != p.ID || !paused.Paused || paused.Revision <= p.Revision {
		t.Fatal("report plan was not paused")
	}
	saved, fault := callAssistantBoard[assistant.ProjectReports](t, owner, "project_reports", protocol.ProjectID{}, nil)
	if fault != nil || len(saved.Plans) != 1 || !saved.Plans[0].Paused || saved.Plans[0].Revision != paused.Revision {
		t.Fatalf("desktop and Bot plan diverged: %+v %v", saved, fault)
	}
}
