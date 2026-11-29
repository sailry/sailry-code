package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistantnode "github.com/sailry/sailry-code/modules/code/assistant/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type recordingChannelAdapter struct {
	provider string
	mu       sync.Mutex
	events   []nativeprotocol.TaskFeedbackEvent
}

func (a *recordingChannelAdapter) Provider() string { return a.provider }

func (a *recordingChannelAdapter) EmitTaskFeedback(_ context.Context, event nativeprotocol.TaskFeedbackEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
	return nil
}

func (a *recordingChannelAdapter) Events() []nativeprotocol.TaskFeedbackEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]nativeprotocol.TaskFeedbackEvent(nil), a.events...)
}

func assemblyWithAdapter(adapter node.ChannelAdapter) node.Assembly {
	asm := codehost.Assembly()
	for i, mod := range asm.Modules {
		if mod.ID() == "assistant" {
			asm.Modules[i] = assistantnode.ModuleWithAdapters(adapter)
			break
		}
	}
	return asm
}

type promptCapturingModel struct {
	*nodetest.Script
	mu      sync.Mutex
	prompts []string
}

func (m *promptCapturingModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	var b strings.Builder
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			if txt, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok {
				b.WriteString(txt.Text)
				b.WriteByte('\n')
			}
		}
	}
	m.mu.Lock()
	m.prompts = append(m.prompts, b.String())
	m.mu.Unlock()
	return m.Script.Stream(ctx, call)
}

func (m *promptCapturingModel) Prompts() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.prompts...)
}

func callAssistantBoard[T any](t *testing.T, owner *node.Node, action string, project protocol.ProjectID, payload any) (T, *protocol.Fault) {
	t.Helper()
	var input json.RawMessage
	if payload != nil {
		var err error
		input, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		input = json.RawMessage(`{}`)
	}
	res, fault := nodetest.Call[nativeprotocol.NativeModuleResult](t, owner, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module:    "assistant",
			Scope:     nativeprotocol.NativeModuleScopeProfile,
			ProjectID: project,
			Action:    action,
			Input:     input,
		},
	})
	var zero T
	if fault != nil {
		return zero, fault
	}
	var out T
	if err := json.Unmarshal(res.Output, &out); err != nil {
		t.Fatalf("decode %s output %s: %v", action, string(res.Output), err)
	}
	return out, nil
}

// saveAssistantBot creates a Bot through bot_save; project leads are Bots.
func saveAssistantBot(t *testing.T, owner *node.Node, name string) assistant.Bot {
	t.Helper()
	bot, fault := callAssistantBoard[assistant.Bot](t, owner, "bot_save", protocol.ProjectID{}, map[string]any{
		"bot": assistant.Bot{Name: name}, "expected_revision": 0,
	})
	if fault != nil {
		t.Fatalf("bot_save %q failed: %+v", name, fault)
	}
	return bot
}

