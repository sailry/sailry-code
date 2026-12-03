package codehost_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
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

type p4UsageScriptModel struct {
	fantasy.LanguageModel
	mu      sync.Mutex
	steps   []nodetest.Step
	index   int
	usage   fantasy.Usage
	prompts []string
	tools   [][]string
}

func (m *p4UsageScriptModel) Reset(steps ...nodetest.Step) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.steps = steps
	m.index = 0
}

func (m *p4UsageScriptModel) Stream(_ context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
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
		names = append(names, tool.GetName())
	}

	// Independent project workers can run while the manager prepares the
	// next dispatch. Only a manager conversation consumes its scripted calls.
	var step nodetest.Step
	m.mu.Lock()
	if slices.Contains(names, dispatchProjectTask) {
		m.prompts = append(m.prompts, b.String())
		m.tools = append(m.tools, names)
		if m.index < len(m.steps) {
			step = m.steps[m.index]
			m.index++
		}
	}
	usage := m.usage
	m.mu.Unlock()

	part := fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "answer", Delta: "Done"}
	if step.Tool != "" {
		part = fantasy.StreamPart{
			Type:          fantasy.StreamPartTypeToolCall,
			ID:            step.ID,
			ToolCallName:  step.Tool,
			ToolCallInput: step.Arguments(),
		}
	}
	return func(yield func(fantasy.StreamPart) bool) {
		if yield(part) {
			yield(fantasy.StreamPart{
				Type:         fantasy.StreamPartTypeFinish,
				FinishReason: fantasy.FinishReasonStop,
				Usage:        usage,
			})
		}
	}, nil
}

func (m *p4UsageScriptModel) LastPrompt() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.prompts) == 0 {
		return ""
	}
	return m.prompts[len(m.prompts)-1]
}

func (m *p4UsageScriptModel) LastTools() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.tools) == 0 {
		return nil
	}
	return slices.Clone(m.tools[len(m.tools)-1])
}

func findPendingApproval(t *testing.T, owner *node.Node, session protocol.SessionID) (nativeprotocol.ConversationApproval, bool) {
	t.Helper()
	history := readP1bConversation(t, owner, session)
	for i := len(history.Page.Approvals) - 1; i >= 0; i-- {
		ap := history.Page.Approvals[i]
		if ap.State == nativeprotocol.ConversationApprovalStatePending {
			return ap, true
		}
	}
	return nativeprotocol.ConversationApproval{}, false
}

func findStandingGrantApprovals(t *testing.T, owner *node.Node, session protocol.SessionID) []nativeprotocol.ConversationApproval {
	t.Helper()
	history := readP1bConversation(t, owner, session)
	var out []nativeprotocol.ConversationApproval
	for _, ap := range history.Page.Approvals {
		if ap.Source == nativeprotocol.ConversationApprovalSourceStandingGrant {
			out = append(out, ap)
		}
	}
	return out
}

