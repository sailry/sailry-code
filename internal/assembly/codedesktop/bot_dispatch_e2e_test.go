package codedesktop_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	native "github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
)

type e2eRecordedCall struct {
	Session       protocol.SessionID
	Discussion    bool
	ProviderID    protocol.ProviderID
	ProviderName  string
	Model         string
	Mode          protocol.WorkMode
	Permission    protocol.Permission
	HasCredential bool
	PromptText    string
	Tools         []string
}

type e2eModelHandler func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart

type e2eModelRouter struct {
	mu      sync.Mutex
	calls   []e2eRecordedCall
	handler e2eModelHandler
}

func (r *e2eModelRouter) Open(_ context.Context, binding sdktest.Binding) (fantasy.LanguageModel, error) {
	// The board can show Done before the review turn consumes its tool
	// result. Keep that turn on its script when the next scenario starts.
	r.mu.Lock()
	defer r.mu.Unlock()
	return &e2eBoundModel{router: r, binding: binding, handler: r.handler}, nil
}

func (r *e2eModelRouter) Calls() []e2eRecordedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]e2eRecordedCall, len(r.calls))
	copy(out, r.calls)
	return out
}

func (r *e2eModelRouter) SetHandler(fn e2eModelHandler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handler = fn
}

type e2eBoundModel struct {
	fantasy.LanguageModel
	router  *e2eModelRouter
	binding sdktest.Binding
	handler e2eModelHandler
}

func flattenFantasyPrompt(prompt fantasy.Prompt) string {
	var b strings.Builder
	for _, msg := range prompt {
		for _, part := range msg.Content {
			if tp, ok := fantasy.AsMessagePart[fantasy.TextPart](part); ok {
				b.WriteString(tp.Text)
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}

func (m *e2eBoundModel) Stream(_ context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	promptText := flattenFantasyPrompt(call.Prompt)
	tools := make([]string, 0, len(call.Tools))
	for _, tl := range call.Tools {
		tools = append(tools, tl.GetName())
	}
	rec := e2eRecordedCall{
		Session:       m.binding.Session,
		Discussion:    m.binding.Discussion,
		ProviderID:    m.binding.Provider.ID,
		ProviderName:  m.binding.Provider.Name,
		Model:         m.binding.Config.Model,
		Mode:          m.binding.Config.Mode,
		Permission:    m.binding.Config.Permission,
		HasCredential: m.binding.Provider.Credential != nil || m.binding.Secret != nil,
		PromptText:    promptText,
		Tools:         tools,
	}
	m.router.mu.Lock()
	m.router.calls = append(m.router.calls, rec)
	m.router.mu.Unlock()

	var parts []fantasy.StreamPart
	if m.handler != nil {
		parts = m.handler(m.binding, call, promptText)
	}
	if len(parts) == 0 {
		parts = []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "ans", Delta: "Done."}}
	}
	return func(yield func(fantasy.StreamPart) bool) {
		for _, p := range parts {
			if !yield(p) {
				return
			}
		}
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeFinish, FinishReason: fantasy.FinishReasonStop})
	}, nil
}

func hasToolResult(call fantasy.Call, callID string) bool {
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			if tr, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](part); ok && tr.ToolCallID == callID {
				return true
			}
		}
	}
	return false
}

func e2eSaveProvider(t *testing.T, node *native.Node, name, modelID string, ctxSize uint32, enabled bool) protocol.ConversationProvider {
	t.Helper()
	p := protocol.DefaultConversationProvider()
	p.ID = protocol.NewProviderID()
	p.Name = name
	p.Api = protocol.ConversationModelApi("responses")
	p.Authentication = protocol.AuthenticationApiKey
	p.Endpoint = "https://" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + ".fixture.invalid/v1"
	p.Enabled = enabled
	m := protocol.DefaultConversationModel()
	m.ID, m.Context, m.Output, m.Tools = modelID, ctxSize, 16384, true
	p.Models = []protocol.ConversationModel{m}
	p.DefaultModel = modelID
	secret := protocol.NewSecret("fixture-key-" + name)
	out := nodetest.Command(t, node, protocol.Command{
		Kind: "save_provider",
		Data: &protocol.CommandSaveProviderPayload{Provider: p, Secret: &secret},
	})
	saved, ok := nodetest.Payload[protocol.ConversationProvider](out.Data)
	if !ok {
		t.Fatalf("save_provider(%s) returned %T", name, out.Data)
	}
	return saved
}

