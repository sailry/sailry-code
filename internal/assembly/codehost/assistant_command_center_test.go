package codehost_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type inspectingModel struct {
	*nodetest.Script
	mu      sync.Mutex
	prompts []string
	tools   [][]string
}

func (m *inspectingModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	var b strings.Builder
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			if txt, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok {
				b.WriteString(txt.Text)
				b.WriteByte('\n')
			}
		}
	}
	names := make([]string, 0, len(call.Tools))
	for _, tool := range call.Tools {
		if fn, ok := tool.(fantasy.FunctionTool); ok {
			names = append(names, fn.Name)
		}
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, b.String())
	m.tools = append(m.tools, names)
	m.mu.Unlock()
	return m.Script.Stream(ctx, call)
}

func (m *inspectingModel) LastTools() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tools) == 0 {
		return nil
	}
	return append([]string(nil), m.tools[len(m.tools)-1]...)
}

func (m *inspectingModel) Prompts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.prompts...)
}

func TestAssistantCommandCenterLeadWorkflowAndAutonomy(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript()
	model := &inspectingModel{Script: script}
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model:    func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) { return model, nil },
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	createProject := func(name string) protocol.Project {
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
			Name: name, Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
		}})
	}
	alpha := createProject("Alpha")
	beta := createProject("Beta")

	alphaBot := saveAssistantBot(t, owner, "Alpha Lead")

	// 1. Save Charter for Alpha (propose, owner-created Bot lead) and Beta (observe, built-in Bot lead) via RPC.
	charterA, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", alpha.ID, map[string]any{
		"project":           alpha.ID,
		"expected_revision": 0,
		"lead":              assistant.BotLead(alphaBot.ID),
		"goal":              "Ship v1 checkout reliably",
		"autonomy":          assistant.AutonomyPropose,
		"brief":             assistant.BriefSchedule{Enabled: true, Weekdays: []int{1, 2, 3, 4, 5}, Hour: 9, Minute: 0},
	})
	if fault != nil {
		t.Fatalf("charter_save Alpha failed: %+v", fault)
	}
	if charterA.Revision != 1 || charterA.LeadRevision != alphaBot.Revision {
		t.Fatalf("unexpected charterA: %+v (bot rev %d)", charterA, alphaBot.Revision)
	}
	charterB, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", beta.ID, map[string]any{
		"project":           beta.ID,
		"expected_revision": 0,
		"lead":              assistant.LeadBot,
		"goal":              "Monitor Beta health",
		"autonomy":          assistant.AutonomyObserve,
	})
	if fault != nil {
		t.Fatalf("charter_save Beta failed: %+v", fault)
	}
	if charterB.Autonomy != assistant.AutonomyObserve {
		t.Fatalf("unexpected charterB: %+v", charterB)
	}

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode

	// 2. Start Alpha project_lead turn:
	//    - creates a todo WITHOUT specifying project (implicit lead project!)
	//    - attempts to create a todo in Beta (must fail!)
	//    - posts a brief report (updates Charter health/status + creates brief inbox item)
	//    - escalates a decision to owner
	script.Reset(
		nodetest.Step{
			ID:   "todo-implicit",
			Tool: "create_project_todo",
			Arguments: nodetest.Arguments(map[string]any{
				"title": "Fix checkout retry", "message": "Ensure idempotency keys on retries.",
			}),
		},
		nodetest.Step{
			ID:        "list-implicit",
			Tool:      "list_project_tasks",
			Arguments: nodetest.Arguments(map[string]any{}),
		},
		nodetest.Step{
			ID:   "assign-implicit",
			Tool: "assign_task_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"item": 1, "revision": 1, "human": true,
			}),
		},
		nodetest.Step{
			ID:   "todo-foreign",
			Tool: "create_project_todo",
			Arguments: nodetest.Arguments(map[string]any{
				"project": beta.ID.String(), "title": "Cross project leak", "message": "Must fail.",
			}),
		},
		nodetest.Step{
			ID:   "post-brief",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "brief", "health": "at_risk", "summary": "Retry fix queued; awaiting rollout call",
				"done": []string{"Triaged checkout failures"}, "doing": []string{"Retry patch"}, "risks": []string{"Double charge window"}, "next": []string{"Deploy patch"},
				"items": []uint64{1},
			}),
		},
		nodetest.Step{
			ID:   "esc-decision",
			Tool: "escalate_to_owner",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "decision", "key": "checkout-window", "title": "Deploy hotfix tonight?",
				"body": "Patch is ready for staging.", "options": []string{"Ship tonight", "Wait for Monday"}, "item": 1,
			}),
		},
		nodetest.Step{},
	)
	leadTurn1 := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Alpha Lead", "config": config, "use_explicit_config": true,
		"execution":   "model",
		"message":     protocol.ConversationInput{Text: "Give me today's brief and track the retry fix."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + alpha.ID.String()},
	}))
	assistantAwaitTurn(t, owner, leadTurn1, nil)

	// Verify lead turn prompt carried exact project ID and charter goal.
	prompts := model.Prompts()
	if len(prompts) == 0 || !strings.Contains(prompts[0], alpha.ID.String()) || !strings.Contains(prompts[0], "Ship v1 checkout reliably") {
		t.Fatalf("lead turn prompt missing project ID or charter goal")
	}

	// Verify implicit todo, implicit list, and implicit assign succeeded, and foreign todo failed.
	createdCard := readAssistantToolResult[assistant.ProjectTaskCard](t, owner, leadTurn1, "todo-implicit", "create_project_todo")
	if createdCard.Item == 0 || createdCard.Title != "Fix checkout retry" {
		t.Fatalf("implicit create_project_todo failed: %+v", createdCard)
	}
	listedBoard := readAssistantToolResult[assistant.ProjectTaskCards](t, owner, leadTurn1, "list-implicit", "list_project_tasks")
	if len(listedBoard.Tasks) != 1 || listedBoard.Tasks[0].Item != createdCard.Item {
		t.Fatalf("implicit list_project_tasks failed: %+v", listedBoard)
	}
	assignedCard := readAssistantToolResult[assistant.ProjectTaskCard](t, owner, leadTurn1, "assign-implicit", "assign_task_owner")
	if assignedCard.Item != createdCard.Item || assignedCard.Owner != "self" {
		t.Fatalf("implicit assign_task_owner failed: %+v", assignedCard)
	}
	foreignResp := detachedToolResponses(t, owner, leadTurn1.Session, leadTurn1.ID)["todo-foreign"]
	if foreignResp == nil || foreignResp.Status == sdktest.ToolSuccess {
		t.Fatalf("expected cross-project create_project_todo to fail, got %+v", foreignResp)
	}

	// Verify command_center_list reflects bound session, updated health/status, report, and 2 open inbox items (brief + decision).
	cc, fault := callAssistantBoard[struct {
		Items    []assistant.Item      `json:"items"`
		Charters []assistant.Charter   `json:"charters"`
		Reports  []assistant.Report    `json:"reports"`
		Inbox    []assistant.InboxItem `json:"inbox"`
	}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
	if fault != nil {
		t.Fatalf("command_center_list failed: %+v", fault)
	}
	var gotCharterA assistant.Charter
	for _, c := range cc.Charters {
		if c.Project == alpha.ID {
			gotCharterA = c
		}
	}
	if gotCharterA.Session != leadTurn1.Session {
		t.Fatalf("Charter.Session = %s, want auto-bound %s", gotCharterA.Session, leadTurn1.Session)
	}
	if gotCharterA.Health != assistant.HealthAtRisk || gotCharterA.Status != "Retry fix queued; awaiting rollout call" {
		t.Fatalf("charter health/status not updated: %+v", gotCharterA)
	}
	if len(cc.Reports) != 1 || cc.Reports[0].Summary != "Retry fix queued; awaiting rollout call" {
		t.Fatalf("expected 1 report, got %+v", cc.Reports)
	}
	var openDecision assistant.InboxItem
	var openBrief assistant.InboxItem
	for _, it := range cc.Inbox {
		if it.State == assistant.InboxOpen && it.Kind == assistant.InboxDecision {
			openDecision = it
		}
		if it.State == assistant.InboxOpen && it.Kind == assistant.InboxBrief {
			openBrief = it
		}
	}
	if openDecision.ID == 0 || openBrief.ID == 0 {
		t.Fatalf("expected open decision and brief inbox items, got %+v", cc.Inbox)
	}

	// 3. Owner replies in Alpha lead session -> open decision inbox item stays OPEN (L4: no chat auto-resolve),
	// and explicit inbox_resolve closes it.
	script.Reset(nodetest.Step{})
	leadTurn2 := submitAssistantTurn(t, owner, leadTurn1.Session, "Ship tonight.")
	assistantAwaitTurn(t, owner, leadTurn2, nil)
	inboxRes, fault := callAssistantBoard[struct {
		Inbox []assistant.InboxItem `json:"inbox"`
	}](t, owner, "inbox_list", alpha.ID, map[string]any{"project": alpha.ID, "include_closed": true})
	if fault != nil {
		t.Fatalf("inbox_list failed: %+v", fault)
	}
	for _, it := range inboxRes.Inbox {
		if it.ID == openDecision.ID && it.State != assistant.InboxOpen {
			t.Fatalf("decision inbox item unexpectedly auto-resolved on owner reply: %+v", it)
		}
	}
	if _, fault := callAssistantBoard[assistant.InboxItem](t, owner, "inbox_resolve", alpha.ID, map[string]any{
		"id": openDecision.ID, "state": assistant.InboxResolved,
	}); fault != nil {
		t.Fatalf("inbox_resolve failed: %+v", fault)
	}

	// 4. Deliver card -> auto review inbox item; Accept card -> resolves review inbox item!
	item := cc.Items[0]
	moved, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", alpha.ID, map[string]any{
		"item": item.ID, "revision": item.Revision, "status": assistant.InProgress, "owner": "self",
	})
	if fault != nil {
		t.Fatalf("card_move failed: %+v", fault)
	}
	delivered, fault := callAssistantBoard[assistant.Item](t, owner, "card_deliver", alpha.ID, map[string]any{
		"item": moved.ID, "revision": moved.Revision, "text": "Retry patch verified.",
	})
	if fault != nil {
		t.Fatalf("card_deliver failed: %+v", fault)
	}
	openInboxAfterDeliver, fault := callAssistantBoard[struct {
		Inbox []assistant.InboxItem `json:"inbox"`
	}](t, owner, "inbox_list", alpha.ID, map[string]any{"project": alpha.ID, "include_closed": false})
	if fault != nil {
		t.Fatalf("inbox_list after deliver failed: %+v", fault)
	}
	hasReview := false
	for _, it := range openInboxAfterDeliver.Inbox {
		if it.Kind == assistant.InboxReview && it.Item == delivered.ID && it.State == assistant.InboxOpen {
			hasReview = true
		}
	}
	if !hasReview {
		t.Fatalf("delivering task did not create open review inbox item: %+v", openInboxAfterDeliver.Inbox)
	}
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_accept", alpha.ID, map[string]any{
		"item": delivered.ID, "revision": delivered.Revision, "note": "Looks good.",
	}); fault != nil {
		t.Fatalf("card_accept failed: %+v", fault)
	}
	openInboxAfterAccept, fault := callAssistantBoard[struct {
		Inbox []assistant.InboxItem `json:"inbox"`
	}](t, owner, "inbox_list", alpha.ID, map[string]any{"project": alpha.ID, "include_closed": false})
	if fault != nil {
		t.Fatalf("inbox_list after accept failed: %+v", fault)
	}
	for _, it := range openInboxAfterAccept.Inbox {
		if it.Kind == assistant.InboxReview && it.Item == delivered.ID {
			t.Fatalf("review inbox item was not resolved after card_accept: %+v", it)
		}
	}

	// 5. Observe autonomy on Beta: ZERO write tools offered, but post_project_report IS offered and works!
	script.Reset(
		nodetest.Step{
			ID:   "beta-update",
			Tool: "post_project_report",
			Arguments: nodetest.Arguments(map[string]any{
				"kind": "update", "health": "on_track", "summary": "Beta stable",
			}),
		},
		nodetest.Step{},
	)
	betaTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Beta Lead", "config": config, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "How is Beta?"},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + beta.ID.String()},
	}))
	assistantAwaitTurn(t, owner, betaTurn, nil)

	offered := model.LastTools()
	for _, forbidden := range []string{"create_project_todo", "assign_task_owner", "dispatch_project_task", "list_project_reports"} {
		if slices.Contains(offered, forbidden) {
			t.Fatalf("observe autonomy lead was offered forbidden tool %q: %v", forbidden, offered)
		}
	}
	for _, required := range []string{"list_project_tasks", "post_project_report", "escalate_to_owner", "resolve_escalation"} {
		if !slices.Contains(offered, required) {
			t.Fatalf("observe autonomy lead missing tool %q: %v", required, offered)
		}
	}

	// 6. Global Bot group_chat offers list_project_reports and returns Alpha + Beta summaries.
	script.Reset(
		nodetest.Step{
			ID:        "cross-reports",
			Tool:      "list_project_reports",
			Arguments: nodetest.Arguments(map[string]any{"limit": 5}),
		},
		nodetest.Step{},
	)
	botTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Bot overview", "config": config, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Summarize all project reports."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, botTurn, nil)
	crossRes := readAssistantToolResult[struct {
		Projects []struct {
			Name    string             `json:"name"`
			Reports []assistant.Report `json:"reports"`
		} `json:"projects"`
	}](t, owner, botTurn, "cross-reports", "list_project_reports")
	if len(crossRes.Projects) != 2 {
		t.Fatalf("expected 2 projects in list_project_reports, got %+v", crossRes.Projects)
	}
}