func TestAssistantP4ActStandingGrantDispatchRevocationExhaustionAndProjectUsage(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	clock := clockwork.NewFakeClockAt(time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC))
	model := &p4UsageScriptModel{
		usage: fantasy.Usage{InputTokens: 1000, OutputTokens: 250, CacheReadTokens: 200},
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
	beta := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Beta", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// Charter both projects with AutonomyAct + Bot lead.
	for _, proj := range []protocol.Project{alpha, beta} {
		if _, fault := callAssistantBoard[assistant.Charter](t, owner, "charter_save", proj.ID, map[string]any{
			"project":           proj.ID,
			"expected_revision": 0,
			"lead":              assistant.LeadBot,
			"goal":              "Deliver " + proj.Name,
			"autonomy":          assistant.AutonomyAct,
		}); fault != nil {
			t.Fatalf("charter_save %s failed: %+v", proj.Name, fault)
		}
	}

	// 1. Without a standing grant, AutonomyAct lead prompt reports INACTIVE and dispatch_project_task pauses for approval.
	model.Reset(
		nodetest.Step{
			ID:   "disp-no-grant",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Ship fix #1",
				"message": "Run tests and fix flaky check.",
			}),
		},
		nodetest.Step{},
	)
	leadTurn0 := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Alpha Lead", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Dispatch fix #1 now."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + alpha.ID.String()},
	}))
	var pending0 nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "pending approval when no standing grant exists", func() bool {
		var ok bool
		pending0, ok = findPendingApproval(t, owner, leadTurn0.Session)
		return ok
	})
	if !strings.Contains(model.LastPrompt(), "INACTIVE") {
		t.Fatalf("expected INACTIVE standing grant status in prompt, got:\n%s", model.LastPrompt())
	}
	// Verify Done stays owner-only: no accept/done tool offered under AutonomyAct.
	toolsOffered := model.LastTools()
	if !slices.Contains(toolsOffered, "dispatch_project_task") || !slices.Contains(toolsOffered, "create_project_todo") {
		t.Fatalf("AutonomyAct missing expected write/dispatch tools: %v", toolsOffered)
	}
	for _, tl := range toolsOffered {
		if strings.Contains(tl, "accept") || strings.Contains(tl, "done") {
			t.Fatalf("AutonomyAct lead exposed unexpected accept/done tool %q", tl)
		}
	}
	// Deny pending approval so turn settles cleanly.
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session:  leadTurn0.Session,
			Approval: pending0.ID,
			Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, leadTurn0, nil)

	// 2. Local user creates standing grant for assistant + project_tasks.start scoped strictly to Alpha (MaxUses = 2).
	max2 := uint64(2)
	grant1 := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{
			Module:    "assistant",
			Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope:     nativeprotocol.StandingApprovalScope{Project: &alpha.ID},
			MaxUses:   &max2,
			Note:      "Alpha autonomous dispatch",
		},
	})
	if grant1.Uses != 0 || grant1.Revision != 1 {
		t.Fatalf("unexpected created grant1: %+v", grant1)
	}

	// Verify command_center_list surfaces the active standing grant read-only.
	ccList, fault := callAssistantBoard[struct {
		StandingGrants []nativeprotocol.StandingApproval `json:"standing_grants"`
	}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
	if fault != nil || len(ccList.StandingGrants) != 1 || ccList.StandingGrants[0].ID != grant1.ID {
		t.Fatalf("command_center_list standing_grants = %+v, fault=%+v", ccList.StandingGrants, fault)
	}

	queueLeadMessage := func(sid protocol.SessionID, text string) protocol.QueuedTurn {
		t.Helper()
		snap := nodetest.Snapshot(t, owner)
		var rev uint64
		for _, s := range snap.Sessions {
			if s.ID == sid {
				rev = s.Revision
				break
			}
		}
		return nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
			Kind: "queue_turn",
			Data: protocol.CommandQueueTurnPayload{
				Session:          sid,
				ExpectedRevision: rev,
				Message:          protocol.ConversationInput{Text: text},
				AutoStart:        true,
			},
		})
	}

	// 3. AutonomyAct lead dispatches task #1 WITHOUT pausing for user approval; history records standing_grant & uses=1!
	// Step 0: lead calls dispatch_project_task -> child task session finishes (Step 1) -> lead finishes Step 2 -> delivery wake settles Step 3!
	model.Reset(
		nodetest.Step{
			ID:   "disp-grant-1",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Autonomous task 1",
				"message": "Implement task 1 with tests.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
		nodetest.Step{},
	)
	leadTurn1 := queueLeadMessage(leadTurn0.Session, "Dispatch autonomous task 1.")
	assistantAwaitTurn(t, owner, leadTurn1, nil)

	// Wait for the dispatched child task execution session AND Alpha lead's delivery wake to settle before resetting model.
	waitP1b(t, 10*time.Second, "dispatched child project task session to complete", func() bool {
		snap := nodetest.Snapshot(t, owner)
		for _, s := range snap.Sessions {
			if s.Project != nil && *s.Project == alpha.ID && s.Activity.Run != nil && s.Activity.Run.Status == "completed" {
				return true
			}
		}
		return false
	})
	waitP1b(t, 10*time.Second, "alpha lead delivery wake to settle", func() bool {
		hist := readP1bConversation(t, owner, leadTurn0.Session)
		if len(hist.Page.Runs) < 3 || len(hist.Page.Queue.Items) > 0 {
			return false
		}
		last := hist.Page.Runs[len(hist.Page.Runs)-1]
		return last.Status == "completed" || last.Status == "failed" || last.Status == "cancelled"
	})

	grantApprovals := findStandingGrantApprovals(t, owner, leadTurn0.Session)
	if len(grantApprovals) != 1 ||
		grantApprovals[0].State != nativeprotocol.ConversationApprovalStateApproved ||
		grantApprovals[0].StandingGrant == nil ||
		*grantApprovals[0].StandingGrant != grant1.ID {
		t.Fatalf("expected 1 standing_grant approval referencing %s, got %+v", grant1.ID, grantApprovals)
	}
	listedAfter1 := nodetest.Do[[]nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "list_standing_approvals",
		Data: nativeprotocol.CommandListStandingApprovalsPayload{Module: "assistant", IncludeHistory: true},
	})
	if len(listedAfter1) != 1 || listedAfter1[0].Uses != 1 {
		t.Fatalf("expected grant1 uses=1 after dispatch #1, got %+v", listedAfter1)
	}

	// 4. Project scope confinement: Beta lead STILL pauses for one-time approval (grant1 is scoped only to Alpha).
	model.Reset(
		nodetest.Step{
			ID:   "disp-beta",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": beta.ID.String(),
				"title":   "Beta task",
				"message": "Must pause for approval.",
			}),
		},
		nodetest.Step{},
	)
	betaTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Beta Lead", "config": cfg, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Dispatch Beta task."},
		"association": map[string]any{"namespace": "sailry-code", "kind": nativeprotocol.ProjectLeadAssociationKind, "id": "project:" + beta.ID.String()},
	}))
	var pendingBeta nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "Beta dispatch pending approval", func() bool {
		var ok bool
		pendingBeta, ok = findPendingApproval(t, owner, betaTurn.Session)
		return ok
	})
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session:  betaTurn.Session,
			Approval: pendingBeta.ID,
			Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, betaTurn, nil)

	// 5. Consume use #2 (exhausts MaxUses=2), then verify dispatch #3 IMMEDIATELY falls back to pending one-time approval!
	runsBeforeTurn2 := len(readP1bConversation(t, owner, leadTurn0.Session).Page.Runs)
	model.Reset(
		nodetest.Step{
			ID:   "disp-grant-2",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Autonomous task 2",
				"message": "Implement task 2.",
			}),
		},
		nodetest.Step{},
		nodetest.Step{},
		nodetest.Step{},
	)
	leadTurn2 := queueLeadMessage(leadTurn0.Session, "Dispatch autonomous task 2.")
	assistantAwaitTurn(t, owner, leadTurn2, nil)
	waitP1b(t, 10*time.Second, "alpha lead delivery wake #2 to settle", func() bool {
		hist := readP1bConversation(t, owner, leadTurn0.Session)
		if len(hist.Page.Runs) < runsBeforeTurn2+2 || len(hist.Page.Queue.Items) > 0 {
			return false
		}
		last := hist.Page.Runs[len(hist.Page.Runs)-1]
		return last.Status == "completed" || last.Status == "failed" || last.Status == "cancelled"
	})
	if len(findStandingGrantApprovals(t, owner, leadTurn0.Session)) != 2 {
		t.Fatalf("expected 2 standing_grant approvals after use #2")
	}

	// Now grant1 is exhausted (2/2): dispatch #3 MUST pause for owner approval!
	model.Reset(
		nodetest.Step{
			ID:   "disp-exhausted",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Post-exhaustion task",
				"message": "Must pause because grant is exhausted.",
			}),
		},
		nodetest.Step{},
	)
	leadTurn3 := queueLeadMessage(leadTurn0.Session, "Dispatch post-exhaustion task.")
	var pendingExhausted nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "pending approval after grant exhaustion", func() bool {
		var ok bool
		pendingExhausted, ok = findPendingApproval(t, owner, leadTurn0.Session)
		return ok
	})
	if !strings.Contains(model.LastPrompt(), "INACTIVE") {
		t.Fatalf("expected INACTIVE in prompt after grant exhaustion:\n%s", model.LastPrompt())
	}
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session:  leadTurn0.Session,
			Approval: pendingExhausted.ID,
			Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, leadTurn3, nil)

	// 6. Create grant2, revoke it immediately, and verify next dispatch pauses for approval!
	max5 := uint64(5)
	grant2 := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "create_standing_approval",
		Data: nativeprotocol.StandingApprovalDraft{
			Module:    "assistant",
			Operation: nativeprotocol.ToolOperationStartProjectTask,
			Scope:     nativeprotocol.StandingApprovalScope{Project: &alpha.ID},
			MaxUses:   &max5,
		},
	})
	revoked2 := nodetest.Do[nativeprotocol.StandingApproval](t, owner, protocol.Command{
		Kind: "revoke_standing_approval",
		Data: nativeprotocol.CommandRevokeStandingApprovalPayload{
			ID:               grant2.ID,
			ExpectedRevision: grant2.Revision,
		},
	})
	if revoked2.RevokedAtMs == nil {
		t.Fatalf("revoke_standing_approval did not set RevokedAtMs: %+v", revoked2)
	}
	model.Reset(
		nodetest.Step{
			ID:   "disp-revoked",
			Tool: "dispatch_project_task",
			Arguments: nodetest.Arguments(map[string]any{
				"project": alpha.ID.String(),
				"title":   "Post-revoke task",
				"message": "Must pause because grant was revoked.",
			}),
		},
		nodetest.Step{},
	)
	leadTurn4 := queueLeadMessage(leadTurn0.Session, "Dispatch post-revoke task.")
	var pendingRevoked nativeprotocol.ConversationApproval
	waitP1b(t, 10*time.Second, "pending approval after grant revocation", func() bool {
		var ok bool
		pendingRevoked, ok = findPendingApproval(t, owner, leadTurn0.Session)
		return ok
	})
	nodetest.Command(t, owner, protocol.Command{
		Kind: "resolve_approval",
		Data: protocol.CommandResolveApprovalPayload{
			Session:  leadTurn0.Session,
			Approval: pendingRevoked.ID,
			Decision: protocol.ConversationDecision{Kind: "deny"},
		},
	})
	assistantAwaitTurn(t, owner, leadTurn4, nil)

	// 7. Verify BOTH project_lead session AND dispatched task session usage aggregate under Alpha in UsageDimensionProject!
	var alphaTaskSession protocol.SessionID
	var alphaTaskTurn protocol.TurnID
	waitP1b(t, 10*time.Second, "all dispatched Alpha task sessions to complete", func() bool {
		snap := nodetest.Snapshot(t, owner)
		completedTasks := 0
		for _, s := range snap.Sessions {
			if s.Project != nil && *s.Project == alpha.ID && s.Activity.Run != nil && s.Activity.Run.Status == "completed" {
				completedTasks++
				if alphaTaskSession == (protocol.SessionID{}) {
					alphaTaskSession = s.ID
					alphaTaskTurn = s.Activity.Run.Turn
				}
			}
		}
		return completedTasks >= 2
	})

	recordUsage := func(sess protocol.SessionID, turn protocol.TurnID, at time.Time, input, output, cached, usdMicros uint64) {
		t.Helper()
		ctx := t.Context()
		at = at.UTC()
		createdSec := at.Format("2006-01-02T15:04:05Z")
		created := at.Format(time.RFC3339Nano)
		usageJSON := fmt.Sprintf(
			`{"input":%d,"output":%d,"cache_read":%d,"pricing":{"estimate":{"usd_micros":%d,"responses":1}}}`,
			input, output, cached, usdMicros,
		)
		if err := sdktest.Inspect(owner).Store().Node.Write(ctx, func(db *sql.Conn) error {
			res, err := db.ExecContext(ctx,
				`INSERT INTO agent_events(session,id,turn,body) VALUES(?1,?2,?3,?4)`,
				sess.String(), nativeprotocol.NewRequestID().String(), turn.String(), []byte(`{}`),
			)
			if err != nil {
				return err
			}
			seq, err := res.LastInsertId()
			if err != nil {
				return err
			}
			_, err = db.ExecContext(ctx,
				`INSERT INTO agent_usage_records(sequence,session,turn,created_sec,created,usage,reasoning_streamed) VALUES(?1,?2,?3,?4,?5,?6,0)`,
				seq, sess.String(), turn.String(), createdSec, created, []byte(usageJSON),
			)
			return err
		}); err != nil {
			t.Fatalf("recordUsage: %v", err)
		}
	}

	now := time.Now().UTC()
	// Record usage on Alpha's project_lead session (project=NULL, association=project_lead)
	// AND on Alpha's dispatched child project task session (project=alpha.ID), plus Beta to verify isolation.
	recordUsage(leadTurn0.Session, leadTurn1.ID, now.Add(-2*time.Minute), 1000, 250, 200, 420_000)
	recordUsage(alphaTaskSession, alphaTaskTurn, now.Add(-1*time.Minute), 2000, 500, 300, 830_000)
	recordUsage(betaTurn.Session, betaTurn.ID, now.Add(-30*time.Second), 9999, 9999, 0, 9_990_000)

	usageQuery := nativeprotocol.DefaultUsageQuery()
	usageQuery.StartMs = now.Add(-24 * time.Hour).UnixMilli()
	usageQuery.EndMs = now.Add(24 * time.Hour).UnixMilli()
	usageQuery.Dimension = nativeprotocol.UsageDimensionProject
	usageQuery.Projects = []protocol.ProjectID{alpha.ID}

	report := nodetest.Do[nativeprotocol.UsageReport](t, owner, nodetest.DecodeCommand(t, "read_usage", usageQuery))
	if len(report.Groups) != 1 || report.Groups[0].Key.Kind != "project" {
		t.Fatalf("expected 1 project usage group for Alpha, got %+v", report.Groups)
	}
	var gotProjID protocol.ProjectID
	switch v := report.Groups[0].Key.Data.(type) {
	case protocol.ProjectID:
		gotProjID = v
	case *protocol.ProjectID:
		if v != nil {
			gotProjID = *v
		}
	}
	if gotProjID != alpha.ID {
		t.Fatalf("usage group project = %s, want Alpha (%s)", gotProjID, alpha.ID)
	}
	metrics := report.Groups[0].Metrics
	if metrics.Responses != 2 ||
		metrics.Tokens == nil || metrics.Tokens.Input != 3000 || metrics.Tokens.Output != 750 || metrics.Tokens.CachedInput != 500 ||
		metrics.Cost == nil || metrics.Cost.UsdMicros != 1_250_000 || metrics.Cost.Responses != 2 {
		t.Fatalf("expected combined project_lead + task session usage for Alpha (2 resp, 3000/750/500 tokens, $1.25), got responses=%d tokens=%+v cost=%+v",
			metrics.Responses, metrics.Tokens, metrics.Cost)
	}
}
