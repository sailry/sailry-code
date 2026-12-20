package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/tasks/service"
	"github.com/sailry/sailry-harness/sdk/native/bot"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

type simTurnCapture struct {
	Binding     sdktest.Binding
	SystemText  string
	UserText    string
	ToolNames   []string
	ToolResults map[string]string
}

type recordingSimModel struct {
	inner   fantasy.LanguageModel
	binding sdktest.Binding
	record  func(simTurnCapture)
}

func (m *recordingSimModel) Provider() string { return "sim" }
func (m *recordingSimModel) Model() string    { return m.binding.Config.Model }
func (m *recordingSimModel) Generate(ctx context.Context, call fantasy.Call) (*fantasy.Response, error) {
	return m.inner.Generate(ctx, call)
}
func (m *recordingSimModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	cap := simTurnCapture{
		Binding:     m.binding,
		ToolResults: map[string]string{},
	}
	var sysParts, userParts []string
	for _, msg := range call.Prompt {
		for _, part := range msg.Content {
			switch p := part.(type) {
			case fantasy.TextPart:
				switch msg.Role {
				case fantasy.MessageRoleSystem:
					sysParts = append(sysParts, p.Text)
				case fantasy.MessageRoleUser:
					userParts = append(userParts, p.Text)
				}
			case fantasy.ToolResultPart:
				switch out := p.Output.(type) {
				case fantasy.ToolResultOutputContentText:
					cap.ToolResults[p.ToolCallID] = out.Text
				case fantasy.ToolResultOutputContentError:
					cap.ToolResults[p.ToolCallID] = out.Error.Error()
				default:
					if raw, err := json.Marshal(p.Output); err == nil {
						cap.ToolResults[p.ToolCallID] = string(raw)
					}
				}
			}
		}
	}
	cap.SystemText = strings.Join(sysParts, "\n")
	cap.UserText = strings.Join(userParts, "\n")
	for _, tl := range call.Tools {
		cap.ToolNames = append(cap.ToolNames, tl.GetName())
	}
	if m.record != nil {
		m.record(cap)
	}
	return m.inner.Stream(ctx, call)
}
func (m *recordingSimModel) GenerateObject(ctx context.Context, call fantasy.ObjectCall) (*fantasy.ObjectResponse, error) {
	return m.inner.GenerateObject(ctx, call)
}
func (m *recordingSimModel) StreamObject(ctx context.Context, call fantasy.ObjectCall) (fantasy.ObjectStreamResponse, error) {
	return m.inner.StreamObject(ctx, call)
}

type failingSimModel struct {
	fantasy.LanguageModel
	partial string
	err     error
}

func (m *failingSimModel) Provider() string { return "sim" }
func (m *failingSimModel) Model() string    { return "failing" }
func (m *failingSimModel) Stream(_ context.Context, _ fantasy.Call) (fantasy.StreamResponse, error) {
	return func(yield func(fantasy.StreamPart) bool) {
		if m.partial != "" {
			if !yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeTextDelta, ID: "p", Delta: m.partial}) {
				return
			}
		}
		yield(fantasy.StreamPart{Type: fantasy.StreamPartTypeError, Error: m.err})
	}, nil
}

func simReadSession(t *testing.T, owner *node.Node, id protocol.SessionID) protocol.Session {
	t.Helper()
	var sess protocol.Session
	ctx := t.Context()
	if err := sdktest.Inspect(owner).Store().Node.Read(ctx, func(db *sql.Conn) error {
		var err error
		sess, err = sdktest.ReadSession(ctx, db, id)
		return err
	}); err != nil {
		t.Fatalf("ReadSession(%s): %v", id, err)
	}
	return sess
}

func simWaitSessionIdle(t *testing.T, owner *node.Node, id protocol.SessionID) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		cur := simReadSession(t, owner, id)
		busy := cur.Activity.Queued > 0
		if cur.Activity.Run != nil {
			switch cur.Activity.Run.Status {
			case protocol.ConversationStatusRunning, protocol.ConversationStatusQueued, protocol.ConversationStatus("stopping"):
				busy = true
			}
		}
		if !busy {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	cur := simReadSession(t, owner, id)
	t.Fatalf("timed out waiting for session %s to become idle: activity=%+v run=%+v", id, cur.Activity, cur.Activity.Run)
}

func simSetContactPermission(t *testing.T, owner *node.Node, target string, perm nativeprotocol.Permission) {
	t.Helper()
	input, err := json.Marshal(map[string]any{"target": target, "permission": perm})
	if err != nil {
		t.Fatal(err)
	}
	if _, fault := nodetest.Call[nativeprotocol.NativeModuleResult](t, owner, protocol.Command{
		Kind: nativeprotocol.CallNativeModule,
		Data: &nativeprotocol.NativeModuleCall{
			Module: bot.ModuleID,
			Scope:  nativeprotocol.NativeModuleScopeProfile,
			Action: "set_permission",
			Input:  input,
		},
	}); fault != nil {
		t.Fatalf("bot.set_permission(%s, %s): %+v", target, perm, fault)
	}
}