func e2eSaveRole(t *testing.T, node *native.Node, key, name string, readOnly bool, model *protocol.RoleModel) protocol.RoleProfile {
	t.Helper()
	r := protocol.DefaultRoleProfile()
	r.ID = protocol.NewRoleID()
	r.Key = key
	r.Name = name
	r.Description = name + " specialist"
	r.ReadOnly = readOnly
	r.Model = model
	out := nodetest.Command(t, node, protocol.Command{
		Kind: "put_role",
		Data: protocol.CommandPutRolePayload{Role: r},
	})
	saved, ok := nodetest.Payload[protocol.RoleProfile](out.Data)
	if !ok {
		t.Fatalf("save_role(%s) returned %T", key, out.Data)
	}
	return saved
}

func e2eSaveTeam(t *testing.T, node *native.Node, team protocol.TeamProfile, expectedRev uint64) protocol.TeamProfile {
	t.Helper()
	out := nodetest.Command(t, node, protocol.Command{
		Kind: "put_team",
		Data: protocol.CommandPutTeamPayload{Team: team, ExpectedRevision: expectedRev},
	})
	saved, ok := nodetest.Payload[protocol.TeamProfile](out.Data)
	if !ok {
		t.Fatalf("save_team(%s) returned %T", team.Key, out.Data)
	}
	return saved
}

func e2eAwait(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for: %s", timeout, desc)
}

func hasTool(call fantasy.Call, name string) bool {
	for _, tl := range call.Tools {
		if tl.GetName() == name {
			return true
		}
	}
	return false
}

func e2eInitGitProject(t *testing.T, node *native.Node) protocol.Project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Fixture",
			"GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture",
			"GIT_COMMITTER_EMAIL=fixture@example.invalid",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# E2E Fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "initial")

	draft := protocol.ProjectsDraft{
		Name:       "E2E Repo",
		Path:       dir,
		Source:     protocol.ProjectsSource{Kind: "local"},
		Appearance: protocol.ProjectsAppearance{Icon: "folder", Color: "none"},
	}
	out := nodetest.Command(t, node, protocol.Command{Kind: "create_project", Data: draft})
	proj, ok := nodetest.Payload[protocol.Project](out.Data)
	if !ok {
		t.Fatalf("create_project returned %T", out.Data)
	}
	return proj
}

func e2eSessionIdle(t *testing.T, node *native.Node, sessionID protocol.SessionID) bool {
	t.Helper()
	snap := nodetest.Snapshot(t, node)
	for _, s := range snap.Sessions {
		if s.ID == sessionID {
			if s.Activity.Queued > 0 {
				return false
			}
			if s.Activity.Run == nil {
				return true
			}
			st := s.Activity.Run.Status
			return st != protocol.ConversationStatusQueued && st != protocol.ConversationStatusRunning
		}
	}
	return true
}

func e2eSubmitTask(t *testing.T, node *native.Node, sessionID protocol.SessionID, msg protocol.ConversationInput) {
	t.Helper()
	nodetest.Command(t, node, nodetest.DecodeCommand(t, "submit_task", map[string]any{
		"session": sessionID,
		"message": msg,
	}))
}

func e2eSetContactPermission(t *testing.T, node *native.Node, contactKey string, perm protocol.Permission) {
	t.Helper()
	args, _ := json.Marshal(map[string]any{
		"target":     contactKey,
		"permission": string(perm),
	})
	nodetest.Command(t, node, protocol.Command{
		Kind: "call_native_module",
		Data: &protocol.NativeModuleCall{
			Module: bot.ModuleID,
			Scope:  protocol.NativeModuleScopeProfile,
			Action: "set_permission",
			Input:  args,
		},
	})
}

func e2eListBoardItems(t *testing.T, profile string, projectID protocol.ProjectID) []workitems.Item {
	t.Helper()
	store := workitems.NewStore(profile)
	all, err := store.List()
	if err != nil {
		t.Fatalf("board store List: %v", err)
	}
	var out []workitems.Item
	for _, it := range all {
		if it.Project == projectID {
			out = append(out, it)
		}
	}
	return out
}

