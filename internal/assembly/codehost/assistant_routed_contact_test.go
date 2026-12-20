package codehost_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestBotMentionDispatchesExecutorProjectAndReturnsReportToDesktopConversation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	scope := sdktest.NetworkScope{Bind: "127.0.0.1:0"}
	deskModel := nodetest.NewScript(nodetest.Step{})
	const feedback = "Rerun the project checks and include the number that passed."
	const reviewed = "The desktop reviewer accepted the revised check results."
	reviewModel := nodetest.NewScript(
		nodetest.Step{ID: "read-process", Tool: "read_task_session", Arguments: nodetest.Arguments(map[string]any{"item": 1, "limit": 6})},
		nodetest.Step{ID: "initial-report", Tool: "complete_task_pre_review", Arguments: nodetest.Arguments(map[string]any{
			"item": 1, "outcome": "reply", "summary": "Project checks reported without a count.", "owner_ask": "Should the executor report the exact count?",
		})},
		nodetest.Step{},
		nodetest.Step{ID: "review", Tool: "complete_task_pre_review", Arguments: nodetest.Arguments(map[string]any{
			"item": 1, "summary": reviewed, "done": []string{"Checked the revised delivery"}, "owner_ask": "",
		})},
		nodetest.Step{},
	)
	deskPath := filepath.Join(t.TempDir(), "desktop")
	desk := nodetest.Start(t, deskPath, nil, node.Options{Network: &scope, Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		if b.Config.Silent {
			return reviewModel, nil
		}
		return deskModel, nil
	}})
	t.Cleanup(func() { _ = desk.Stop(context.Background()) })
	const firstReport = "Project checked."
	const finalReport = "The executor reran the project checks and all eight passed."
	execModel := nodetest.NewScript(
		nodetest.Step{Text: firstReport},
		nodetest.Step{Text: finalReport},
	)
	executor := nodetest.Start(t, filepath.Join(t.TempDir(), "executor"), execModel, node.Options{Headless: true, Network: &scope, Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = executor.Stop(context.Background()) })
	cfg := nodetest.SessionConfig(t, desk, 200000, protocol.PermissionAsk)
	seedP1bNodeDefaults(t, desk, cfg)
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = nativeprotocol.NewRoleID(), "reviewer", "Reviewer"
	role.Model = &nativeprotocol.RoleModel{Provider: cfg.Provider, Model: cfg.Model}
	role = nodetest.Do[nativeprotocol.RoleProfile](t, desk, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))
	if _, fault := nodetest.Call[nativeprotocol.NativeModuleResult](t, desk, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module: "bot", Scope: nativeprotocol.NativeModuleScopeProfile, Action: "set_permission",
			Input: json.RawMessage(nodetest.Arguments(map[string]any{"target": "role:" + role.ID.String(), "permission": protocol.PermissionFull})()),
		},
	}); fault != nil {
		t.Fatal(fault)
	}
	project := nodetest.Do[protocol.Project](t, executor, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{Name: "Remote review", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()}})
	pairContactExecutor(t, ctx, desk, executor, project.ID, role.Key)
	id := executor.ID()
	dispatch := nodetest.Step{ID: "dispatch", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(map[string]any{"project": project.ID, "message": "Check the project", "title": "Remote review"})}
	deskModel.Reset(dispatch, nodetest.Step{})
	denied := nodetest.Do[protocol.QueuedTurn](t, desk, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"association": map[string]any{"namespace": "sailry-code", "kind": assistant.BotDeskAssociation, "id": role.ID.String()},
		"message":     map[string]any{"text": "Review this project", "attachments": []any{}, "images": []any{}, "references": []map[string]any{{"node": id, "label": "Remote review", "target": map[string]any{"kind": "project_ref", "data": project.ID}}}},
	}))
	didDeny := false
	assistantAwaitTurn(t, desk, denied, func(protocol.ConversationApproval) string { didDeny = true; return "deny" })
	if !didDeny {
		t.Fatal("remote dispatch did not wait for an approval")
	}
	for _, peer := range []*node.Node{desk, executor} {
		if err := sdktest.Inspect(peer).Store().Node.Read(ctx, func(db *sql.Conn) error {
			var records int
			if err := db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM project_task_work)+(SELECT count(*) FROM project_task_routes)").Scan(&records); err != nil {
				return err
			}
			if records != 0 {
				t.Errorf("denied dispatch wrote %d task or route records on %s", records, peer.ID())
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if sessions := nodetest.Snapshot(t, executor).Sessions; len(sessions) != 0 {
		t.Fatalf("denied dispatch created executor sessions: %v", sessions)
	}
	deskModel.Reset(dispatch, nodetest.Step{})
	source := readAssistantSession(t, desk, denied.Session)
	turn := nodetest.Do[protocol.QueuedTurn](t, desk, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: source.ID, ExpectedRevision: source.Revision,
		Message: protocol.ConversationInput{Text: "Start this review", References: []protocol.ConversationReference{{
			Node: &id, Label: "Remote review", Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &project.ID},
		}}},
	}})
	approved := false
	assistantAwaitTurn(t, desk, turn, func(a protocol.ConversationApproval) string { approved = true; return "approve" })
	if !approved {
		_, result := deskModel.Observation("dispatch")
		t.Fatalf("missing dispatch approval: %v", result)
	}
	waitP1b(t, 15*time.Second, "desktop pre-review reads executor history", func() bool {
		result, _ := reviewModel.Observation("read-process")
		return result != ""
	})
	result, _ := reviewModel.Observation("read-process")
	var process struct{ Entries []node.SessionTranscriptEntry }
	if err := json.Unmarshal([]byte(result), &process); err != nil || !slices.ContainsFunc(process.Entries, func(e node.SessionTranscriptEntry) bool {
		return e.Author == "assistant" && e.Text == firstReport
	}) {
		t.Fatalf("desktop pre-review did not read the executor's reply: %s", result)
	}
	for _, call := range []string{"initial-report", "review"} {
		waitP1b(t, 45*time.Second, "desktop owner pre-review tool "+call, func() bool {
			result, _ := reviewModel.Observation(call)
			return result != ""
		})
		result, offered := reviewModel.Observation(call)
		var decision struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal([]byte(result), &decision); err != nil || !decision.OK {
			t.Fatalf("pre-review tool %s returned %s, offered=%v", call, result, offered)
		}
		if call == "initial-report" {
			if slices.Contains(offered, "return_task_for_rework") {
				t.Fatal("background review offered rework")
			}
			card, found, err := assistant.NewStore(deskPath).Item(1)
			if err != nil || !found || !card.NeedsOwnerReview() || card.Delivery != firstReport {
				t.Fatalf("missing first report: %+v %v", card, err)
			}
			if _, fault := nodetest.Call[nativeprotocol.NativeModuleResult](t, desk, protocol.Command{
				Kind: nativeprotocol.CallNativeModule,
				Data: &nativeprotocol.NativeModuleCall{Module: "tasks", Scope: nativeprotocol.NativeModuleScopeProfile, Action: "card_return",
					Input: json.RawMessage(nodetest.Arguments(map[string]any{"item": card.ID, "revision": card.Revision, "note": feedback})())},
			}); fault != nil {
				t.Fatal(fault)
			}
		}
	}
	waitP1b(t, 45*time.Second, "reviewed report in source Bot conversation", func() bool {
		b, err := json.Marshal(readP1bConversation(t, desk, turn.Session))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte("Execution turn status:")) || bytes.Contains(b, []byte(feedback)) {
			t.Fatal("internal pre-review prompt reached the visible Bot conversation")
		}
		return bytes.Contains(b, []byte(reviewed))
	})
	items, err := assistant.NewStore(deskPath).List()
	if err != nil || len(items) != 1 {
		t.Fatalf("desktop record count=%d error=%v", len(items), err)
	}
	item := items[0]
	if item.ExecutionNode != id || item.Delivery != finalReport || item.Status != assistant.Done || item.PreReviewRound != 0 || item.DeliveryVersion != 2 ||
		item.PreReviewStatus != assistant.PreReviewPassed || !strings.Contains(item.PreReviewNote, reviewed) {
		t.Fatalf("desktop record %+v", item)
	}
	execution := readP1bConversation(t, executor, item.Assignment).Page
	if permission := readAssistantSession(t, executor, item.Assignment).Config.Permission; permission != protocol.PermissionFull {
		t.Fatalf("executor permission = %s, want the desktop contact's full permission", permission)
	}
	if len(execution.Runs) != 2 || execution.Runs[0].Turn != item.WorkTurn || execution.Runs[1].Turn != item.WorkDeliveryTurn || item.WorkTurn == item.WorkDeliveryTurn {
		t.Fatalf("expected the original and revised deliveries in execution session %s, got %+v", item.Assignment, execution.Runs)
	}
	var reworkInputs int
	for _, entry := range execution.Entries {
		if entry.Author == "user" && entry.Turn == item.WorkDeliveryTurn {
			parts, err := json.Marshal(entry.Parts)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(parts, []byte(feedback)) {
				reworkInputs++
			}
		}
	}
	if reworkInputs != 1 {
		t.Fatalf("expected one rework request in the executor's second turn, got %d", reworkInputs)
	}
	page := nodetest.Do[struct{ Sessions []protocol.Session }](t, desk, nodetest.DecodeCommand(t, "list_associated_sessions", map[string]any{
		"association": map[string]string{"namespace": "sailry-code", "kind": "owner_pre_review", "id": "role:" + role.ID.String()},
		"limit":       2,
	}))
	if len(page.Sessions) != 1 {
		t.Fatalf("expected one hidden desktop owner discussion, got %d", len(page.Sessions))
	}
	hidden := page.Sessions[0]
	if hidden.ID == turn.Session || !hidden.Config.Silent || hidden.Roles.SelectedRole != role.ID {
		t.Fatalf("pre-review session %s silent=%t role=%s", hidden.ID, hidden.Config.Silent, hidden.Roles.SelectedRole)
	}
	runs := readP1bConversation(t, desk, hidden.ID).Page.Runs
	if len(runs) != 2 {
		t.Fatalf("expected an initial review and one re-review, got %+v", runs)
	}
	for _, run := range runs {
		if run.TurnOrigin == nil || run.TurnOrigin.Module != "tasks" || run.TurnOrigin.Label != "Owner pre-review" {
			t.Fatalf("unexpected hidden review origin %+v", run.TurnOrigin)
		}
	}
}