func TestAssistantDispatchExistingManualCardAndReportNotifications(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	feishu := &recordingChannelAdapter{provider: "feishu"}
	bot := nodetest.NewScript()
	worker1 := nodetest.NewScript(
		nodetest.Step{ID: "rep-need", Tool: "report_project_task", Arguments: nodetest.Arguments(map[string]any{
			"state": "needs_input", "detail": "Should we migrate legacy rows?",
		})},
		nodetest.Step{ID: "rep-submit", Tool: "report_project_task", Arguments: nodetest.Arguments(map[string]any{
			"state": "submitted", "detail": "Migration ready and tests pass.",
		})},
		nodetest.Step{},
	)
	worker2 := nodetest.NewScript(
		nodetest.Step{ID: "rep-late", Tool: "report_project_task", Arguments: nodetest.Arguments(map[string]any{
			"state": "submitted", "detail": "Late follow-up patch after manual Done.",
		})},
		nodetest.Step{},
	)
	models := []fantasy.LanguageModel{bot, worker1, worker2}
	bindings := make(map[protocol.SessionID]fantasy.LanguageModel)
	var mu sync.Mutex
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: assemblyWithAdapter(feishu),
		Model: func(_ context.Context, binding sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if m, ok := bindings[binding.Session]; ok {
				return m, nil
			}
			if len(bindings) >= len(models) {
				return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unexpected model session"}
			}
			m := models[len(bindings)]
			bindings[binding.Session] = m
			return m, nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	project := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Billing", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	// Manually create a board card WITHOUT any work_id and reassign its owner
	// before Bot dispatches it (verifying pre-start Reassign never fences reports).
	board := assistant.NewStore(profile)
	manualCard, err := board.Create(assistant.Draft{
		Node:        owner.ID(),
		Project:     project.ID,
		Title:       "Migrate billing table",
		Description: "Add backfill index safely.",
		Owner:       "self",
	})
	if err != nil {
		t.Fatal(err)
	}
	if manualCard.WorkID != (protocol.RequestID{}) {
		t.Fatalf("expected manual card without work_id, got %s", manualCard.WorkID)
	}
	manualCard, err = board.Reassign(manualCard.ID, manualCard.Revision, "")
	if err != nil {
		t.Fatal(err)
	}

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode
	bot.Reset(nodetest.Step{})
	discussion := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Bot discussion", "config": config, "use_explicit_config": true, "execution": "model",
		"message":     protocol.ConversationInput{Text: "Let's plan Billing tasks."},
		"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
	}))
	assistantAwaitTurn(t, owner, discussion, nil)

	// 1. Denied dispatch by (item, revision) must leave the manual card untouched.
	dispatchArgs := map[string]any{
		"project":  project.ID,
		"item":     manualCard.ID,
		"revision": manualCard.Revision,
		"title":    manualCard.Title,
		"message":  "Execute the billing table migration and report status.",
	}
	bot.Reset(nodetest.Step{ID: "deny-card-start", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(dispatchArgs)}, nodetest.Step{})
	deniedTurn := submitAssistantTurn(t, owner, discussion.Session, "Start #T-1.")
	assistantAwaitTurn(t, owner, deniedTurn, func(a protocol.ConversationApproval) string { return "deny" })
	items, err := board.List()
	if err != nil || len(items) != 1 || items[0].WorkID != (protocol.RequestID{}) || items[0].Assignment != (protocol.SessionID{}) || items[0].Status != assistant.Todo {
		t.Fatalf("denied dispatch mutated manual card or created duplicate: %+v, %v", items, err)
	}

	// 2. Approved dispatch by (item, revision) binds WorkID + Assignment onto #T-1 with zero duplicates.
	bot.Reset(nodetest.Step{ID: "approve-card-start", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(dispatchArgs)}, nodetest.Step{})
	approvedTurn := submitAssistantTurn(t, owner, discussion.Session, "Approve starting #T-1.")
	assistantAwaitTurn(t, owner, approvedTurn, func(a protocol.ConversationApproval) string { return "approve" })
	started := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, approvedTurn, "approve-card-start", dispatchProjectTask)

	// Wait for worker1 to complete both report_project_task calls (needs_input + submitted).
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: started.Turn, Session: started.Session}, nil)

	items, err = board.List()
	if err != nil || len(items) != 1 {
		t.Fatalf("expected exactly 1 board card (no duplicate), got len=%d err=%v: %+v", len(items), err, items)
	}
	card1 := items[0]
	if card1.ID != manualCard.ID || card1.WorkID == (protocol.RequestID{}) || card1.Assignment != started.Session {
		t.Fatalf("manual card was not bound in place: %+v", card1)
	}
	if card1.Status != assistant.InReview || card1.Delivery != "Migration ready and tests pass." {
		t.Fatalf("headless Node board observer did not reconcile submitted report onto #T-1: %+v", card1)
	}

	// Verify durable Node notifications for needs_input ("Waiting for reply") and submitted ("Ready for review").
	snap := nodetest.Snapshot(t, owner)
	var sawNeedsInput, sawSubmitted bool
	for _, notice := range snap.Notifications {
		if notice.Content.Session == nil || *notice.Content.Session != started.Session || notice.Content.Presentation == nil {
			continue
		}
		switch notice.Content.Presentation.Heading {
		case "Waiting for reply":
			if notice.Content.Presentation.Locales["zh-CN"] == "等你回复" && strings.Contains(notice.Content.Message, "migrate legacy rows") {
				sawNeedsInput = true
			}
		case "Ready for review":
			if notice.Content.Presentation.Locales["zh-CN"] == "待你验收" && strings.Contains(notice.Content.Message, "Migration ready") {
				sawSubmitted = true
			}
		}
	}
	if !sawNeedsInput || !sawSubmitted {
		t.Fatalf("missing durable task report notifications (needsInput=%v submitted=%v): %+v", sawNeedsInput, sawSubmitted, snap.Notifications)
	}

	// Verify external ChannelAdapter received started, needs_input, and delivered events.
	var sawChStarted, sawChNeedsInput, sawChDelivered bool
	for _, ev := range feishu.Events() {
		if ev.Item != card1.ID {
			continue
		}
		switch ev.Kind {
		case nativeprotocol.TaskFeedbackStarted:
			sawChStarted = true
		case nativeprotocol.TaskFeedbackNeedsInput:
			sawChNeedsInput = true
		case nativeprotocol.TaskFeedbackDelivered:
			sawChDelivered = true
		}
	}
	if !sawChStarted || !sawChNeedsInput || !sawChDelivered {
		t.Fatalf("channel adapter missed lifecycle events (started=%v needsInput=%v delivered=%v): %+v", sawChStarted, sawChNeedsInput, sawChDelivered, feishu.Events())
	}

	// 3. Late delivery after manual Done: create #T-2, start it, manually move to Done BEFORE worker2 submits.
	card2, err := board.Create(assistant.Draft{
		Node: owner.ID(), Project: project.ID, Title: "Manual close test", Description: "Verify late delivery.",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Hold worker2 until we manually move #T-2 to Done by gating its start or simply running a second turn on worker2!
	// Let's bind card2 with worker2 reporting after we move card2 to Done via a second turn on worker2.
	gate := make(chan struct{})
	worker2Model := &gatedModel{LanguageModel: worker2, gate: gate}
	mu.Lock()
	models[2] = worker2Model
	mu.Unlock()

	bot.Reset(nodetest.Step{ID: "start-card-2", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(map[string]any{
		"project": project.ID, "item": card2.ID, "revision": card2.Revision, "title": card2.Title, "message": "Produce a follow-up patch.",
	})}, nodetest.Step{})
	turn2 := submitAssistantTurn(t, owner, discussion.Session, "Start #T-2.")
	assistantAwaitTurn(t, owner, turn2, func(a protocol.ConversationApproval) string { return "approve" })
	started2 := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, turn2, "start-card-2", dispatchProjectTask)

	// Manually move #T-2 to Done via Node-canonical BoardService BEFORE worker2 reports submitted.
	cur2, ok, err := board.Item(card2.ID)
	if err != nil || !ok {
		t.Fatalf("read card2: ok=%v err=%v", ok, err)
	}
	moved2, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", project.ID, map[string]any{
		"item": cur2.ID, "revision": cur2.Revision, "status": assistant.Done,
	})
	if fault != nil || moved2.Status != assistant.Done {
		t.Fatalf("manual move to Done failed: item=%+v fault=%+v", moved2, fault)
	}

	// Release worker2 to report submitted -> must keep Done and record PendingDelivery + late_delivery channel event.
	close(gate)
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: started2.Turn, Session: started2.Session}, nil)

	after2, ok, err := board.Item(card2.ID)
	if err != nil || !ok {
		t.Fatalf("read card2 after late delivery: ok=%v err=%v", ok, err)
	}
	if after2.Status != assistant.Done || after2.PendingDelivery != "Late follow-up patch after manual Done." {
		t.Fatalf("late delivery after manual Done did not preserve Done + PendingDelivery: %+v", after2)
	}
	var sawLateDelivery bool
	for _, ev := range feishu.Events() {
		if ev.Item == card2.ID && ev.Kind == nativeprotocol.TaskFeedbackLateDelivery {
			sawLateDelivery = true
		}
	}
	if !sawLateDelivery {
		t.Fatalf("channel adapter did not receive TaskFeedbackLateDelivery: %+v", feishu.Events())
	}
	// Verify durable Node notification for late delivery after manual Done uses the exact late-delivery heading.
	snap2 := nodetest.Snapshot(t, owner)
	var sawLateNotice bool
	for _, notice := range snap2.Notifications {
		if notice.Content.Session == nil || *notice.Content.Session != started2.Session || notice.Content.Presentation == nil {
			continue
		}
		if notice.Content.Presentation.Heading == "New delivery, not yet accepted" &&
			notice.Content.Presentation.Locales["zh-CN"] == "有新交付，尚未验收" &&
			strings.Contains(notice.Content.Message, "Late follow-up patch") {
			sawLateNotice = true
		}
	}
	if !sawLateNotice {
		t.Fatalf("missing durable late-delivery notification after manual Done: %+v", snap2.Notifications)
	}
}