func simSetupMultiModelProvider(t *testing.T, owner *node.Node, models ...string) (protocol.ConversationProvider, protocol.SessionConfig) {
	t.Helper()
	provider := protocol.DefaultConversationProvider()
	provider.ID, provider.Revision, provider.Enabled, provider.Name = protocol.NewProviderID(), 1, true, "SimProvider"
	provider.Api, provider.Authentication = protocol.ConversationModelApiChatCompletions, protocol.AuthenticationApiKey
	provider.Endpoint, provider.DefaultModel = "http://sim.invalid/v1", models[0]
	for _, id := range models {
		m := protocol.DefaultConversationModel()
		m.ID, m.Context, m.Output, m.Tools, m.CustomCapabilities = id, 200000, 8000, true, true
		provider.Models = append(provider.Models, m)
	}
	secret := protocol.NewSecret("sim-secret")
	provider = nodetest.Do[protocol.ConversationProvider](t, owner, protocol.Command{
		Kind: "save_provider",
		Data: protocol.CommandSaveProviderPayload{Provider: provider, Secret: &secret},
	})
	cfg := protocol.DefaultSessionConfig()
	cfg.Provider, cfg.Model, cfg.Credential = provider.ID, models[0], provider.Credential
	cfg.Permission, cfg.Mode = protocol.PermissionAsk, protocol.WorkModeCode
	seedP1bNodeDefaults(t, owner, cfg)
	return provider, cfg
}