func TestRoutedBotUsesSourceTurnModelWithoutDefaults(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	scope := sdktest.NetworkScope{Bind: "127.0.0.1:0"}
	deskModel := nodetest.NewScript()
	desk := nodetest.Start(t, filepath.Join(t.TempDir(), "desktop"), deskModel, node.Options{Network: &scope, Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = desk.Stop(context.Background()) })
	const report = "The executor verified the project."
	execModel := nodetest.NewScript(nodetest.Step{Text: report})
	bindings := make(chan sdktest.Binding, 1)
	executor := nodetest.Start(t, filepath.Join(t.TempDir(), "executor"), nil, node.Options{Headless: true, Network: &scope, Assembly: codehost.Assembly(), Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		select {
		case bindings <- b:
		default:
		}
		return execModel, nil
	}})
	t.Cleanup(func() { _ = executor.Stop(context.Background()) })

	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Name, provider.Enabled = protocol.NewProviderID(), "Conversation channel", true
	provider.Api, provider.Authentication, provider.Endpoint = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey, "http://127.0.0.1:1/v1"
	provider.DefaultModel = "channel-default"
	for _, name := range []string{provider.DefaultModel, "selected-in-chat"} {
		m := protocol.DefaultConversationModel()
		m.ID, m.Context, m.Output, m.Tools, m.CustomCapabilities = name, 32000, 8000, true, true
		provider.Models = append(provider.Models, m)
	}
	secret := protocol.NewSecret("fixture")
	provider = nodetest.Do[protocol.ConversationProvider](t, desk, protocol.Command{Kind: "save_provider", Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret}})
	if provider.Credential == nil {
		t.Fatal("desktop provider has no saved grant")
	}
	cfg := protocol.DefaultSessionConfig()
	cfg.Provider, cfg.Model, cfg.Credential = provider.ID, "selected-in-chat", provider.Credential
	cfg.Mode, cfg.Permission = protocol.WorkModeCode, protocol.PermissionFull
	role := nativeprotocol.DefaultRoleProfile()
	role.ID, role.Key, role.Name = nativeprotocol.NewRoleID(), "reviewer", "Reviewer"
	role = nodetest.Do[nativeprotocol.RoleProfile](t, desk, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": role, "expected_revision": 0}))
	if _, fault := nodetest.Call[nativeprotocol.NativeModuleResult](t, desk, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module: "bot", Scope: nativeprotocol.NativeModuleScopeProfile, Action: "set_permission",
			Input: json.RawMessage(nodetest.Arguments(map[string]any{"target": "role:" + role.ID.String(), "permission": protocol.PermissionAsk})()),
		},
	}); fault != nil {
		t.Fatal(fault)
	}
	project := nodetest.Do[protocol.Project](t, executor, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{Name: "Review", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()}})
	pairContactExecutor(t, ctx, desk, executor, project.ID, role.Key)

	deskModel.Reset(nodetest.Step{ID: "dispatch", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(map[string]any{"project": project.ID, "message": "Check the project"})}, nodetest.Step{})
	id := executor.ID()
	turn := nodetest.Do[protocol.QueuedTurn](t, desk, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"config":      cfg,
		"association": map[string]any{"namespace": "sailry-code", "kind": assistant.BotDeskAssociation, "id": role.ID.String()},
		"message": protocol.ConversationInput{Text: "Review this project", References: []protocol.ConversationReference{{
			Node: &id, Label: project.Name, Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: &project.ID},
		}}},
	}))
	approved := false
	assistantAwaitTurn(t, desk, turn, func(protocol.ConversationApproval) string {
		// A selection for the next turn must not change the pending dispatch.
		session := readAssistantSession(t, desk, turn.Session)
		session.Config.Model, session.Config.Permission = provider.DefaultModel, protocol.PermissionAsk
		nodetest.Command(t, desk, nodetest.DecodeCommand(t, "set_session_config", map[string]any{
			"session": session.ID, "expected_revision": session.Revision, "config": session.Config,
		}))
		approved = true
		return "approve"
	})
	result, _ := deskModel.Observation("dispatch")
	var receipt nativeprotocol.ProjectTaskProgress
	if err := json.Unmarshal([]byte(result), &receipt); err != nil || !approved || receipt.Work == nil || receipt.Work.ExecutionNode == nil || *receipt.Work.ExecutionNode != id {
		t.Fatalf("approved=%t, dispatch returned %s", approved, result)
	}
	select {
	case b := <-bindings:
		if b.Session != receipt.Session || b.Config.Model != cfg.Model || b.Provider.ID != provider.ID ||
			b.Config.Credential == nil || b.Config.Credential.Node != id || b.Config.Credential.ID == provider.Credential.ID ||
			b.Secret == nil || b.Secret.Expose() != secret.Expose() || b.Config.Permission != protocol.PermissionAsk {
			t.Fatal("execution did not bind the chat's selected model to the executor's own grant and permissions")
		}
	case <-ctx.Done():
		t.Fatal("executor never started the selected model")
	}
	waitP1b(t, 10*time.Second, "executor delivery", func() bool {
		page := nodetest.Do[nativeprotocol.ProjectTaskWorkPage](t, desk, nodetest.DecodeCommand(t, "list_project_task_work", map[string]any{"task": receipt.Work.ID}))
		return len(page.Tasks) == 1 && page.Tasks[0].Detail == report
	})
	// Without defaults there is no model for a separate pre-review. The
	// executor result must reach the original chat via the direct fallback.
	waitP1b(t, 10*time.Second, "signed fallback report in source Bot conversation", func() bool {
		for _, entry := range readP1bConversation(t, desk, turn.Session).Page.Entries {
			if entry.SpeakerRole == nil || *entry.SpeakerRole != role.ID || entry.Speaker != role.Name {
				continue
			}
			for _, part := range entry.Parts {
				if text, ok := part.Data.(string); ok && part.Kind == "text" && strings.Contains(text, report) {
					return true
				}
			}
		}
		return false
	})
	direct := protocol.NewRequest(desk.ID(), protocol.Command{Kind: "start_project_task", Data: &nativeprotocol.StartProjectTaskInput{
		Project: project.ID, ExecutionNode: &id, Role: &nativeprotocol.RoleReference{ID: role.ID, Revision: role.Revision},
		Message: "An independent board request",
	}})
	if f := nodetest.Dispatch(t, desk, desk.ID(), direct).Fault; f == nil || f.Code != protocol.ErrorCodeNotConfigured {
		t.Fatalf("a direct board request unexpectedly inherited a conversation model: %v", f)
	}
}