type gatedModel struct {
	fantasy.LanguageModel
	gate <-chan struct{}
}

func (g *gatedModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return g.LanguageModel.Stream(ctx, call)
}

func TestAssistantOwnerAwarenessContextWithoutAutoDispatch(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	captured := &promptCapturingModel{Script: nodetest.NewScript(nodetest.Step{})}
	owner := nodetest.Start(t, profile, captured, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	authProj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Visible API", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	hiddenProj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Secret Vault", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	roleID := protocol.NewRoleID()
	nodetest.Command(t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id":           roleID,
			"revision":     0,
			"key":          "backend-lead",
			"name":         "Backend Lead",
			"description":  "Owns backend services",
			"read_only":    false,
			"skills":       []string{},
			"instructions": "Be factual and concise.",
		},
	}))
	ownerKey := "role:" + roleID.String()

	board := assistant.NewStore(profile)
	visibleCard, err := board.Create(assistant.Draft{
		Node: owner.ID(), Project: authProj.ID, Title: "Audit auth middleware", Owner: ownerKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.Create(assistant.Draft{
		Node: owner.ID(), Project: hiddenProj.ID, Title: "Rotate master secret", Owner: ownerKey,
	}); err != nil {
		t.Fatal(err)
	}

	// Revoke current user's access to hiddenProj.
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		otherUser, err := sdktest.CreateUser(t.Context(), db, "Other Owner")
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(), "UPDATE projects SET owner=?1, visibility='private' WHERE id=?2", otherUser.ID.String(), hiddenProj.ID.String())
		return err
	}); err != nil {
		t.Fatal(err)
	}

	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	config.Mode = protocol.WorkModeCode
	turn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"title": "Backend Lead chat", "config": config, "use_explicit_config": true,
		"execution": "team", "role": map[string]any{"id": roleID, "revision": 1},
		"message":     protocol.ConversationInput{Text: "What tasks are currently assigned to you?"},
		"association": map[string]any{"namespace": "sailry-code", "kind": "assistant", "id": ownerKey},
	}))
	assistantAwaitTurn(t, owner, turn, nil)

	prompts := captured.Prompts()
	if len(prompts) == 0 {
		t.Fatal("expected captured model prompt")
	}
	joined := strings.Join(prompts, "\n")
	if !strings.Contains(joined, "#T-1") || !strings.Contains(joined, visibleCard.Title) || !strings.Contains(joined, "Visible API") || !strings.Contains(joined, "not started") {
		t.Fatalf("assigned owner context missing visible task details: %s", joined)
	}
	if strings.Contains(joined, "Secret Vault") || strings.Contains(joined, "Rotate master secret") {
		t.Fatalf("assigned owner context leaked unauthorized project task: %s", joined)
	}
	if sessions := nodetest.Snapshot(t, owner).Sessions; len(sessions) != 1 {
		t.Fatalf("read-only owner awareness started an execution session: count=%d", len(sessions))
	}
}

