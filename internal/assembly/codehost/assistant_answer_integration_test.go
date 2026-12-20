package codehost_test

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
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

// TestAnswerTaskQuestionFromGroupChatAndCardAnswerRPC exercises the real Harness
// Node + bot module + tasks module end to end:
//  1. A group lead Bot calling answer_task_question from a SquadDeskAssociation
//     chat turn succeeds (must NOT fail with "resource access is unavailable").
//  2. Calling card_answer RPC directly on the tasks module clears NeedsInput and
//     queues a resumed turn onto the task's execution session.
func TestAnswerTaskQuestionFromGroupChatAndCardAnswerRPC(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	desk := nodetest.NewScript(nodetest.Step{})
	var (
		mu       sync.Mutex
		deskSess protocol.SessionID
	)
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if deskSess == (protocol.SessionID{}) {
				deskSess = b.Session
			}
			if b.Session == deskSess {
				return desk, nil
			}
			return nodetest.NewScript(nodetest.Step{Text: "Execution resumed and completed."}), nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	seedP1bNodeDefaults(t, owner, cfg)

	putRole := func(key string) nativeprotocol.RoleProfile {
		r := nativeprotocol.DefaultRoleProfile()
		r.ID, r.Key, r.Name = nativeprotocol.NewRoleID(), key, key
		return nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": r, "expected_revision": 0}))
	}
	lead, worker := putRole("lead"), putRole("worker")
	squad := nativeprotocol.DefaultTeamProfile()
	squad.ID, squad.Name, squad.Key = nativeprotocol.NewTeamID(), "Dev Squad", "dev-squad"
	squad.Lead = &lead.ID
	squad.Members = []nativeprotocol.RoleID{lead.ID, worker.ID}
	squad = nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": squad, "expected_revision": 0}))

	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{
			Name:       "Aula",
			Path:       t.TempDir(),
			Source:     protocol.ProjectsSource{Kind: "local"},
			Appearance: protocol.DefaultProjectsAppearance(),
		},
	})

	assoc := map[string]any{"namespace": "sailry-code", "kind": assistant.SquadDeskAssociation, "id": squad.ID.String()}
	desk.Reset(
		nodetest.Step{
			ID:   "dispatch-1",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": proj.ID,
				"title":   "Fix install guard",
				"message": "1. Fix install guard.",
				"role":    nativeprotocol.RoleReference{ID: worker.ID, Revision: worker.Revision},
			}),
		},
		nodetest.Step{Text: "Dispatched #T-1."},
	)
	startTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"association": assoc,
		"message":     protocol.ConversationInput{Text: "Dispatch the fix"},
	}))
	assistantAwaitTurn(t, owner, startTurn, func(protocol.ConversationApproval) string { return "approve" })

	board := assistant.NewStore(profile)
	var item assistant.Item
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		items, err := board.List()
		if err == nil && len(items) == 1 && items[0].Assignment != (protocol.SessionID{}) {
			item = items[0]
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if item.ID == 0 || item.Assignment == (protocol.SessionID{}) {
		t.Fatalf("dispatched task card with execution session not created: %+v", item)
	}

	// Binding the model only starts execution. Wait for the worker, not just
	// the lead, before creating the next question against the card revision.
	waitWorker := func(n int) {
		t.Helper()
		waitP1b(t, 10*time.Second, "worker turn completion", func() bool {
			runs := readP1bConversation(t, owner, item.Assignment).Page.Runs
			return len(runs) >= n && runs[n-1].Status == protocol.ConversationStatusCompleted
		})
	}
	// The completed run is visible before its work report and owner pre-review
	// finish updating the card. Let both settle before staging a new question.
	waitPreReview := func() assistant.Item {
		t.Helper()
		var card assistant.Item
		waitP1b(t, 10*time.Second, "owner pre-review completion", func() bool {
			cur, ok, err := board.Item(item.ID)
			if err != nil || !ok {
				t.Fatalf("board.Item: found=%v err=%v", ok, err)
			}
			card = cur
			if card.PreReviewStatus != assistant.PreReviewPassed || !card.NeedsOwnerReview() {
				return false
			}
			// The same task and reply are reused. Only this revision's signed
			// group message proves that the current review has been delivered.
			link := fmt.Sprintf("(sailry-session://%s) r%d\n", card.Assignment, card.Revision)
			for _, entry := range readP1bConversation(t, owner, startTurn.Session).Page.Entries {
				if entry.SpeakerRole == nil || *entry.SpeakerRole != lead.ID {
					continue
				}
				for _, part := range entry.Parts {
					if text, ok := part.Data.(string); ok && part.Kind == "text" && strings.Contains(text, link) && strings.Contains(text, "Execution resumed and completed.") {
						return true
					}
				}
			}
			return false
		})
		return card
	}
	waitWorker(1)
	cur := waitPreReview()
	var err error
	if cur.Status != assistant.InProgress {
		cur, err = board.Move(cur.ID, cur.Revision, assistant.InProgress)
		if err != nil {
			t.Fatalf("Move InProgress: %v", err)
		}
	}
	cur, _, err = board.MarkNeedsInputWithOptionsDelta(cur.ID, cur.Revision, "Allow sibling repo edit?", []string{"Option A", "Option B"})
	if err != nil {
		t.Fatalf("MarkNeedsInputWithOptionsDelta: %v", err)
	}

	// 1. Real group-chat lead calls answer_task_question -> must succeed without permission_denied.
	desk.Reset(
		nodetest.Step{
			ID:   "ans-1",
			Tool: "answer_task_question",
			Arguments: nodetest.Arguments(map[string]any{
				"session": cur.Assignment.String(),
				"answer":  "Option B",
			}),
		},
		nodetest.Step{Text: "Forwarded answer to #T-1."},
	)
	replyTurn := submitAssistantTurn(t, owner, startTurn.Session, "Choose Option B")
	assistantAwaitTurn(t, owner, replyTurn, func(protocol.ConversationApproval) string { return "approve" })

	obs, _ := desk.Observation("ans-1")
	if strings.Contains(obs, "permission_denied") || strings.Contains(obs, "resource access is unavailable") {
		t.Fatalf("answer_task_question from group chat failed with permission error: %s", obs)
	}
	waitWorker(2)
	afterTool, ok, err := board.Item(cur.ID)
	if err != nil || !ok || afterTool.NeedsInput != "" {
		t.Fatalf("expected NeedsInput cleared after answer_task_question, got item=%+v err=%v", afterTool, err)
	}

	// 2. Re-arm NeedsInput and invoke direct card_answer RPC.
	afterTool = waitPreReview()
	if afterTool.Status != assistant.InProgress {
		afterTool, err = board.Move(afterTool.ID, afterTool.Revision, assistant.InProgress)
		if err != nil {
			t.Fatalf("Move InProgress 2: %v", err)
		}
	}
	armed, _, err := board.MarkNeedsInputWithOptionsDelta(afterTool.ID, afterTool.Revision, "Confirm second step?", []string{"Yes", "No"})
	if err != nil {
		t.Fatalf("MarkNeedsInputWithOptionsDelta 2: %v", err)
	}
	res, fault := callAssistantBoard[assistant.Item](t, owner, "card_answer", proj.ID, map[string]any{
		"item":     armed.ID,
		"revision": armed.Revision,
		"answer":   "Yes",
	})
	if fault != nil {
		t.Fatalf("card_answer RPC failed: %+v", fault)
	}
	if res.NeedsInput != "" {
		t.Fatalf("card_answer RPC did not clear NeedsInput: %+v", res)
	}
	waitWorker(3)
	waitPreReview()
}

