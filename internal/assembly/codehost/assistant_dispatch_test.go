package codehost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"charm.land/fantasy"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

const (
	dispatchProjectTask = "dispatch_project_task"
	listProjectTasks    = "list_project_tasks"
)

func TestAssistantDispatchAndReadCurrentBotProgress(t *testing.T) {
	const title, task = "Review fixture checklist", "Inspect the fixture checklist and report omissions."
	list := func(id string) nodetest.Step {
		return nodetest.Step{ID: id, Tool: listProjectTasks, Arguments: nodetest.Arguments(struct{}{})}
	}
	initialList := list("initial-progress")
	bot := nodetest.NewScript(initialList, nodetest.Step{})
	plan := func(id, state string) nodetest.Step {
		return nodetest.Step{ID: id, Tool: "update_plan", Arguments: nodetest.Arguments(map[string]any{
			"title": nil, "steps": []map[string]string{{"description": "Review checklist findings", "state": state}},
		})}
	}
	worker := nodetest.NewScript(nodetest.Step{ID: "worker-command", Tool: "run_command", Arguments: nodetest.Arguments(map[string]any{
		"command": "touch worker-write.marker", "access": "unrestricted", "description": "Fixture execution permission check",
	})}, nodetest.Step{ID: "project-child", Tool: "spawn_agent", Arguments: nodetest.Arguments(map[string]any{
		"task": "Read the checklist for an independent opinion.", "overlap": false,
	})}, plan("review-plan", "pending"), nodetest.Step{Text: "Checking the findings."},
		plan("review-done", "completed"), nodetest.Step{})
	child := nodetest.NewScript(nodetest.Step{})
	otherList := list("other-bot-progress")
	otherBot := nodetest.NewScript(otherList, nodetest.Step{})
	models := []fantasy.LanguageModel{bot, worker, child, otherBot}
	bindings := make(map[protocol.SessionID]fantasy.LanguageModel)
	var mu sync.Mutex
	owner := nodetest.Start(t, filepath.Join(t.TempDir(), "profile"), nil, node.Options{
		Assembly: codehost.Assembly(),
		Model: func(_ context.Context, binding sdktest.Binding) (fantasy.LanguageModel, error) {
			mu.Lock()
			defer mu.Unlock()
			if model, ok := bindings[binding.Session]; ok {
				return model, nil
			}
			if len(bindings) >= len(models) {
				return nil, &protocol.Fault{Code: protocol.ErrorCodeUnavailable, Message: "unexpected fixture session"}
			}
			model := models[len(bindings)]
			bindings[binding.Session] = model
			return model, nil
		},
	})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	projectRoot := t.TempDir()
	project := nodetest.Do[protocol.Project](t, owner, protocol.Command{Kind: "create_project", Data: protocol.ProjectsDraft{
		Name: "Private checklist project", Path: projectRoot, Source: protocol.ProjectsSource{Kind: "local"}, Appearance: protocol.DefaultProjectsAppearance(),
	}})
	config := nodetest.SessionConfig(t, owner, 200000, protocol.PermissionFull)
	config.Mode = protocol.WorkModeFlagship
	// The independent worker takes its execution mode from the user's project
	// defaults, not from the source discussion's hidden mode selection.
	nodetest.SeedDefaults(t, owner, config)
	startBot := func(message protocol.ConversationInput) protocol.QueuedTurn {
		t.Helper()
		return nodetest.Do[protocol.QueuedTurn](t, owner, nodetest.DecodeCommand(t, "start_session", map[string]any{
			"title": "Bot discussion", "config": config, "use_explicit_config": true, "message": message, "execution": "model",
			"association": map[string]any{"namespace": "sailry-code", "kind": "group_chat", "id": "sailry"},
		}))
	}
	discussion := startBot(protocol.ConversationInput{
		Text: "Discuss this project and tell me whether any work is already in progress. Do not start work.",
		References: []protocol.ConversationReference{{Label: project.Name, Target: protocol.ConversationReferenceTarget{
			Kind: "project_ref", Data: &project.ID,
		}}},
	})
	if tasks := assistantTaskList(t, owner, discussion, initialList.ID); len(tasks) != 0 || len(nodetest.Snapshot(t, owner).Sessions) != 1 {
		t.Fatalf("a project mention, discussion or progress read started work: %+v", tasks)
	}
	source := readAssistantSession(t, owner, discussion.Session)
	if source.Project != nil || source.Association == nil || source.Config.Permission != protocol.PermissionAsk {
		t.Fatalf("the project mention changed the discussion scope: %+v", source)
	}

	dispatch := nodetest.Step{ID: "denied-dispatch", Tool: dispatchProjectTask, Arguments: nodetest.Arguments(map[string]any{
		"project": project.ID, "title": title, "message": task,
	})}
	initialPrompt := "Dispatch this checklist review to the project."
	confirm := func(a protocol.ConversationApproval) {
		t.Helper()
		if a.Source != protocol.ConversationApprovalSourceUser || a.CanRemember || a.Session != source.ID {
			t.Fatalf("dispatch approval is not a one-time user decision for the bot: %+v", a)
		}
		if sessions := nodetest.Snapshot(t, owner).Sessions; len(sessions) != 1 {
			t.Fatalf("a project conversation existed before confirmation: %+v", sessions)
		}
	}
	bot.Reset(dispatch, nodetest.Step{})
	denied := submitAssistantTurn(t, owner, source.ID, initialPrompt)
	assistantAwaitTurn(t, owner, denied, func(a protocol.ConversationApproval) string { confirm(a); return "deny" })
	if got := len(nodetest.Snapshot(t, owner).Sessions); got != 1 {
		t.Fatalf("denied dispatch created a session: count %d", got)
	}

	dispatch.ID = "confirmed-dispatch"
	bot.Reset(dispatch, nodetest.Step{})
	dispatchTurn := nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: source.ID, ExpectedRevision: readAssistantSession(t, owner, source.ID).Revision, Message: protocol.ConversationInput{Text: initialPrompt, LongTask: true},
	}})
	confirmed := false
	assistantAwaitTurn(t, owner, dispatchTurn, func(a protocol.ConversationApproval) string {
		confirm(a)
		confirmed = true
		return "approve"
	})
	if !confirmed {
		t.Fatal("dispatch bypassed explicit confirmation")
	}
	dispatched := readAssistantToolResult[nativeprotocol.ProjectTaskProgress](t, owner, dispatchTurn, dispatch.ID, dispatchProjectTask)
	if dispatched.Source != source.ID || dispatched.SourceTurn != dispatchTurn.ID || dispatched.Project != project.ID {
		t.Fatalf("node did not link dispatched work to the exact source: %+v", dispatched)
	}
	work := readAssistantSession(t, owner, dispatched.Session)
	if work.ID == source.ID || work.Delegation != nil || work.Project == nil || *work.Project != project.ID ||
		work.Worktree != nodetest.MainWorktree(t, owner, project.ID) || work.Activity.Title != title ||
		work.ProjectTask == nil || work.ProjectTask.Source != source.ID || work.ProjectTask.SourceTurn != dispatchTurn.ID || work.ProjectTask.Turn != dispatched.Turn {
		t.Fatalf("dispatch did not start an independent project conversation: %+v", work)
	}
	if work.Config.Permission == protocol.PermissionFull {
		t.Fatal("the independent worker inherited Full permission")
	}
	workerApprovals := 0
	assistantAwaitTurn(t, owner, protocol.QueuedTurn{ID: dispatched.Turn, Session: work.ID}, func(a protocol.ConversationApproval) string {
		if a.Session != work.ID || a.Turn != dispatched.Turn || a.Source != protocol.ConversationApprovalSourceUser {
			t.Fatalf("execution approval not bound to the independent worker: %+v", a)
		}
		workerApprovals++
		return "deny"
	})
	if _, err := os.Stat(filepath.Join(projectRoot, "worker-write.marker")); !errors.Is(err, os.ErrNotExist) || workerApprovals != 1 {
		t.Fatalf("dispatch approval must not authorize the worker command: approvals=%d file=%v", workerApprovals, err)
	}
	current := readAssistantSession(t, owner, source.ID)
	if current.Project != nil || current.Worktree != source.Worktree || !reflect.DeepEqual(current.Association, source.Association) ||
		!reflect.DeepEqual(current.Config, source.Config) || !reflect.DeepEqual(current.Roles, source.Roles) {
		t.Fatalf("dispatch changed the original discussion: before=%+v, after=%+v", source, current)
	}
	var nested protocol.SessionID
	for _, session := range nodetest.Snapshot(t, owner).Sessions {
		if session.Delegation != nil && *session.Delegation != nil && (*session.Delegation).Session == work.ID {
			nested = session.ID
		}
	}
	if nested == (protocol.SessionID{}) || len(child.Requests()) != 1 {
		t.Fatal("the independent project conversation could not delegate in its own project")
	}
	if len(worker.Requests()) != 6 || len(bot.Requests()) != 2 {
		t.Fatalf("only the project worker should continue the open plan: worker=%d bot=%d", len(worker.Requests()), len(bot.Requests()))
	}
	for _, request := range worker.Requests() {
		if slices.Contains(request, dispatchProjectTask) || slices.Contains(request, listProjectTasks) {
			t.Fatalf("project conversation received bot-only tools: %v", request)
		}
	}

	workList := list("dispatched-work-progress")
	bot.Reset(workList, nodetest.Step{})
	progress := assistantTaskList(t, owner, submitAssistantTurn(t, owner, source.ID, "How is the dispatched project task doing?"), workList.ID)
	if len(progress) != 1 || progress[0].Session != work.ID || progress[0].Project != project.ID || progress[0].Source != source.ID ||
		progress[0].Turn != dispatched.Turn || progress[0].SourceTurn != dispatched.SourceTurn || progress[0].Status != protocol.ConversationStatusCompleted || progress[0].Title != title {
		t.Fatalf("bot progress did not reflect the real work or included its subagent %s: %+v", nested, progress)
	}
	if tasks := assistantTaskList(t, owner, startBot(protocol.ConversationInput{Text: "Check work from this bot conversation."}), otherList.ID); len(tasks) != 0 {
		t.Fatalf("a separate bot conversation can see the dispatched work: %+v", tasks)
	}
	if sessions := nodetest.Snapshot(t, owner).Sessions; len(sessions) != 4 {
		t.Fatalf("a progress read admitted new work: %+v", sessions)
	}

	// Simulate loss of access for this authenticated caller after admission.
	if err := sdktest.Inspect(owner).Store().Node.Write(t.Context(), func(db *sql.Conn) error {
		user, err := sdktest.CreateUser(t.Context(), db, "Private project owner")
		if err != nil {
			return err
		}
		_, err = db.ExecContext(t.Context(), "UPDATE projects SET owner=?1, visibility='private' WHERE id=?2", user.ID.String(), project.ID.String())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	privateList := list("revoked-project-progress")
	bot.Reset(privateList, nodetest.Step{})
	if tasks := assistantTaskList(t, owner, submitAssistantTurn(t, owner, source.ID, "Check my work again."), privateList.ID); len(tasks) != 0 {
		t.Fatalf("progress leaked work in a project the caller can no longer access: %+v", tasks)
	}
	dispatch.ID = "hidden-project-dispatch"
	bot.Reset(dispatch, nodetest.Step{})
	private := submitAssistantTurn(t, owner, source.ID, "Dispatch another checklist review to the project.")
	// Access is checked before an approval or executable request is published.
	assistantAwaitTurnStatus(t, owner, private, nil, func(run protocol.ConversationRun) {
		if run.Status != protocol.ConversationStatusFailed || run.Error == nil || run.Error.Code != protocol.ErrorCodePermissionDenied || strings.Contains(run.Error.Message, project.Name) {
			t.Fatalf("private target was not safely rejected at admission: %+v", run)
		}
	})
}

func assistantTaskList(t *testing.T, owner *node.Node, turn protocol.QueuedTurn, callID string) []nativeprotocol.ProjectTaskProgress {
	t.Helper()
	assistantAwaitTurn(t, owner, turn, nil)
	result := readAssistantToolResult[nativeprotocol.ProjectTaskPage](t, owner, turn, callID, listProjectTasks)
	if result.Tasks == nil {
		t.Fatal("list_project_tasks did not return a tasks array")
	}
	return result.Tasks
}

func readAssistantToolResult[T any](t *testing.T, owner *node.Node, turn protocol.QueuedTurn, callID, tool string) T {
	t.Helper()
	responses := detachedToolResponses(t, owner, turn.Session, turn.ID)
	response := responses[callID]
	if response == nil {
		t.Fatalf("missing %s response for call %q in turn %s; recorded response IDs: %v", tool, callID, turn.ID, slices.Sorted(maps.Keys(responses)))
	}
	if response.Status != sdktest.ToolSuccess || response.Name != tool {
		t.Fatalf("%s call %q did not run successfully: %+v", tool, callID, response)
	}
	var result T
	if err := json.Unmarshal(response.Result.Value, &result); err != nil {
		t.Fatalf("decode %s result %s: %v", tool, response.Result.Value, err)
	}
	return result
}

func readAssistantSession(t *testing.T, owner *node.Node, id protocol.SessionID) protocol.Session {
	t.Helper()
	for _, session := range nodetest.Snapshot(t, owner).Sessions {
		if session.ID == id {
			return session
		}
	}
	t.Fatalf("no accessible session %s", id)
	return protocol.Session{}
}

func submitAssistantTurn(t *testing.T, owner *node.Node, id protocol.SessionID, text string) protocol.QueuedTurn {
	t.Helper()
	session := readAssistantSession(t, owner, id)
	return nodetest.Do[protocol.QueuedTurn](t, owner, protocol.Command{Kind: "submit_turn", Data: protocol.CommandSubmitTurnPayload{
		Session: id, ExpectedRevision: session.Revision, Message: protocol.ConversationInput{Text: text},
	}})
}

func assistantAwaitTurn(t *testing.T, owner *node.Node, turn protocol.QueuedTurn, decide func(protocol.ConversationApproval) string) {
	t.Helper()
	assistantAwaitTurnStatus(t, owner, turn, decide, func(run protocol.ConversationRun) {
		if run.Status != protocol.ConversationStatusCompleted {
			t.Fatalf("fixture turn failed: %+v", run)
		}
	})
}

func assistantAwaitTurnStatus(t *testing.T, owner *node.Node, turn protocol.QueuedTurn, decide func(protocol.ConversationApproval) string, check func(protocol.ConversationRun)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), nodetest.Wait)
	defer cancel()
	changes, err := owner.Subscribe(ctx, owner.ID(), protocol.Topic{Kind: "node"})
	if err != nil {
		t.Fatal(err)
	}
	defer changes.Close()
	seen := make(map[protocol.ApprovalID]bool)
	for {
		var history protocol.ConversationHistory
		if err := sdktest.Inspect(owner).Store().Node.Read(ctx, func(db *sql.Conn) error {
			var err error
			history, err = sdktest.ReadConversation(ctx, db, turn.Session, nil, 100)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, a := range history.Page.Approvals {
			if a.Turn != turn.ID || a.State != protocol.ConversationApprovalStatePending || seen[a.ID] {
				continue
			}
			if decide == nil {
				t.Fatalf("unexpected approval: %+v", a)
			}
			seen[a.ID] = true
			nodetest.Command(t, owner, protocol.Command{Kind: "resolve_approval", Data: protocol.CommandResolveApprovalPayload{
				Session: turn.Session, Approval: a.ID, Decision: protocol.ConversationDecision{Kind: decide(a)},
			}})
		}
		for _, run := range history.Page.Runs {
			if run.Turn != turn.ID {
				continue
			}
			switch run.Status {
			case protocol.ConversationStatusCompleted, protocol.ConversationStatusFailed, protocol.ConversationStatusCancelled, protocol.ConversationStatusInterrupted:
				check(run)
				return
			}
		}
		if _, err := changes.Next(ctx); err != nil {
			t.Fatalf("turn %s did not complete: %v", turn.ID, err)
		}
	}
}