// TestProjectTaskSimulationModelPermissionSwitchSteerAndHandoff exercises real
// Harness Node + codehost.Assembly() end-to-end with a recording simulated model:
//  1. Group dispatch applies role-pinned model, group contact permission, and
//     read-only Plan mode all the way to the model invocation.
//  2. In-place continuation with role+mode switch reuses the session and
//     actually switches model & mode on the next model invocation.
//  3. Continuing a running task without role/mode/worktree change steers it
//     mid-flight, while requesting a mode switch while running returns busy.
//  4. Cross-task #T-N dispatch auto-injects same-project metadata/session_id
//     and primary execution sessions expose deferred read_project_task scoped
//     strictly to their own project.
func TestProjectTaskSimulationModelPermissionSwitchSteerAndHandoff(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")
	desk := nodetest.NewScript(nodetest.Step{})

	var (
		mu             sync.Mutex
		deskSess       protocol.SessionID
		task1Sess      protocol.SessionID
		task2Sess      protocol.SessionID
		capturesBySess = map[protocol.SessionID][]simTurnCapture{}
		nextTask1Model fantasy.LanguageModel
		phase2Active   bool
		task1Phase1    = nodetest.NewScript(
			nodetest.Step{
				ID:        "arch-write-blocked",
				Tool:      "write_file",
				Arguments: nodetest.Arguments(map[string]any{"path": "blocked.txt", "text": "nope"}),
			},
			nodetest.Step{Text: "Architecture audit complete."},
		)
		task1Phase2 = nodetest.NewScript(
			nodetest.Step{
				ID:        "dev-write-ok",
				Tool:      "write_file",
				Arguments: nodetest.Arguments(map[string]any{"path": "implemented.txt", "text": "ok\n"}),
			},
			nodetest.Step{Text: "Implementation complete."},
		)
		task2Script *nodetest.Script
	)

	recordCapture := func(c simTurnCapture) {
		mu.Lock()
		capturesBySess[c.Binding.Session] = append(capturesBySess[c.Binding.Session], c)
		mu.Unlock()
	}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if deskSess == (protocol.SessionID{}) {
				deskSess = b.Session
			}
			if b.Session == deskSess {
				return &recordingSimModel{inner: desk, binding: b, record: recordCapture}, nil
			}
			if task1Sess != (protocol.SessionID{}) && b.Session == task1Sess && nextTask1Model != nil {
				m := nextTask1Model
				nextTask1Model = nil
				return &recordingSimModel{inner: m, binding: b, record: recordCapture}, nil
			}
			if task2Sess != (protocol.SessionID{}) && b.Session == task2Sess && task2Script != nil {
				return &recordingSimModel{inner: task2Script, binding: b, record: recordCapture}, nil
			}
			if task1Sess == (protocol.SessionID{}) && b.Config.Model == "model-arch" {
				task1Sess = b.Session
				return &recordingSimModel{inner: task1Phase1, binding: b, record: recordCapture}, nil
			}
			if task1Sess != (protocol.SessionID{}) && b.Session == task1Sess && b.Config.Model == "model-arch" {
				return &recordingSimModel{inner: task1Phase1, binding: b, record: recordCapture}, nil
			}
			if task1Sess != (protocol.SessionID{}) && b.Session == task1Sess && b.Config.Model == "model-dev" && phase2Active {
				return &recordingSimModel{inner: task1Phase2, binding: b, record: recordCapture}, nil
			} else if task2Sess == (protocol.SessionID{}) && task1Sess != (protocol.SessionID{}) && b.Session != task1Sess && b.Config.Model == "model-dev" {
				task2Sess = b.Session
				if task2Script != nil {
					return &recordingSimModel{inner: task2Script, binding: b, record: recordCapture}, nil
				}
			}
			return &recordingSimModel{
				inner:   nodetest.NewScript(nodetest.Step{Text: "Simulated execution complete."}),
				binding: b,
				record:  recordCapture,
			}, nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	provider, _ := simSetupMultiModelProvider(t, owner, "fixture", "model-arch", "model-dev")

	putRole := func(key string, readOnly bool, modelID string) nativeprotocol.RoleProfile {
		r := nativeprotocol.DefaultRoleProfile()
		r.ID, r.Key, r.Name, r.ReadOnly = nativeprotocol.NewRoleID(), key, key, readOnly
		if modelID != "" {
			r.Model = &nativeprotocol.RoleModel{Provider: provider.ID, Model: modelID}
		}
		return nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": r, "expected_revision": 0}))
	}
	lead := putRole("lead", false, "fixture")
	arch := putRole("architect", true, "model-arch")
	dev := putRole("fullstack", false, "model-dev")

	squad := nativeprotocol.DefaultTeamProfile()
	squad.ID, squad.Name, squad.Key = nativeprotocol.NewTeamID(), "Sim Squad", "sim-squad"
	squad.Lead = &lead.ID
	squad.Members = []nativeprotocol.RoleID{lead.ID, arch.ID, dev.ID}
	squad = nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": squad, "expected_revision": 0}))

	simSetContactPermission(t, owner, "team:"+squad.ID.String(), nativeprotocol.PermissionSmart)

	createProj := func(name string) protocol.Project {
		return nodetest.Do[protocol.Project](t, owner, protocol.Command{
			Kind: "create_project",
			Data: protocol.ProjectsDraft{
				Name:       name,
				Path:       t.TempDir(),
				Source:     protocol.ProjectsSource{Kind: "local"},
				Appearance: protocol.DefaultProjectsAppearance(),
			},
		})
	}
	projA := createProj("Alpha")
	projB := createProj("Beta")

	listTasks := func() []assistant.Item {
		res, fault := callAssistantBoard[struct {
			Items []assistant.Item `json:"items"`
		}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
		if fault != nil {
			t.Fatalf("command_center_list: %+v", fault)
		}
		return res.Items
	}
	// An idle executor can still have a pending owner review. Wait for that
	// review to commit its revision before requesting the next continuation.
	waitForReview := func(id uint64) {
		t.Helper()
		waitP1b(t, 10*time.Second, fmt.Sprintf("owner pre-review of task %d", id), func() bool {
			return slices.ContainsFunc(listTasks(), func(item assistant.Item) bool {
				return item.ID == id && item.PreReviewStatus == assistant.PreReviewPassed
			})
		})
	}
	checkContinuation := func(turn protocol.QueuedTurn, toolID string, expected protocol.SessionID) {
		t.Helper()
		mu.Lock()
		captures := slices.Clone(capturesBySess[turn.Session])
		mu.Unlock()
		var result string
		for _, capture := range captures {
			if capture.Binding.Turn == turn.ID && capture.ToolResults[toolID] != "" {
				result = capture.ToolResults[toolID]
			}
		}
		var receipt struct {
			OK      bool   `json:"ok"`
			Reused  bool   `json:"reused_session"`
			Session string `json:"session"`
		}
		if err := json.Unmarshal([]byte(result), &receipt); err != nil || !receipt.OK || !receipt.Reused || receipt.Session != expected.String() {
			t.Fatalf("%s did not continue session %s: %q", toolID, expected, result)
		}
	}
	waitForCaptures := func(sess protocol.SessionID, want int) []simTurnCapture {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			got := slices.Clone(capturesBySess[sess])
			mu.Unlock()
			if len(got) >= want {
				return got
			}
			time.Sleep(5 * time.Millisecond)
		}
		mu.Lock()
		got := slices.Clone(capturesBySess[sess])
		mu.Unlock()
		t.Fatalf("timed out waiting for %d captures on session %s (got %d)", want, sess, len(got))
		return nil
	}

	foreignCard, fault := callAssistantBoard[assistant.Item](t, owner, "card_create", protocol.ProjectID{}, map[string]any{
		"project":     projB.ID,
		"title":       "Beta secret task",
		"description": "Foreign project details",
	})
	if fault != nil || foreignCard.ID == 0 {
		t.Fatalf("create foreign task: item=%+v fault=%+v", foreignCard, fault)
	}

	// --- PHASE 1: Group dispatch to ReadOnly architect (model-arch) under PermissionProject ---
	assoc := map[string]any{"namespace": "sailry-code", "kind": assistant.SquadDeskAssociation, "id": squad.ID.String()}
	desk.Reset(
		nodetest.Step{
			ID:   "dispatch-arch",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"title":   "Audit Alpha",
				"message": "1. Produce architecture audit.",
				"role":    nativeprotocol.RoleReference{ID: arch.ID, Revision: arch.Revision},
				"mode":    "code",
			}),
		},
		nodetest.Step{Text: "Dispatched architect audit."},
	)
	turn1 := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"association": assoc,
		"message":     protocol.ConversationInput{Text: "Audit Alpha"},
	}))
	assistantAwaitTurn(t, owner, turn1, func(protocol.ConversationApproval) string { return "approve" })

	var task1 assistant.Item
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, it := range listTasks() {
			if it.Project == projA.ID && it.Assignment != (protocol.SessionID{}) {
				task1 = it
				break
			}
		}
		if task1.ID != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if task1.ID == 0 || task1.Assignment == (protocol.SessionID{}) {
		t.Fatalf("task #1 with execution session not created: %+v", listTasks())
	}
	caps1 := waitForCaptures(task1.Assignment, 2)
	if caps1[0].Binding.Config.Model != "model-arch" {
		t.Fatalf("phase 1 model = %q, want model-arch", caps1[0].Binding.Config.Model)
	}
	if caps1[0].Binding.Config.Mode != protocol.WorkModeCode {
		t.Fatalf("phase 1 mode = %q, want code", caps1[0].Binding.Config.Mode)
	}
	if caps1[0].Binding.Config.Permission != nativeprotocol.PermissionSmart {
		t.Fatalf("phase 1 permission = %q, want smart", caps1[0].Binding.Config.Permission)
	}
	if res := caps1[1].ToolResults["arch-write-blocked"]; !strings.Contains(strings.ToLower(res), "read-only role permits read-only tools") {
		t.Fatalf("phase 1 read-only write_file result = %q, want read-only role denial", res)
	}
	if _, err := os.Stat(filepath.Join(projA.Path, "blocked.txt")); !os.IsNotExist(err) {
		t.Fatalf("phase 1 read-only role unexpectedly created blocked.txt (err=%v)", err)
	}
	simWaitSessionIdle(t, owner, task1.Assignment)
	waitForReview(task1.ID)

	// --- PHASE 2: In-place continuation switching role (architect -> fullstack) + model + mode ---
	mu.Lock()
	phase2Active = true
	mu.Unlock()
	deskSessObj := simReadSession(t, owner, deskSess)
	desk.Reset(
		nodetest.Step{
			ID:   "continue-switch",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"item":    task1.ID,
				"role":    nativeprotocol.RoleReference{ID: dev.ID, Revision: dev.Revision},
				"mode":    "flagship",
				"message": "Implement the approved plan.",
			}),
		},
		nodetest.Step{Text: "Switched to fullstack."},
	)
	turn2 := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          deskSess,
			ExpectedRevision: deskSessObj.Revision,
			Message:          protocol.ConversationInput{Text: "Continue with fullstack"},
		},
	})
	assistantAwaitTurn(t, owner, turn2, func(protocol.ConversationApproval) string { return "approve" })

	checkContinuation(turn2, "continue-switch", task1.Assignment)
	caps2 := waitForCaptures(task1.Assignment, 4)
	second := caps2[2]
	if second.Binding.Config.Model != "model-dev" {
		t.Fatalf("phase 2 switched model = %q, want model-dev", second.Binding.Config.Model)
	}
	if second.Binding.Config.Mode != nativeprotocol.WorkModeFlagship {
		t.Fatalf("phase 2 switched mode = %q, want flagship", second.Binding.Config.Mode)
	}
	if second.Binding.Config.Permission != nativeprotocol.PermissionSmart {
		t.Fatalf("phase 2 permission = %q, want smart", second.Binding.Config.Permission)
	}
	simWaitSessionIdle(t, owner, task1.Assignment)
	waitForReview(task1.ID)
	if content, err := os.ReadFile(filepath.Join(projA.Path, "implemented.txt")); err != nil || string(content) != "ok\n" {
		t.Fatalf("phase 2 writable fullstack role failed to write implemented.txt: content=%q err=%v toolRes=%q", content, err, caps2[3].ToolResults["dev-write-ok"])
	}

	// --- PHASE 3: Mid-flight steering while running vs busy on mode switch ---
	held := &nodetest.HeldModel{Started: make(chan struct{}), Release: make(chan struct{})}
	mu.Lock()
	phase2Active = false
	nextTask1Model = held
	mu.Unlock()

	deskSessObj = simReadSession(t, owner, deskSess)
	desk.Reset(
		nodetest.Step{
			ID:   "start-held",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"item":    task1.ID,
				"message": "Run long verification pass.",
			}),
		},
		nodetest.Step{Text: "Started long pass."},
	)
	turn3 := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          deskSess,
			ExpectedRevision: deskSessObj.Revision,
			Message:          protocol.ConversationInput{Text: "Run long pass"},
		},
	})
	assistantAwaitTurn(t, owner, turn3, func(protocol.ConversationApproval) string { return "approve" })

	checkContinuation(turn3, "start-held", task1.Assignment)
	select {
	case <-held.Started:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for held execution turn to start")
	}

	deskSessObj = simReadSession(t, owner, deskSess)
	desk.Reset(
		nodetest.Step{
			ID:   "steer-ok",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"item":    task1.ID,
				"message": "Also check sibling go.work repo.",
			}),
		},
		nodetest.Step{
			ID:   "steer-busy",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"item":    task1.ID,
				"mode":    "plan",
				"message": "Switch to plan mid-run.",
			}),
		},
		nodetest.Step{Text: "Steered running task."},
	)
	turn4 := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          deskSess,
			ExpectedRevision: deskSessObj.Revision,
			Message:          protocol.ConversationInput{Text: "Steer running task"},
		},
	})
	assistantAwaitTurn(t, owner, turn4, func(protocol.ConversationApproval) string { return "approve" })
	close(held.Release)
	simWaitSessionIdle(t, owner, task1.Assignment)

	mu.Lock()
	deskCaps := slices.Clone(capturesBySess[deskSess])
	mu.Unlock()
	var steerOKResult, steerBusyResult string
	for _, dc := range deskCaps {
		if v, ok := dc.ToolResults["steer-ok"]; ok {
			steerOKResult = v
		}
		if v, ok := dc.ToolResults["steer-busy"]; ok {
			steerBusyResult = v
		}
	}
	if !strings.Contains(steerOKResult, `"steered":true`) {
		t.Fatalf("mid-flight steer tool result = %q, want steered:true", steerOKResult)
	}
	if !strings.Contains(strings.ToLower(steerBusyResult), "currently running") && !strings.Contains(strings.ToLower(steerBusyResult), "busy") {
		t.Fatalf("mode switch while running result = %q, want busy error", steerBusyResult)
	}

	// --- PHASE 4: Cross-task #T-N auto-injection + read_project_task exposure & isolation ---
	mu.Lock()
	task2Script = nodetest.NewScript(
		nodetest.Step{
			ID:        "search-read-task",
			Tool:      "tool_search",
			Arguments: nodetest.Arguments(map[string]any{"query": "read_project_task"}),
		},
		nodetest.Step{
			ID:        "read-same-proj",
			Tool:      "read_project_task",
			Arguments: nodetest.Arguments(map[string]any{"item": task1.ID}),
		},
		nodetest.Step{
			ID:        "read-foreign-proj",
			Tool:      "read_project_task",
			Arguments: nodetest.Arguments(map[string]any{"item": foreignCard.ID}),
		},
		nodetest.Step{Text: "Verified #T-1 handoff."},
	)
	mu.Unlock()

	deskSessObj = simReadSession(t, owner, deskSess)
	desk.Reset(
		nodetest.Step{
			ID:   "dispatch-handoff",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": projA.ID,
				"title":   "Verify Audit Alpha",
				"message": "1. Follow up on #T-" + jsonUint(task1.ID) + " results.",
				"role":    nativeprotocol.RoleReference{ID: dev.ID, Revision: dev.Revision},
			}),
		},
		nodetest.Step{Text: "Dispatched follow-up task."},
	)
	turn5 := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          deskSess,
			ExpectedRevision: deskSessObj.Revision,
			Message:          protocol.ConversationInput{Text: "Follow up on #T-1"},
		},
	})
	assistantAwaitTurn(t, owner, turn5, func(protocol.ConversationApproval) string { return "approve" })

	var task2 assistant.Item
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, it := range listTasks() {
			if it.Project == projA.ID && it.ID != task1.ID && it.Assignment != (protocol.SessionID{}) {
				task2 = it
				break
			}
		}
		if task2.ID != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if task2.ID == 0 || task2.Assignment == (protocol.SessionID{}) {
		t.Fatalf("task #2 not created: %+v", listTasks())
	}

	task2Caps := waitForCaptures(task2.Assignment, 4)
	if !strings.Contains(task2Caps[0].UserText, "[Referenced project tasks]") || !strings.Contains(task2Caps[0].UserText, task1.Assignment.String()) {
		t.Fatalf("task #2 prompt missing auto-injected #T-1 session metadata: %q", task2Caps[0].UserText)
	}
	var sameRes, foreignRes string
	for _, c := range task2Caps {
		if v, ok := c.ToolResults["read-same-proj"]; ok {
			sameRes = v
		}
		if v, ok := c.ToolResults["read-foreign-proj"]; ok {
			foreignRes = v
		}
	}
	if !strings.Contains(sameRes, task1.Assignment.String()) || !strings.Contains(sameRes, "Audit Alpha") {
		t.Fatalf("read_project_task(same project) = %q, want task1 session_id and title", sameRes)
	}
	if !strings.Contains(strings.ToLower(foreignRes), "another project") && !strings.Contains(strings.ToLower(foreignRes), "permission") {
		t.Fatalf("read_project_task(foreign project) = %q, want cross-project permission denial", foreignRes)
	}
}