func TestAssistantNodeCanonicalBoardServiceAndExternalChannels(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	feishu := &recordingChannelAdapter{provider: "feishu"}
	owner := nodetest.Start(t, profile, nodetest.NewScript(), node.Options{Assembly: assemblyWithAdapter(feishu)})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	// Connect a local Client to observe ProjectTaskWorkCursor invalidation from BoardService mutations.
	cli := sdktest.NewLocalClient(owner)
	t.Cleanup(func() { _ = cli.Close() })
	waitCtx, cancel := context.WithTimeout(t.Context(), nodetest.Wait)
	defer cancel()
	if err := cli.Start(waitCtx); err != nil {
		t.Fatal(err)
	}
	deadlineConnect := time.Now().Add(3 * time.Second)
	for !cli.Connected() && time.Now().Before(deadlineConnect) {
		time.Sleep(15 * time.Millisecond)
	}
	if !cli.Connected() {
		t.Fatal("local client did not connect")
	}
	initialCursor := cli.Snapshot().ProjectTaskWorkCursor

	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Mobile App", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	privateProj := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Private Ops", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})

	// 1. Projectless card creation with reserved acceptor and Feishu external_refs.
	extRef := nativeprotocol.ExternalRef{
		Provider: "feishu",
		Kind:     "chat",
		ID:       "oc_team_room",
		Key:      "om_root_1",
		URL:      "https://open.feishu.cn/document/thread/om_root_1",
	}
	created, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", protocol.ProjectID{}, map[string]any{
		"title":         "Sync release notes to Feishu",
		"owner":         "self",
		"acceptor":      "user:local",
		"external_refs": []nativeprotocol.ExternalRef{extRef},
	})
	if fault != nil {
		t.Fatalf("card_create failed: %+v", fault)
	}
	if created.ID != 1 || created.CreatedBy == "" || created.Acceptor != "user:local" ||
		created.ExternalRefs.Len() != 1 || created.ExternalRefs.At(0) != extRef {
		t.Fatalf("unexpected created card: %+v", created)
	}

	// Confirm ProjectTaskWorkCursor advanced on the connected Client.
	deadline := time.Now().Add(3 * time.Second)
	for cli.Snapshot().ProjectTaskWorkCursor <= initialCursor && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if cli.Snapshot().ProjectTaskWorkCursor <= initialCursor {
		t.Fatalf("ProjectTaskWorkCursor did not advance after BoardService mutation: before=%d after=%d", initialCursor, cli.Snapshot().ProjectTaskWorkCursor)
	}

	// 2. Claim projectless card into project (cross-project transition uses profile scope with zero outer ProjectID),
	// move to InReview (must NOT emit fake delivery), deliver, return, re-deliver, accept, attach GitHub issue ref.
	claimed, fault := callAssistantBoard[assistant.Item](t, owner, "card_claim", protocol.ProjectID{}, map[string]any{
		"item": created.ID, "revision": created.Revision, "project": proj.ID,
	})
	if fault != nil || claimed.Project != proj.ID || claimed.Status != assistant.InProgress {
		t.Fatalf("card_claim failed: item=%+v fault=%+v", claimed, fault)
	}

	movedReview, fault := callAssistantBoard[assistant.Item](t, owner, "card_move", proj.ID, map[string]any{
		"item": claimed.ID, "revision": claimed.Revision, "status": assistant.InReview,
	})
	if fault != nil || movedReview.Status != assistant.InReview {
		t.Fatalf("card_move failed: item=%+v fault=%+v", movedReview, fault)
	}
	for _, ev := range feishu.Events() {
		if ev.Kind == nativeprotocol.TaskFeedbackDelivered {
			t.Fatalf("manual move to InReview falsely emitted delivered event: %+v", ev)
		}
	}

	delivered, fault := callAssistantBoard[assistant.Item](t, owner, "card_deliver", proj.ID, map[string]any{
		"item": movedReview.ID, "revision": movedReview.Revision, "text": "Release notes drafted.",
	})
	if fault != nil || delivered.Delivery != "Release notes drafted." {
		t.Fatalf("card_deliver failed: item=%+v fault=%+v", delivered, fault)
	}

	returned, fault := callAssistantBoard[assistant.Item](t, owner, "card_return", proj.ID, map[string]any{
		"item": delivered.ID, "revision": delivered.Revision, "note": "Add Android section.",
	})
	if fault != nil || returned.Status != assistant.InProgress || returned.ReviewNote != "Add Android section." {
		t.Fatalf("card_return failed: item=%+v fault=%+v", returned, fault)
	}

	delivered2, fault := callAssistantBoard[assistant.Item](t, owner, "card_deliver", proj.ID, map[string]any{
		"item": returned.ID, "revision": returned.Revision, "text": "Added Android section.",
	})
	if fault != nil {
		t.Fatalf("second card_deliver failed: %+v", fault)
	}

	accepted, fault := callAssistantBoard[assistant.Item](t, owner, "card_accept", proj.ID, map[string]any{
		"item": delivered2.ID, "revision": delivered2.Revision, "note": "Looks good.",
	})
	if fault != nil || accepted.Status != assistant.Done {
		t.Fatalf("card_accept failed: item=%+v fault=%+v", accepted, fault)
	}

	ghRef := nativeprotocol.ExternalRef{Provider: "github", Kind: "issue", ID: "sailry/sailry-code#42", URL: "https://github.com/sailry/sailry-code/issues/42"}
	linked, fault := callAssistantBoard[assistant.Item](t, owner, "card_attach_external_ref", proj.ID, map[string]any{
		"item": accepted.ID, "revision": accepted.Revision, "ref": ghRef,
	})
	if fault != nil || linked.ExternalRefs.Len() != 2 || linked.ExternalRefs.At(0) != extRef || linked.ExternalRefs.At(1) != ghRef {
		t.Fatalf("card_attach_external_ref did not preserve multi-refs: item=%+v fault=%+v", linked, fault)
	}

	// Verify outer call.ProjectID scope confinement and catalog owner validation.
	if _, mismatchFault := callAssistantBoard[assistant.Item](t, owner, "card_create", proj.ID, map[string]any{
		"title": "Cross-project mismatch", "project": privateProj.ID,
	}); mismatchFault == nil || mismatchFault.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("mismatched call.ProjectID vs req.Project was not rejected: %+v", mismatchFault)
	}
	if _, bogusOwnerFault := callAssistantBoard[assistant.Item](t, owner, "card_reassign", proj.ID, map[string]any{
		"item": linked.ID, "revision": linked.Revision, "owner": "role:00000000-0000-0000-0000-000000000099",
	}); bogusOwnerFault == nil || bogusOwnerFault.Code != protocol.ErrorCodeInvalidRequest {
		t.Fatalf("unknown catalog role owner was not rejected: %+v", bogusOwnerFault)
	}

	history, fault := callAssistantBoard[struct {
		Records []assistant.TaskRecord `json:"records"`
	}](t, owner, "board_history", proj.ID, map[string]any{"item": linked.ID})
	if fault != nil || len(history.Records) < 5 {
		t.Fatalf("board_history failed: records=%d fault=%+v", len(history.Records), fault)
	}

	// Verify channel adapter received assigned, delivered, returned, accepted with external refs preserved on first event.
	events := feishu.Events()
	seenKinds := make(map[nativeprotocol.TaskFeedbackKind]int)
	for _, ev := range events {
		seenKinds[ev.Kind]++
	}
	if seenKinds[nativeprotocol.TaskFeedbackAssigned] < 1 || seenKinds[nativeprotocol.TaskFeedbackDelivered] != 2 ||
		seenKinds[nativeprotocol.TaskFeedbackReturned] != 1 || seenKinds[nativeprotocol.TaskFeedbackAccepted] != 1 {
		t.Fatalf("unexpected channel feedback counts: %+v (events=%+v)", seenKinds, events)
	}
	if len(events[0].ExternalRefs) != 1 || events[0].ExternalRefs[0] != extRef {
		t.Fatalf("first feedback event did not preserve external_ref: %+v", events[0])
	}

	// 3. Project authorization isolation on BoardService.
	privCard, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", privateProj.ID, map[string]any{
		"title": "Private ops card", "project": privateProj.ID,
	})
	if fault != nil {
		t.Fatalf("create private card failed: %+v", fault)
	}
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		otherUser, err := sdktest.CreateUser(t.Context(), db, "Ops Owner")
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(), "UPDATE projects SET owner=?1, visibility='private' WHERE id=?2", otherUser.ID.String(), privateProj.ID.String())
		return err
	}); err != nil {
		t.Fatal(err)
	}

	listed, fault := callAssistantBoard[struct {
		Items  []assistant.Item  `json:"items"`
		Groups []assistant.Group `json:"groups"`
	}](t, owner, "board_list", protocol.ProjectID{}, nil)
	if fault != nil || len(listed.Items) != 1 || listed.Items[0].ID != linked.ID {
		t.Fatalf("board_list leaked unauthorized project card: items=%+v fault=%+v", listed.Items, fault)
	}
	if _, fault := callAssistantBoard[assistant.Item](t, owner, "card_reassign", protocol.ProjectID{}, map[string]any{
		"item": privCard.ID, "revision": privCard.Revision, "owner": "self",
	}); fault == nil || fault.Code != protocol.ErrorCodePermissionDenied {
		t.Fatalf("unauthorized card_reassign was not rejected: %+v", fault)
	}

	// 4. Modules without a profile-scoped ModuleService MUST still fail closed on Scope="profile".
	_, gitFault := nodetest.Call[nativeprotocol.NativeModuleResult](t, owner, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module: "git",
			Scope:  nativeprotocol.NativeModuleScopeProfile,
			Action: "status",
			Input:  json.RawMessage(`{}`),
		},
	})
	if gitFault == nil || (gitFault.Code != protocol.ErrorCodePermissionDenied && gitFault.Code != protocol.ErrorCodeNotConfigured) {
		t.Fatalf("non-profile module allowed profile scope: %+v", gitFault)
	}
}