// TestDispatchWithOrchestrationAndContinueDoneTask exercises the real Harness
// Node + bot + tasks assembly end to end for:
//  1. dispatch_project_task with orchestration args (resolves) must NOT abort
//     the Bot turn on strict Harness approval decoding.
//  2. Continuing a Done task via dispatch_project_task(item, role) must NOT
//     stall on manual approval, must switch Bot in-place, and must run cleanly.
func TestDispatchWithOrchestrationAndContinueDoneTask(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	desk := nodetest.NewScript(nodetest.Step{})
	var (
		mu       sync.Mutex
		deskSess protocol.SessionID
		execRuns int
	)
	owner := nodetest.Start(t, profile, nil, node.Options{
		Assembly: codehost.Assembly(),
		Model: func(_ context.Context, b sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if deskSess == (protocol.SessionID{}) {
				deskSess = b.Session
			}
			if b.Session == deskSess {
				return desk, nil
			}
			execRuns++
			return nodetest.NewScript(nodetest.Step{Text: "Task work completed."}), nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })

	cfg := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionAsk)
	seedP1bNodeDefaults(t, owner, cfg)

	putRole := func(key string) nativeprotocol.RoleProfile {
		r := nativeprotocol.DefaultRoleProfile()
		r.ID, r.Key, r.Name = nativeprotocol.NewRoleID(), key, key
		return nodetest.Do[nativeprotocol.RoleProfile](t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{"role": r, "expected_revision": 0}))
	}
	lead, arch, dev := putRole("lead"), putRole("architect"), putRole("fullstack")
	squad := nativeprotocol.DefaultTeamProfile()
	squad.ID, squad.Name, squad.Key = nativeprotocol.NewTeamID(), "Dev Squad", "dev-squad"
	squad.Lead = &lead.ID
	squad.Members = []nativeprotocol.RoleID{lead.ID, arch.ID, dev.ID}
	squad = nodetest.Do[nativeprotocol.TeamProfile](t, owner, nodetest.DecodeCommand(t, "put_team", map[string]any{"team": squad, "expected_revision": 0}))

	proj := nodetest.Do[protocol.Project](t, owner, protocol.Command{
		Kind: "create_project",
		Data: protocol.ProjectsDraft{
			Name:       "Aula",
			Path:       t.TempDir(),
			Source:     protocol.ProjectsSource{Kind: "local"},
			Appearance: protocol.DefaultProjectsAppearance(),
		},
	})
	board := assistant.NewStore(profile)
	priorTodo, err := board.Create(assistant.Draft{
		Node:        owner.ID(),
		Project:     proj.ID,
		Title:       "Earlier open item",
		Description: "Tracked prior item",
		Owner:       "team:" + squad.ID.String(),
	})
	if err != nil {
		t.Fatalf("create prior todo: %v", err)
	}

	// 1. Dispatch with resolves=[priorTodo.ID] must succeed without aborting the Bot turn.
	assoc := map[string]any{"namespace": "sailry-code", "kind": assistant.SquadDeskAssociation, "id": squad.ID.String()}
	desk.Reset(
		nodetest.Step{
			ID:   "dispatch-orch",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project":  proj.ID,
				"title":    "Plan architecture",
				"message":  "1. Produce architecture plan.",
				"role":     nativeprotocol.RoleReference{ID: arch.ID, Revision: arch.Revision},
				"resolves": []uint64{priorTodo.ID},
			}),
		},
		nodetest.Step{Text: "Dispatched planning task."},
	)
	startTurn := nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
		"association": assoc,
		"message":     protocol.ConversationInput{Text: "Plan architecture and resolve #T-1"},
	}))
	assistantAwaitTurn(t, owner, startTurn, func(protocol.ConversationApproval) string { return "approve" })

	obsDispatch, _ := desk.Observation("dispatch-orch")
	if strings.Contains(obsDispatch, "invalid project task arguments") || strings.Contains(obsDispatch, "permission_denied") {
		t.Fatalf("dispatch_project_task with resolves failed: %s", obsDispatch)
	}

	var dispatched assistant.Item
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		items, err := board.List()
		if err == nil {
			for _, it := range items {
				if it.ID != priorTodo.ID && it.Assignment != (protocol.SessionID{}) {
					dispatched = it
					break
				}
			}
		}
		if dispatched.ID != 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if dispatched.ID == 0 {
		t.Fatal("dispatched task with resolves was not created")
	}

	// Wait for the initial execution run to finish, then mark the task Done.
	deadline = time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := execRuns
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, ok, err := board.Item(dispatched.ID)
	if err != nil || !ok {
		t.Fatalf("board.Item: found=%v err=%v", ok, err)
	}
	if cur.Status != assistant.Done {
		cur, err = board.Move(cur.ID, cur.Revision, assistant.Done)
		if err != nil {
			t.Fatalf("Move Done: %v", err)
		}
	}

	// 2. Continue the Done task switching Bot from arch -> dev WITHOUT any manual approval!
	desk.Reset(
		nodetest.Step{
			ID:   "continue-done",
			Tool: dispatchProjectTask,
			Arguments: nodetest.Arguments(map[string]any{
				"project": proj.ID,
				"item":    cur.ID,
				"message": "1. Implement the approved architecture plan.",
				"role":    nativeprotocol.RoleReference{ID: dev.ID, Revision: dev.Revision},
			}),
		},
		nodetest.Step{Text: "Switched to fullstack dev on existing task."},
	)
	contTurn := submitAssistantTurn(t, owner, startTurn.Session, "Hand off to fullstack dev")
	manualApprovals := 0
	assistantAwaitTurn(t, owner, contTurn, func(protocol.ConversationApproval) string {
		manualApprovals++
		return "approve"
	})
	if manualApprovals != 0 {
		t.Fatalf("continuing an existing task unexpectedly prompted for %d manual approval(s)", manualApprovals)
	}
	obsCont, _ := desk.Observation("continue-done")
	if strings.Contains(obsCont, "not in review") || strings.Contains(obsCont, "permission_denied") || strings.Contains(obsCont, "invalid_request") {
		t.Fatalf("continuing Done task failed: %s", obsCont)
	}
	if !strings.Contains(obsCont, `"reused_session":true`) {
		t.Fatalf("expected in-place session reuse on Done task continuation, got: %s", obsCont)
	}
}