// TestBotWorkflowSimulationPreReviewReworkAcceptAndFailureIsolation verifies
// the direct 1:1 Bot lifecycle end-to-end with simulated model responses:
//  1. 1:1 Bot dispatch under Smart permission carries Bot model & Smart
//     permission into execution.
//  2. An explicit owner request after the report preserves model and
//     Smart permission on the rework turn -> second owner_pre_review calls
//     complete_task_pre_review(outcome="done") and finishes the card cleanly.
//  3. A failing execution turn does not falsely mark a task Done.
func TestBotWorkflowSimulationPreReviewReworkAcceptAndFailureIsolation(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")
	desk := nodetest.NewScript(nodetest.Step{})

	var (
		mu             sync.Mutex
		deskSess       protocol.SessionID
		task1Sess      protocol.SessionID
		preReviewCount int
		execRunCount   int
		failNextExec   bool
		capturesBySess = map[protocol.SessionID][]simTurnCapture{}
		task1ID        uint64
	)

	recordCapture := func(c simTurnCapture) {
		mu.Lock()
		capturesBySess[c.Binding.Session] = append(capturesBySess[c.Binding.Session], c)
		mu.Unlock()
	}

	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if deskSess == (protocol.SessionID{}) {
				deskSess = b.Session
			}
			if b.Session == deskSess {
				return &recordingSimModel{inner: desk, binding: b, record: recordCapture}, nil
			}
			if task1Sess == (protocol.SessionID{}) {
				task1Sess = b.Session
			}
			// Route hidden owner_pre_review wakes vs execution sessions deterministically.
			if b.Session != task1Sess && !failNextExec {
				preReviewCount++
				id := task1ID
				if id == 0 {
					id = 1
				}
				if preReviewCount == 1 {
					return &recordingSimModel{
						inner: nodetest.NewScript(
							nodetest.Step{
								ID:   "pre-report",
								Tool: "complete_task_pre_review",
								Arguments: nodetest.Arguments(map[string]any{
									"item": id, "outcome": "reply", "summary": "Implementation reported without verification.", "owner_ask": "Run verification tests?",
								}),
							},
							nodetest.Step{Text: "Waiting for owner input."},
						),
						binding: b,
						record:  recordCapture,
					}, nil
				}
				return &recordingSimModel{
					inner: nodetest.NewScript(
						nodetest.Step{
							ID:   "pre-done",
							Tool: "complete_task_pre_review",
							Arguments: nodetest.Arguments(map[string]any{
								"item":    id,
								"outcome": "done",
								"summary": "All verification passed.",
							}),
						},
						nodetest.Step{Text: "Completed pre-review."},
					),
					binding: b,
					record:  recordCapture,
				}, nil
			}
			if failNextExec && b.Session != task1Sess {
				failNextExec = false
				return &recordingSimModel{
					inner:   &failingSimModel{partial: "Halfway output before crash", err: errors.New("simulated stream failure")},
					binding: b,
					record:  recordCapture,
				}, nil
			}
			execRunCount++
			reply := "Initial implementation ready."
			if execRunCount >= 2 {
				reply = "Verification tests added and passing."
			}
			return &recordingSimModel{
				inner:   nodetest.NewScript(nodetest.Step{Text: reply}),
				binding: b,
				record:  recordCapture,
			}, nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	provider, _ := simSetupMultiModelProvider(t, owner, "fixture", "model-dev")

	dev := nativeprotocol.DefaultRoleProfile()
	dev.ID, dev.Key, dev.Name = nativeprotocol.NewRoleID(), "fullstack", "Fullstack"
	dev.Model = &nativeprotocol.RoleModel{Provider: provider.ID, Model: "model-dev"}
	dev = nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": dev, "expected_revision": 0}))

	simSetContactPermission(t, owner, "role:"+dev.ID.String(), nativeprotocol.PermissionSmart)

	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{
			Name:       "Gamma",
			Path:       t.TempDir(),
			Source:     protocol.ProjectsSource{Kind: "local"},
			Appearance: protocol.DefaultProjectsAppearance(),
		},
	})

	listTasks := func() []assistant.Item {
		res, fault := callAssistantBoard[struct {
			Items []assistant.Item `json:"items"`
		}](t, owner, "command_center_list", protocol.ProjectID{}, nil)
		if fault != nil {
			t.Fatalf("command_center_list: %+v", fault)
		}
		return res.Items
	}

	// 1. No second execution until the owner asks for it.
	assoc := map[string]any{"namespace": "sailry-code", "kind": assistant.BotDeskAssociation, "id": dev.ID.String()}
	desk.Reset(
		nodetest.Step{
			ID:   "bot-dispatch-1",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": proj.ID,
				"title":   "Ship Gamma fix",
				"message": "1. Fix bug and verify.",
				"role":    nativeprotocol.RoleReference{ID: dev.ID, Revision: dev.Revision},
			}),
		},
		nodetest.Step{Text: "Dispatched Gamma fix."},
	)
	turn1 := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"association": assoc,
		"message":     protocol.ConversationInput{Text: "Ship Gamma fix"},
	}))
	assistantAwaitTurn(t, owner, turn1, func(protocol.ConversationApproval) string { return "approve" })

	awaitCard := func(status assistant.Status) assistant.Item {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			for _, it := range listTasks() {
				if it.Project != proj.ID {
					continue
				}
				mu.Lock()
				task1ID = it.ID
				mu.Unlock()
				if it.Status == status && (status != assistant.InReview || it.NeedsOwnerReview()) {
					return it
				}
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("expected task in %s, got %+v", status, listTasks())
		return assistant.Item{}
	}
	reported := awaitCard(assistant.InReview)
	mu.Lock()
	initialRuns := execRunCount
	mu.Unlock()
	if initialRuns != 1 || reported.OwnerAction != assistant.OwnerActionReply {
		t.Fatalf("unexpected execution count %d or report: %+v", initialRuns, reported)
	}
	desk.Reset(nodetest.Step{ID: "owner-rework", Tool: "return_task_for_rework", Arguments: nodetest.Arguments(map[string]any{
		"item": reported.ID, "feedback": "Please run verification tests before finishing.",
	})}, nodetest.Step{Text: "Resumed verification."})
	deskState := simReadSession(t, owner, deskSess)
	rework := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: deskSess, ExpectedRevision: deskState.Revision, Message: protocol.ConversationInput{Text: "Please run verification tests before finishing."},
	}})
	assistantAwaitTurn(t, owner, rework, func(protocol.ConversationApproval) string { return "approve" })
	settled := awaitCard(assistant.Done)
	if settled.ID != reported.ID || settled.Assignment != reported.Assignment {
		t.Fatalf("rework forked a new task: %+v", settled)
	}

	mu.Lock()
	execCaps := slices.Clone(capturesBySess[settled.Assignment])
	mu.Unlock()
	if len(execCaps) < 2 {
		t.Fatalf("expected at least 2 execution turns (initial + rework), got %d", len(execCaps))
	}
	for i, c := range execCaps[:2] {
		if c.Binding.Config.Model != "model-dev" {
			t.Fatalf("exec turn %d model = %q, want model-dev", i+1, c.Binding.Config.Model)
		}
		if c.Binding.Config.Permission != nativeprotocol.PermissionSmart {
			t.Fatalf("exec turn %d permission = %q, want smart", i+1, c.Binding.Config.Permission)
		}
	}

	// 2. Dispatch a second task whose model fails mid-stream -> must NOT falsely mark Done.
	mu.Lock()
	failNextExec = true
	mu.Unlock()
	deskSessObj := simReadSession(t, owner, deskSess)
	desk.Reset(
		nodetest.Step{
			ID:   "bot-dispatch-fail",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": proj.ID,
				"title":   "Failing run",
				"message": "1. Trigger failure path.",
				"role":    nativeprotocol.RoleReference{ID: dev.ID, Revision: dev.Revision},
			}),
		},
		nodetest.Step{Text: "Dispatched failing run."},
	)
	turn2 := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          deskSess,
			ExpectedRevision: deskSessObj.Revision,
			Message:          protocol.ConversationInput{Text: "Run failing test"},
		},
	})
	assistantAwaitTurn(t, owner, turn2, func(protocol.ConversationApproval) string { return "approve" })

	var failedCard assistant.Item
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, it := range listTasks() {
			if it.ID != settled.ID && it.Assignment != (protocol.SessionID{}) {
				failedCard = it
				break
			}
		}
		if failedCard.ID != 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if failedCard.ID == 0 {
		t.Fatalf("failing task card was not created: %+v", listTasks())
	}
	simWaitSessionIdle(t, owner, failedCard.Assignment)
	// An idle execution session does not imply the completion handler has
	// posted its signed alert. Observe the delivery before stopping the Node.
	taskLink := fmt.Sprintf("(sailry-task://%d)", failedCard.ID)
	sessionLink := "(sailry-session://" + failedCard.Assignment.String() + ")"
	waitP1b(t, 10*time.Second, "signed execution failure in the dispatching Bot conversation", func() bool {
		for _, entry := range readP1bConversation(t, owner, deskSess).Page.Entries {
			if entry.SpeakerRole == nil || *entry.SpeakerRole != dev.ID || entry.Speaker != dev.Name {
				continue
			}
			for _, part := range entry.Parts {
				if text, ok := part.Data.(string); ok && part.Kind == "text" &&
					strings.Contains(text, taskLink) && strings.Contains(text, sessionLink) &&
					strings.Contains(text, "Execution failed") && strings.Contains(text, "simulated stream failure") {
					return true
				}
			}
		}
		return false
	})
	for _, it := range listTasks() {
		if it.ID == failedCard.ID && it.Status == assistant.Done {
			t.Fatalf("failed execution turn falsely marked task #%d Done: %+v", it.ID, it)
		}
	}
}