// TestBotDispatchEndToEndRealNodeAndModelInheritance runs a 100% real Node
// (codehost.Assembly + real Turso DB + real API-key Credentials on 3 distinct
// providers, zero mocked Host/Store) mirroring the production multi-provider
// Bot/Group topology and verifying all critical dispatch & inheritance paths.
func TestBotDispatchEndToEndRealNodeAndModelInheritance(t *testing.T) {
	t.Parallel()
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range bi.Deps {
			if dep.Path == "github.com/sailry/sailry-harness" && dep.Version == "v0.4.1" && dep.Replace == nil {
				t.Skip("requires Sailry Harness >= v0.4.2 or local go.work with model inheritance & handoff fixes")
			}
		}
	}
	profile := filepath.Join(t.TempDir(), "profile")
	router := &e2eModelRouter{}
	node := nodetest.Start(t, profile, nil, native.Options{
		Assembly: codehost.Assembly(),
		Model:    router.Open,
	})
	var project protocol.Project
	t.Cleanup(func() {
		if t.Failed() {
			for i, c := range router.Calls() {
				t.Logf("FAIL-DUMP call[%02d] sess=%s disc=%v prov=%s model=%s mode=%s cred=%v",
					i, c.Session.String()[:8], c.Discussion, c.ProviderName, c.Model, c.Mode, c.HasCredential)
			}
			for _, it := range e2eListBoardItems(t, profile, project.ID) {
				t.Logf("FAIL-BOARD #T-%d status=%s owner=%s exec=%s reviewer=%s peerVer=%d delivVer=%d preRev=%s",
					it.ID, it.Status, it.Owner, it.WorkExecutor, it.ReviewerRole, it.PeerReviewedVersion, it.DeliveryVersion, it.PreReviewStatus)
			}
		}
		_ = node.Stop(context.Background())
	})

	// 1. Seed 3 REAL credentialed providers + 1 disabled provider.
	provDefault := e2eSaveProvider(t, node, "CanaryDefault", "default-model", 64000, true)
	provLead := e2eSaveProvider(t, node, "LeadProvider", "lead-model", 128000, true)
	provReviewer := e2eSaveProvider(t, node, "ReviewerProvider", "reviewer-override", 200000, true)
	provDisabled := e2eSaveProvider(t, node, "DisabledProvider", "broken-model", 64000, true)

	// Set CanaryDefault as Node global default so any broken inheritance shows up immediately.
	defaultCfg := protocol.SessionConfig{
		Provider:   provDefault.ID,
		Model:      "default-model",
		Mode:       protocol.WorkModeCode,
		Permission: protocol.PermissionFull,
	}
	defaultCfg.Effort.Kind = "default"
	nodetest.SeedDefaults(t, node, defaultCfg)

	// 2. Seed real Bot & Group topology:
	// - lead: LeadProvider / lead-model (credentialed)
	// - reviewer: ReadOnly=false, Role.Model=nil, Team.MemberModels[reviewer]=ReviewerProvider/reviewer-override
	// - worker: Role.Model=nil, no MemberModels -> MUST inherit lead's LeadProvider/lead-model
	// - broken: Role.Model=DisabledProvider/broken-model (disabled after creation; must NEVER block Lead)
	lead := e2eSaveRole(t, node, "lead", "Coordinator", false, &protocol.RoleModel{Provider: provLead.ID, Model: "lead-model"})
	reviewer := e2eSaveRole(t, node, "reviewer", "Code Reviewer", false, nil)
	worker := e2eSaveRole(t, node, "worker", "Fullstack Worker", false, nil)
	broken := e2eSaveRole(t, node, "broken", "Inactive Broken", false, &protocol.RoleModel{Provider: provDisabled.ID, Model: "broken-model"})

	// Disable provDisabled AFTER creating the broken role (mirrors real-world disabled provider).
	provDisabled.Enabled = false
	nodetest.Command(t, node, protocol.Command{
		Kind: "save_provider",
		Data: &protocol.CommandSaveProviderPayload{Provider: provDisabled, ExpectedRevision: provDisabled.Revision},
	})

	teamDraft := protocol.DefaultTeamProfile()
	teamDraft.ID = protocol.NewTeamID()
	teamDraft.Key = "dev-group"
	teamDraft.Name = "Dev Group"
	teamDraft.Lead = &lead.ID
	teamDraft.Members = []protocol.RoleID{lead.ID, reviewer.ID, worker.ID, broken.ID}
	teamDraft.MemberModels = map[protocol.RoleID]protocol.RoleModel{
		reviewer.ID: {Provider: provReviewer.ID, Model: "reviewer-override"},
	}
	team := e2eSaveTeam(t, node, teamDraft, 0)

	// Grant Full permission to the group & members so dispatches run autonomously.
	e2eSetContactPermission(t, node, "team:"+team.ID.String(), protocol.PermissionFull)
	e2eSetContactPermission(t, node, "role:"+lead.ID.String(), protocol.PermissionFull)
	e2eSetContactPermission(t, node, "role:"+reviewer.ID.String(), protocol.PermissionFull)
	e2eSetContactPermission(t, node, "role:"+worker.ID.String(), protocol.PermissionFull)

	project = e2eInitGitProject(t, node)

	// =========================================================================
	// Scenario 1: Group Chat spawn_agent across distinct credentialed providers
	// =========================================================================
	t.Log("Scenario 1: Group Chat spawn_agent across credentialed providers (B1)")
	router.SetHandler(func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart {
		if binding.Discussion {
			if !hasTool(call, "spawn_agent") && !hasToolResult(call, "load-spawn") {
				args, _ := json.Marshal(map[string]any{"query": "select:spawn_agent"})
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: "load-spawn", ToolCallName: "tool_search", ToolCallInput: string(args)}}
			}
			if !hasToolResult(call, "spawn-rev") && !hasToolResult(call, "spawn-work") {
				revArgs, _ := json.Marshal(map[string]any{"role": "reviewer", "task": "Inspect auth edge cases", "overlap": true})
				workArgs, _ := json.Marshal(map[string]any{"role": "worker", "task": "Inspect store edge cases", "overlap": true})
				if !hasTool(call, "spawn_agent") {
					callRev, _ := json.Marshal(map[string]any{"name": "spawn_agent", "arguments": json.RawMessage(revArgs)})
					callWork, _ := json.Marshal(map[string]any{"name": "spawn_agent", "arguments": json.RawMessage(workArgs)})
					return []fantasy.StreamPart{
						{Type: fantasy.StreamPartTypeToolCall, ID: "spawn-rev", ToolCallName: "call_tool", ToolCallInput: string(callRev)},
						{Type: fantasy.StreamPartTypeToolCall, ID: "spawn-work", ToolCallName: "call_tool", ToolCallInput: string(callWork)},
					}
				}
				return []fantasy.StreamPart{
					{Type: fantasy.StreamPartTypeToolCall, ID: "spawn-rev", ToolCallName: "spawn_agent", ToolCallInput: string(revArgs)},
					{Type: fantasy.StreamPartTypeToolCall, ID: "spawn-work", ToolCallName: "spawn_agent", ToolCallInput: string(workArgs)},
				}
			}
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "s1", Delta: "Synthesized both specialists."}}
		}
		return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "child", Delta: "Child finding complete."}}
	})

	startDraft := protocol.DefaultConversationStart()
	startDraft.Association = &protocol.ConversationAssociation{
		Namespace:          "sailry-code",
		Kind:               workitems.SquadDeskAssociation,
		ID:                 team.ID.String(),
		RequestedDirectory: "team",
	}
	startDraft.Message = protocol.ConversationInput{Text: "Have reviewer and worker analyze auth and store in parallel."}
	startOut := nodetest.Command(t, node, protocol.Command{Kind: "start_session", Data: &startDraft})
	rawStart, _ := json.Marshal(startOut.Data)
	var firstQueued struct {
		Session protocol.SessionID `json:"session"`
	}
	if err := json.Unmarshal(rawStart, &firstQueued); err != nil || firstQueued.Session == (protocol.SessionID{}) {
		t.Fatalf("start_session decode %s: %v", string(rawStart), err)
	}
	groupSess := firstQueued.Session

	e2eAwait(t, 15*time.Second, "Scenario 1 group turn + both children complete", func() bool {
		if !e2eSessionIdle(t, node, groupSess) {
			return false
		}
		calls := router.Calls()
		var sawRev, sawWork bool
		for _, c := range calls {
			if !c.Discussion && c.Model == "reviewer-override" {
				sawRev = true
			}
			if !c.Discussion && c.Model == "lead-model" {
				sawWork = true
			}
		}
		return sawRev && sawWork
	})

	s1Calls := router.Calls()
	var sawLeadDisc, sawRevChild, sawWorkChild bool
	for _, c := range s1Calls {
		if c.Model == "default-model" {
			t.Fatalf("Scenario 1 leaked CanaryDefault model on session %s (discussion=%v)", c.Session, c.Discussion)
		}
		if !c.HasCredential {
			t.Fatalf("Scenario 1 missing credential on provider %s (%s)", c.ProviderName, c.Model)
		}
		if c.Discussion && c.ProviderID == provLead.ID && c.Model == "lead-model" {
			sawLeadDisc = true
		}
		if !c.Discussion && c.ProviderID == provReviewer.ID && c.Model == "reviewer-override" {
			sawRevChild = true
		}
		if !c.Discussion && c.ProviderID == provLead.ID && c.Model == "lead-model" {
			sawWorkChild = true
		}
	}
	if !sawLeadDisc || !sawRevChild || !sawWorkChild {
		t.Fatalf("Scenario 1 missing expected model bindings: lead=%v revChild=%v workChild=%v (calls=%d)", sawLeadDisc, sawRevChild, sawWorkChild, len(s1Calls))
	}

	// =========================================================================
	// Scenario 2: KV-Cache <turn-context> dedup across consecutive turns
	// =========================================================================
	t.Log("Scenario 2: KV-Cache discussion_identity dedup across consecutive turns")
	beforeS2 := len(router.Calls())
	router.SetHandler(func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart {
		return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "s2", Delta: "Second turn reply."}}
	})
	e2eSubmitTask(t, node, groupSess, protocol.ConversationInput{Text: "Quick follow-up question on the same topic."})
	e2eAwait(t, 10*time.Second, "Scenario 2 turn complete", func() bool {
		return len(router.Calls()) > beforeS2 && e2eSessionIdle(t, node, groupSess)
	})
	turn1Prompt := s1Calls[0].PromptText
	turn2Call := router.Calls()[beforeS2]
	if got := strings.Count(turn1Prompt, "You are replying in this turn as"); got != 1 {
		t.Fatalf("Scenario 2: turn 1 discussion_identity count = %d, want 1", got)
	}
	if got := strings.Count(turn2Call.PromptText, "You are replying in this turn as"); got != 1 {
		t.Fatalf("Scenario 2: turn 2 re-emitted discussion_identity! count = %d, want 1", got)
	}

	// =========================================================================
	// Scenario 3: Multi-@mention including @Lead collapses to 1 coordinator turn
	// =========================================================================
	t.Log("Scenario 3: @Lead @Reviewer @Worker collapses to 1 coordinator turn")
	beforeS3 := len(router.Calls())
	e2eSubmitTask(t, node, groupSess, protocol.ConversationInput{
		Text: "@Coordinator @Code Reviewer @Fullstack Worker review this together.",
		References: []protocol.ConversationReference{
			{Label: "@Coordinator", Target: protocol.ConversationReferenceTarget{Kind: "agent", Data: protocol.RoleReference{ID: lead.ID, Revision: lead.Revision}}},
			{Label: "@Code Reviewer", Target: protocol.ConversationReferenceTarget{Kind: "agent", Data: protocol.RoleReference{ID: reviewer.ID, Revision: reviewer.Revision}}},
			{Label: "@Fullstack Worker", Target: protocol.ConversationReferenceTarget{Kind: "agent", Data: protocol.RoleReference{ID: worker.ID, Revision: worker.Revision}}},
		},
	})
	e2eAwait(t, 10*time.Second, "Scenario 3 coordinator turn complete", func() bool {
		return len(router.Calls()) > beforeS3 && e2eSessionIdle(t, node, groupSess)
	})
	s3Calls := router.Calls()[beforeS3:]
	if len(s3Calls) != 1 || s3Calls[0].Model != "lead-model" {
		t.Fatalf("Scenario 3 expected 1 coordinator turn on lead-model, got %d calls: %+v", len(s3Calls), s3Calls)
	}

	// =========================================================================
	// Scenario 4: Group Single-Member Dispatch + Peer Review + Model Drift Rotation
	// =========================================================================
	t.Log("Scenario 4: Group Dispatch (role+code) + Peer Review (reviewer_role) + Drift Rotation")
	dispatchPeerReviewed := func(title, tag string) (uint64, []e2eRecordedCall) {
		before := len(router.Calls())
		dispID := "disp-peer-" + tag
		preRevID := "pre-rev-" + tag
		router.SetHandler(func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart {
			if binding.Discussion && binding.Session == groupSess {
				if !hasToolResult(call, dispID) {
					args, _ := json.Marshal(map[string]any{
						"project":       project.ID.String(),
						"title":         title,
						"message":       "1. Verify README.md and report summary.",
						"mode":          "code",
						"role":          map[string]any{"id": worker.ID.String(), "revision": worker.Revision},
						"reviewer_role": "role:" + reviewer.ID.String(),
					})
					return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: dispID, ToolCallName: "dispatch_project_task", ToolCallInput: string(args)}}
				}
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "d-" + tag, Delta: "Dispatched to Fullstack Worker with peer review."}}
			}
			// Hidden peer-review or coordinator pre-review session calls complete_task_pre_review.
			if strings.Contains(promptText, "Owner pre-review for [#T-") {
				items := e2eListBoardItems(t, profile, project.ID)
				var targetID uint64
				for _, it := range items {
					if it.Title == title {
						targetID = it.ID
						break
					}
				}
				if !hasToolResult(call, preRevID) && targetID != 0 {
					args, _ := json.Marshal(map[string]any{
						"item":    targetID,
						"outcome": "done",
						"summary": "Verified " + title + " cleanly.",
						"done":    []string{"Checked README.md"},
					})
					return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: preRevID, ToolCallName: "complete_task_pre_review", ToolCallInput: string(args)}}
				}
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "pr-" + tag, Delta: "Pre-review settled."}}
			}
			// Dispatched execution session.
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "exec-" + tag, Delta: "Verified README.md successfully."}}
		})

		e2eSubmitTask(t, node, groupSess, protocol.ConversationInput{
			Text: "Dispatch " + title + " to worker with peer review.",
			References: []protocol.ConversationReference{
				{Label: "@E2E Repo", Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: project.ID}},
			},
		})

		var itemID uint64
		e2eAwait(t, 20*time.Second, "Scenario 4 task "+title+" completes peer review + coordinator pre-review -> Done", func() bool {
			for _, it := range e2eListBoardItems(t, profile, project.ID) {
				if it.Title == title && it.Status == workitems.Done {
					itemID = it.ID
					return true
				}
			}
			return false
		})
		return itemID, router.Calls()[before:]
	}

	_, s4aCalls := dispatchPeerReviewed("Peer review pass 1", "p1")
	var sawExecLead, sawPeerReviewerOverride, sawCoordPreReview bool
	for _, c := range s4aCalls {
		if c.Model == "default-model" {
			t.Fatalf("Scenario 4a leaked CanaryDefault model on session %s (prompt=%q)", c.Session, c.PromptText[:min(120, len(c.PromptText))])
		}
		if !c.HasCredential {
			t.Fatalf("Scenario 4a missing credential on %s/%s", c.ProviderName, c.Model)
		}
		if !c.Discussion && !strings.Contains(c.PromptText, "Owner pre-review for") && c.Model == "lead-model" && c.Mode == protocol.WorkModeCode {
			sawExecLead = true
		}
		if strings.Contains(c.PromptText, "independent peer reviewer") && c.ProviderID == provReviewer.ID && c.Model == "reviewer-override" {
			sawPeerReviewerOverride = true
		}
		if strings.Contains(c.PromptText, "delivery coordinator") && c.ProviderID == provLead.ID && c.Model == "lead-model" {
			sawCoordPreReview = true
		}
	}
	if !sawExecLead || !sawPeerReviewerOverride || !sawCoordPreReview {
		t.Fatalf("Scenario 4a missing expected bindings: execLead=%v peerReviewerOverride=%v coordPreReview=%v", sawExecLead, sawPeerReviewerOverride, sawCoordPreReview)
	}

	// Update Team.MemberModels[reviewer] -> provLead/lead-model and verify hidden peer-review rotates!
	team.MemberModels[reviewer.ID] = protocol.RoleModel{Provider: provLead.ID, Model: "lead-model"}
	team = e2eSaveTeam(t, node, team, team.Revision)
	_, s4bCalls := dispatchPeerReviewed("Peer review pass 2 drift", "p2")
	var sawRotatedPeer bool
	for _, c := range s4bCalls {
		if strings.Contains(c.PromptText, "independent peer reviewer") {
			if c.ProviderID != provLead.ID || c.Model != "lead-model" {
				t.Fatalf("Scenario 4b peer-review did not rotate after MemberModels update: got %s/%s, want lead-model", c.ProviderName, c.Model)
			}
			sawRotatedPeer = true
		}
	}
	if !sawRotatedPeer {
		t.Fatal("Scenario 4b did not observe rotated peer-review call")
	}

	// Restore Team.MemberModels[reviewer] -> provReviewer/reviewer-override for Scenario 5.
	team.MemberModels[reviewer.ID] = protocol.RoleModel{Provider: provReviewer.ID, Model: "reviewer-override"}
	team = e2eSaveTeam(t, node, team, team.Revision)

	// =========================================================================
	// Scenario 5: Group Flagship Dispatch + Fresh-Session Continuation + Rebind
	// =========================================================================
	t.Log("Scenario 5: Group Flagship Dispatch + Fresh-Session Continuation + RebindProjectTaskWorkSession")
	beforeS5 := len(router.Calls())
	router.SetHandler(func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart {
		if binding.Discussion && binding.Session == groupSess {
			if !hasToolResult(call, "disp-flagship") {
				args, _ := json.Marshal(map[string]any{
					"project": project.ID.String(),
					"title":   "Flagship team delivery",
					"message": "1. Deliver flagship task.",
					"mode":    "flagship",
					"team":    map[string]any{"id": team.ID.String(), "revision": team.Revision},
				})
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: "disp-flagship", ToolCallName: "dispatch_project_task", ToolCallInput: string(args)}}
			}
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "f1", Delta: "Dispatched Flagship team task."}}
		}
		if strings.Contains(promptText, "Owner pre-review for [#T-") {
			items := e2eListBoardItems(t, profile, project.ID)
			var targetID uint64
			for _, it := range items {
				if it.Title == "Flagship team delivery" {
					targetID = it.ID
					break
				}
			}
			if !hasToolResult(call, "pre-rev-f") && targetID != 0 {
				args, _ := json.Marshal(map[string]any{
					"item":    targetID,
					"outcome": "done",
					"summary": "Flagship task done.",
				})
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: "pre-rev-f", ToolCallName: "complete_task_pre_review", ToolCallInput: string(args)}}
			}
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "prf", Delta: "Settled."}}
		}
		return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "execf", Delta: "Flagship work done."}}
	})

	e2eSubmitTask(t, node, groupSess, protocol.ConversationInput{
		Text: "Start flagship team delivery.",
		References: []protocol.ConversationReference{
			{Label: "@E2E Repo", Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: project.ID}},
		},
	})

	var flagshipItem workitems.Item
	e2eAwait(t, 20*time.Second, "Scenario 5 initial flagship task Done", func() bool {
		for _, it := range e2eListBoardItems(t, profile, project.ID) {
			if it.Title == "Flagship team delivery" && it.Status == workitems.Done {
				flagshipItem = it
				return true
			}
		}
		return false
	})
	oldExecSess := flagshipItem.Assignment

	// Verify initial execution ran in Flagship mode on lead-model.
	var sawInitialFlagship bool
	for _, c := range router.Calls()[beforeS5:] {
		if c.Session == oldExecSess && c.Mode == protocol.WorkModeFlagship && c.Model == "lead-model" {
			sawInitialFlagship = true
		}
	}
	if !sawInitialFlagship {
		t.Fatalf("Scenario 5 initial execution did not run in Flagship on lead-model (sess=%s)", oldExecSess)
	}

	// Re-read the settled revision through the real command_center_list RPC.
	e2eAwait(t, 10*time.Second, "command_center_list returns settled flagshipItem", func() bool {
		out, fault := nodetest.Call[protocol.NativeModuleResult](t, node, protocol.Command{
			Kind: protocol.CallNativeModule,
			Data: &protocol.NativeModuleCall{
				Module:   "tasks",
				Action:   "command_center_list",
				Scope:    protocol.NativeModuleScopeProfile,
				ReadOnly: true,
				Input:    json.RawMessage(`{}`),
			},
		})
		if fault != nil {
			return false
		}
		var state struct {
			Items []workitems.Item `json:"items"`
		}
		if json.Unmarshal(out.Output, &state) != nil {
			return false
		}
		for _, it := range state.Items {
			if it.ID == flagshipItem.ID && (it.PreReviewStatus == workitems.PreReviewPassed || it.PreReviewStatus == workitems.PreReviewReturned) {
				flagshipItem = it
				return true
			}
		}
		return false
	})

	// Mark oldExecSess as archived in real Turso DB so continuing forces fresh-session fallback!
	if err := sdktest.Inspect(node).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		_, err := db.ExecContext(t.Context(), `UPDATE sessions SET state='archived' WHERE id=?1`, oldExecSess.String())
		return err
	}); err != nil {
		t.Fatalf("archive oldExecSess: %v", err)
	}

	beforeS5Cont := len(router.Calls())
	router.SetHandler(func(binding sdktest.Binding, call fantasy.Call, promptText string) []fantasy.StreamPart {
		if binding.Discussion && binding.Session == groupSess {
			if !hasToolResult(call, "cont-flagship") {
				args, _ := json.Marshal(map[string]any{
					"project":  project.ID.String(),
					"item":     flagshipItem.ID,
					"revision": flagshipItem.Revision,
					"message":  "Continue flagship task with reviewer specialist.",
					"role":     map[string]any{"id": reviewer.ID.String(), "revision": reviewer.Revision},
				})
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: "cont-flagship", ToolCallName: "dispatch_project_task", ToolCallInput: string(args)}}
			}
			for _, msg := range call.Prompt {
				for _, part := range msg.Content {
					if tr, ok := fantasy.AsMessagePart[fantasy.ToolResultPart](part); ok && tr.ToolCallID == "cont-flagship" {
						if txt, ok := fantasy.AsToolResultOutputType[fantasy.ToolResultOutputContentText](tr.Output); ok {
							t.Logf("Scenario 5 cont-flagship tool result: %s", txt.Text)
						}
					}
				}
			}
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "fc", Delta: "Continued flagship task in fresh session."}}
		}
		if strings.Contains(promptText, "Owner pre-review for [#T-") {
			if !hasToolResult(call, "pre-rev-fc") {
				args, _ := json.Marshal(map[string]any{
					"item":    flagshipItem.ID,
					"outcome": "done",
					"summary": "Continued flagship task done.",
				})
				return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeToolCall, ID: "pre-rev-fc", ToolCallName: "complete_task_pre_review", ToolCallInput: string(args)}}
			}
			return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "prfc", Delta: "Settled."}}
		}
		return []fantasy.StreamPart{{Type: fantasy.StreamPartTypeTextDelta, ID: "execfc", Delta: "Continued flagship work done."}}
	})

	e2eSubmitTask(t, node, groupSess, protocol.ConversationInput{
		Text: fmt.Sprintf("Continue #T-%d with reviewer.", flagshipItem.ID),
		References: []protocol.ConversationReference{
			{Label: "@E2E Repo", Target: protocol.ConversationReferenceTarget{Kind: "project_ref", Data: project.ID}},
		},
	})

	var continuedItem workitems.Item
	e2eAwait(t, 20*time.Second, "Scenario 5 fresh-continued flagship task Done", func() bool {
		for _, it := range e2eListBoardItems(t, profile, project.ID) {
			if it.ID == flagshipItem.ID && it.Assignment != oldExecSess && it.Status == workitems.Done {
				continuedItem = it
				return true
			}
		}
		return false
	})
	newExecSess := continuedItem.Assignment

	// Assert Group Lead ownership preserved & WorkExecutor switched to reviewer.
	if continuedItem.Owner != "role:"+lead.ID.String() {
		t.Fatalf("Scenario 5 group lead owner clobbered: got %q, want role:%s", continuedItem.Owner, lead.ID)
	}
	if continuedItem.WorkExecutor != "role:"+reviewer.ID.String() {
		t.Fatalf("Scenario 5 work executor = %q, want role:%s", continuedItem.WorkExecutor, reviewer.ID)
	}

	// Assert fresh session preserved Flagship mode AND ran on ReviewerProvider/reviewer-override with credential!
	var sawFreshFlagshipReviewer bool
	for _, c := range router.Calls()[beforeS5Cont:] {
		if c.Session == newExecSess {
			if c.Mode != protocol.WorkModeFlagship {
				t.Fatalf("Scenario 5 fresh continued session downgraded mode to %q, want flagship", c.Mode)
			}
			if c.ProviderID != provReviewer.ID || c.Model != "reviewer-override" || !c.HasCredential {
				t.Fatalf("Scenario 5 fresh continued session used wrong model/provider: %s/%s cred=%v, want ReviewerProvider/reviewer-override", c.ProviderName, c.Model, c.HasCredential)
			}
			sawFreshFlagshipReviewer = true
		}
	}
	if !sawFreshFlagshipReviewer {
		t.Fatalf("Scenario 5 did not observe fresh continued execution on session %s", newExecSess)
	}

	// Assert real project_task_work.session in Turso DB was rebound to newExecSess preserving SourceGroup!
	var reboundBody []byte
	if err := sdktest.Inspect(node).Store().Node.Read(t.Context(), func(db *sql.Conn) error {
		return db.QueryRowContext(t.Context(), `SELECT body FROM project_task_work WHERE session=?1`, newExecSess.String()).Scan(&reboundBody)
	}); err != nil {
		t.Fatalf("Scenario 5 project_task_work was not rebound to newExecSess %s: %v", newExecSess, err)
	}
	var reboundWork protocol.ProjectTaskWork
	if err := json.Unmarshal(reboundBody, &reboundWork); err != nil {
		t.Fatalf("unmarshal rebound project_task_work: %v", err)
	}
	if reboundWork.SourceGroup == nil || *reboundWork.SourceGroup != team.ID {
		t.Fatalf("Scenario 5 rebound project_task_work lost SourceGroup: %+v", reboundWork.SourceGroup)
	}

	// Done is committed before the review tool posts its signed reply. Verify
	// the receipt in the group history before cleanup stops the real Node.
	e2eAwait(t, 10*time.Second, "Scenario 5 signed group delivery", func() bool {
		var history protocol.ConversationHistory
		if err := sdktest.Inspect(node).Store().Node.Read(t.Context(), func(db *sql.Conn) error {
			var err error
			history, err = sdktest.ReadConversation(t.Context(), db, groupSess, nil, 100)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		link := fmt.Sprintf("sailry-task://%d)", continuedItem.ID)
		count := 0
		for _, entry := range history.Page.Entries {
			for _, part := range entry.Parts {
				text, _ := part.Data.(string)
				if part.Kind != "text" || !strings.Contains(text, link) || !strings.Contains(text, "Continued flagship task done.") {
					continue
				}
				if entry.SpeakerRole == nil || *entry.SpeakerRole != lead.ID || entry.Speaker != lead.Name {
					t.Fatalf("continued task reported by %q, want group lead %q", entry.Speaker, lead.Name)
				}
				count++
			}
		}
		if count > 1 {
			t.Fatalf("continued task delivered %d times", count)
		}
		return count == 1
	})

	// Log concise sanitized summary of all recorded real model bindings.
	for i, c := range router.Calls() {
		t.Logf("call[%02d] sess=%s disc=%v prov=%s model=%s mode=%s cred=%v",
			i, c.Session.String()[:8], c.Discussion, c.ProviderName, c.Model, c.Mode, c.HasCredential)
	}
}