func pairContactExecutor(t *testing.T, ctx context.Context, desk, executor *node.Node, project protocol.ProjectID, roleKey string) {
	t.Helper()
	invite, err := desk.Link().InviteForRole(ctx, "executor")
	if err != nil {
		t.Fatal(err)
	}
	defer invite.Close()
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/codes/redeem" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ticket": invite.Ticket(), "expires_at_ms": invite.ExpiresAtMS()})
	}))
	defer relay.Close()
	if _, err = executor.Link().PairPINForRole(ctx, relay.URL, "123456", new(sdktest.PairingClaim), "executor"); err != nil {
		t.Fatal(err)
	}
	if err = invite.Paired(ctx); err != nil {
		t.Fatal(err)
	}
	deadline, _ := ctx.Deadline()
	waitP1b(t, time.Until(deadline), "project projection", func() bool {
		out := nodetest.Command(t, desk, protocol.Command{Kind: "read_resource_catalog"})
		body, _ := json.Marshal(out.Data)
		return bytes.Contains(body, []byte(project.String()))
	})
	addr, err := executor.Link().Address(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitP1b(t, time.Until(deadline), "synchronized role", func() bool {
		request := protocol.NewRequest(executor.ID(), protocol.Command{Kind: "list_roles"})
		a, err := desk.Link().Remote(addr).Dispatch(ctx, request)
		if err != nil {
			return false
		}
		select {
		case response, ok := <-a.Completion:
			if !ok || response.Fault != nil {
				return false
			}
			roles, _ := nodetest.Payload[[]nativeprotocol.RoleProfile](response.Output.Data)
			for _, role := range roles {
				if role.Key == roleKey {
					return true
				}
			}
			return false
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return false
		}
	})
}