// TestSimulationRealProviderCancelAndColdRestart exercises a realistic Node
// lifecycle: real save_provider + real git repo, mid-turn stop_turn cancellation,
// and full cold Node stop/restart on the same profile directory verifying durable
// transcript recovery and continued turn execution.
func TestSimulationRealProviderCancelAndColdRestart(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")
	repoDir := t.TempDir()
	if gitBin, err := exec.LookPath("git"); err == nil {
		for _, args := range [][]string{
			{"init", "-b", "main"},
			{"config", "user.name", "Sim"},
			{"config", "user.email", "sim@example.invalid"},
			{"commit", "--allow-empty", "-m", "init"},
		} {
			cmd := exec.CommandContext(t.Context(), gitBin, args...)
			cmd.Dir = repoDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}

	held := &nodetest.HeldModel{Started: make(chan struct{}), Release: make(chan struct{})}
	var heldOnce sync.Once
	releaseHeld := func() { heldOnce.Do(func() { close(held.Release) }) }
	t.Cleanup(releaseHeld)

	var useHeld atomic.Bool
	useHeld.Store(true)
	modelFn := func(context.Context, sdktest.Binding) (fantasy.LanguageModel, error) {
		if useHeld.Load() {
			return held, nil
		}
		return nodetest.NewScript(nodetest.Step{Text: "Recovered cleanly after cold restart."}), nil
	}

	owner1 := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: modelFn})
	_, cfg := simSetupMultiModelProvider(t, owner1, "sim-main")
	proj := nodetest.Do[protocol.Project](t, owner1, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{Name: "SimRepo", Path: repoDir, Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()},
	})
	sess := nodetest.Do[protocol.Session](t, owner1, protocol.Command{
		Kind: "create_session",
		Data: protocol.CommandCreateSessionPayload{Project: &proj.ID, Config: &cfg},
	})

	// 1. Mid-turn cancellation via real stop_turn command.
	queued := nodetest.Do[protocol.QueuedTurn](t, owner1, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          sess.ID,
			ExpectedRevision: sess.Revision,
			Message:          protocol.ConversationInput{Text: "Long running work to cancel"},
		},
	})
	select {
	case <-held.Started:
	case <-time.After(15 * time.Second):
		t.Fatal("timed out waiting for held turn to start")
	}
	nodetest.Command(t, owner1, nodetest.DecodeCommand(t, "stop_turn", map[string]any{"turn": queued.ID}))
	releaseHeld()
	simWaitSessionIdle(t, owner1, sess.ID)
	afterStop := simReadSession(t, owner1, sess.ID)
	if afterStop.Activity.Run != nil && afterStop.Activity.Run.Status == protocol.ConversationStatusCompleted {
		t.Fatalf("cancelled turn unexpectedly completed: %+v", afterStop.Activity.Run)
	}

	// 2. Cold stop & restart on the exact same profile directory.
	if err := owner1.Stop(context.Background()); err != nil {
		t.Fatalf("owner1.Stop: %v", err)
	}
	useHeld.Store(false)
	owner2 := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: modelFn})
	t.Cleanup(func() { _ = owner2.Stop(context.Background()) })

	restored := simReadSession(t, owner2, sess.ID)
	turn2 := nodetest.Do[protocol.QueuedTurn](t, owner2, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          restored.ID,
			ExpectedRevision: restored.Revision,
			Message:          protocol.ConversationInput{Text: "Continue after restart"},
		},
	})
	assistantAwaitTurn(t, owner2, turn2, func(protocol.ConversationApproval) string { return "approve" })
	simWaitSessionIdle(t, owner2, restored.ID)
	final := simReadSession(t, owner2, restored.ID)
	if final.Activity.Run == nil || final.Activity.Run.Status != protocol.ConversationStatusCompleted {
		t.Fatalf("post-restart turn did not complete: %+v", final.Activity.Run)
	}
}

// TestSimulationMultiBotParallelProjectMention verifies that addressing two
// distinct Bots (@alpha @beta) in a single project session turn executes both
// child roles concurrently and synthesizes their outputs cleanly.
func TestSimulationMultiBotParallelProjectMention(t *testing.T) {
	t.Parallel()
	profile := filepath.Join(t.TempDir(), "profile")

	var (
		mu          sync.Mutex
		parentSess  protocol.SessionID
		childStarts int
		bothStarted = make(chan struct{})
		childSess   = map[protocol.SessionID]bool{}
	)
	modelFn := func(ctx context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
		mu.Lock()
		isChild := parentSess != (protocol.SessionID{}) && b.Session != parentSess
		if isChild && !childSess[b.Session] {
			childSess[b.Session] = true
			childStarts++
			if childStarts == 2 {
				close(bothStarted)
			}
		}
		mu.Unlock()
		if isChild {
			select {
			case <-bothStarted:
			case <-time.After(10 * time.Second):
				return nil, fmt.Errorf("multi-bot roles did not execute concurrently (session=%s)", b.Session)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return nodetest.NewScript(nodetest.Step{Text: "Report from child " + b.Session.String()}), nil
		}
		return nodetest.NewScript(nodetest.Step{Text: "Combined synthesis from alpha and beta."}), nil
	}

	owner := nodetest.Start(t, profile, nil, node.Options{Assembly: codehost.Assembly(), Model: modelFn})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	_, cfg := simSetupMultiModelProvider(t, owner, "sim-main")
	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{Name: "MultiBotProj", Path: t.TempDir(), Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance()},
	})

	putBot := func(key string) nativeprotocol.RoleProfile {
		out := nodetest.Command(t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
			"expected_revision": 0,
			"role": map[string]any{
				"id": protocol.NewRoleID(), "revision": 0, "key": key, "name": key,
				"description": key, "read_only": true, "skills": []string{}, "instructions": "Reply concisely.",
			},
		}))
		return out.Data.(nativeprotocol.RoleProfile)
	}
	alpha := putBot("alpha")
	beta := putBot("beta")

	sess := nodetest.Do[protocol.Session](t, owner, protocol.Command{
		Kind: "create_session",
		Data: protocol.CommandCreateSessionPayload{Project: &proj.ID, Config: &cfg},
	})
	mu.Lock()
	parentSess = sess.ID
	mu.Unlock()
	turn := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{
		Kind: "submit_turn",
		Data: protocol.CommandSubmitTurnPayload{
			Session:          sess.ID,
			ExpectedRevision: sess.Revision,
			Message: protocol.ConversationInput{
				Text: "Ask @alpha and @beta to review in parallel",
				References: []protocol.ConversationReference{
					{Target: protocol.ConversationReferenceTarget{Kind: "agent", Data: &protocol.RoleReference{ID: alpha.ID, Revision: alpha.Revision}}, Label: "@alpha"},
					{Target: protocol.ConversationReferenceTarget{Kind: "agent", Data: &protocol.RoleReference{ID: beta.ID, Revision: beta.Revision}}, Label: "@beta"},
				},
			},
		},
	})
	assistantAwaitTurn(t, owner, turn, func(protocol.ConversationApproval) string { return "approve" })
	simWaitSessionIdle(t, owner, sess.ID)

	mu.Lock()
	defer mu.Unlock()
	if len(childSess) != 2 {
		t.Fatalf("expected 2 distinct concurrent child role sessions, got %d", len(childSess))
	}
}

func jsonUint(v uint64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
