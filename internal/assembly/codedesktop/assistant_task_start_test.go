package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"charm.land/fantasy"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	taskprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantBoardStartsOwnedTaskAndAcceptsReportedDelivery(t *testing.T) {
	const (
		title      = "Verify the entire desktop release package and document the reproducible offline installation procedure"
		brief      = "Review the generated package."
		acceptance = "The package contains the license."
		roleName   = "Package reviewer"
		report     = "The license is present in the package."
		reportTool = "report_project_task"
	)
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{ID: "delivery", Tool: reportTool, Arguments: nodetest.Arguments(map[string]string{
		"state": "submitted", "detail": report,
	})}, nodetest.Step{}, nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	role := assistantTaskFixtureRole(t, owner, roleName)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1760, 910)
	project := w.CreateProject("Package project", t.TempDir())
	store := workitems.NewStore(profile)
	seed, err := store.Create(workitems.Draft{Node: owner.ID(), Project: project.ID, Title: title, Description: brief,
		AcceptanceCriteria: acceptance, Owner: "role:" + role.String()})
	if err != nil {
		t.Fatal(err)
	}
	w.App.Navigate(assistant.PageID)
	awaitAssistantCardInLane(w, seed, "To do")
	w.Await("the card did not show the selected primary owner", func() bool {
		main, _ := assistantColumns(w)
		return assistantColumnText(w, main, roleName) && assistantColumnText(w, main, brief)
	})
	w.Click(awaitAssistantItemAction(w, seed, title, false))
	awaitAssistantUnlinkedTaskDetails(w, seed)
	projectAt100, hasProject := assistantTextBounds(w, assistantTaskModal(w), project.Name)
	numberAt100, shown := assistantTextBounds(w, assistantTaskModal(w), assistantItemNumber(seed))
	if !hasProject || !shown || numberAt100.X < projectAt100.X+projectAt100.W {
		t.Fatalf("the project and task number tag were not visible at normal text size: project=%v(%t) number=%v(%t)", projectAt100, hasProject, numberAt100, shown)
	}
	w.Tester.SetSize(690, 910)
	w.App.Settings.ViewZoom = 2 // 125%, constructing a narrower pane at a larger text size.
	w.Await("the full task title did not wrap inside the narrow details pane at 125%", func() bool {
		pane := assistantTaskModal(w)
		heading, hasTitle := assistantTextBounds(w, pane, title)
		projLine, hasProj := assistantTextBounds(w, pane, project.Name)
		number, hasNumber := assistantTextBounds(w, pane, assistantItemNumber(seed))
		return pane.W > 0 && pane.W <= w.Bounds().W && hasTitle && hasProj && hasNumber &&
			number.X >= projLine.X+projLine.W &&
			heading.H >= 2*projLine.H && projLine.H >= projectAt100.H*1.15 &&
			number.H >= numberAt100.H*1.15
	})
	w.App.Settings.ViewZoom = 0
	w.Tester.SetSize(1760, 910)
	start := awaitAssistantDetailsButton(w, assistantTaskLabel("start"))
	w.Await("the seeded project and primary role were not shown in task details", func() bool {
		details := assistantTaskModal(w)
		return assistantColumnText(w, details, project.Name) && assistantColumnText(w, details, roleName)
	})
	if state := nodetest.Snapshot(t, owner); len(state.Sessions) != 0 || len(state.Turns) != 0 || len(script.Requests()) != 0 {
		t.Fatal("selecting the task started work before Start")
	}
	w.Click(start)

	var delivered workitems.Item
	w.Await("Desktop Start did not deliver the same card through a Node report", func() bool {
		items, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || items[0].ID != seed.ID || items[0].Node != seed.Node || items[0].Project != seed.Project ||
			items[0].Title != seed.Title || items[0].Description != seed.Description || items[0].AcceptanceCriteria != seed.AcceptanceCriteria ||
			items[0].CreatedAt != seed.CreatedAt || items[0].Owner != seed.Owner || items[0].Session != (protocol.SessionID{}) {
			t.Fatalf("Start replaced or duplicated the seeded card: %+v", items)
		}
		delivered = items[0]
		return delivered.Status == workitems.InReview && delivered.Delivery == report && delivered.ExecutionState == workitems.ExecutionDelivered &&
			delivered.Assignment != (protocol.SessionID{}) && delivered.WorkID != (protocol.RequestID{}) && delivered.PendingStart == ""
	})
	awaitAssistantSelectedTaskInLane(w, delivered, "In review")
	w.Await("the board did not show the submitted delivery", func() bool {
		details := assistantTaskModal(w)
		return assistantColumnText(w, details, report) && !assistantShowsConversation(w, details)
	})
	w.Await("the dispatched turn did not complete", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 1 || len(state.Turns) != 0 {
			return false
		}
		for _, session := range state.Sessions {
			return session.ID == delivered.Assignment && session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted
		}
		return false
	})
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("accept")))
	var accepted workitems.Item
	w.Await("Desktop Accept did not complete the delivered card", func() bool {
		items, err := store.List()
		if err != nil || len(items) != 1 || items[0].UpdatedAt < delivered.UpdatedAt {
			return false
		}
		want := delivered
		want.Status, want.Revision, want.UpdatedAt = workitems.Done, delivered.Revision+1, items[0].UpdatedAt
		accepted = items[0]
		return accepted == want
	})
	awaitAssistantSelectedTaskInLane(w, accepted, "Done")
	dismissAssistantTask(w, accepted)
	awaitAssistantCardInLane(w, accepted, "Done")
	w.Click(awaitAssistantItemAction(w, accepted, title, false))
	awaitAssistantTaskDetails(w, accepted)
	if items, err := store.List(); err != nil || len(items) != 1 || items[0] != accepted {
		t.Fatalf("reopening changed the accepted card: %+v (%v)", items, err)
	}
	state := nodetest.Snapshot(t, owner)
	if len(state.Sessions) != 1 || len(state.Turns) != 0 {
		t.Fatalf("reopening duplicated work: %d sessions, %d active turns", len(state.Sessions), len(state.Turns))
	}
	for _, session := range state.Sessions {
		if origin := session.ProjectTask; session.ID != delivered.Assignment || origin == nil || origin.Task == nil || *origin.Task != delivered.WorkID || origin.Source != (protocol.SessionID{}) {
			t.Fatalf("execution did not belong to the same source-free task: %+v", session)
		}
	}
	ledger := support.Result[taskprotocol.ProjectTaskWorkPage](t, w.Do(protocol.Command{Kind: "list_project_task_work", Data: &taskprotocol.ListProjectTaskWorkInput{}}))
	if ledger.NextBefore != nil || len(ledger.Tasks) != 1 {
		t.Fatalf("expected exactly one Node work receipt: %+v", ledger)
	}
	work := ledger.Tasks[0]
	if work.ID != delivered.WorkID || work.Role == nil || work.Role.ID != role || work.Project != project.ID || work.Session == nil || *work.Session != delivered.Assignment ||
		work.State != taskprotocol.ProjectTaskWorkSubmitted || work.Detail != report {
		t.Fatalf("Node did not retain the selected role's delivery: %+v", work)
	}
	requests := script.Requests()
	if len(requests) != 2 || !slices.Contains(requests[0], reportTool) {
		t.Fatalf("expected one report followed by the final response, got model requests %v", requests)
	}
}

func assistantTaskFixtureRole(t *testing.T, owner *node.Node, name string) protocol.RoleID {
	t.Helper()
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	role := protocol.NewRoleID()
	nodetest.Command(t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": role, "key": "package-reviewer", "name": name, "revision": 0, "read_only": true,
			"description": "", "skills": []string{},
			"instructions": "Review the package in the selected project.",
			"model":        map[string]any{"provider": config.Provider, "model": config.Model},
		},
	}))
	return role
}

// Complete the question turn normally, then hold the answer's turn until the
// board stops it. A simulated state or clicking Stop in the transcript would
// not exercise the task's primary action or its turn targeting.
type assistantTaskReplyModel struct {
	*nodetest.Script
	calls atomic.Int32
}

func (m *assistantTaskReplyModel) Stream(ctx context.Context, call fantasy.Call) (fantasy.StreamResponse, error) {
	if m.calls.Add(1) == 3 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return m.Script.Stream(ctx, call)
}

func TestAssistantTaskRepliesAndStopsItsExecution(t *testing.T) {
	const title = "Check the release package"
	const question = "Which architecture should the package target?"
	const answer = "Use the arm64 package."
	const roleName = "Build reviewer"
	const reportTool = "report_project_task"
	model := &assistantTaskReplyModel{Script: nodetest.NewScript(nodetest.Step{ID: "question", Tool: reportTool,
		Arguments: nodetest.Arguments(map[string]string{"state": "needs_input", "detail": question})}, nodetest.Step{}, nodetest.Step{})}
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, model, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	role := assistantTaskFixtureRole(t, owner, roleName)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1760, 910)
	project := w.CreateProject("Build project", t.TempDir())
	store := workitems.NewStore(profile)
	seed, err := store.Create(workitems.Draft{Node: owner.ID(), Project: project.ID, Title: title, Owner: "role:" + role.String()})
	if err != nil {
		t.Fatal(err)
	}
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantItemAction(w, seed, title, false))
	awaitAssistantUnlinkedTaskDetails(w, seed)
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("start")))

	var waiting workitems.Item
	w.Await("the original task did not wait for an answer after its first turn", func() bool {
		items, err := store.List()
		if err != nil || len(items) != 1 {
			t.Fatalf("expected exactly one task: %+v (%v)", items, err)
		}
		waiting = items[0]
		state := w.Controller.Snapshot()
		if waiting.ID != seed.ID || waiting.Owner != seed.Owner || waiting.Session != (protocol.SessionID{}) || waiting.Project != project.ID {
			t.Fatalf("starting work changed the original task identity: %+v", waiting)
		}
		if waiting.Status != workitems.InProgress || waiting.NeedsInput != question || waiting.Assignment == (protocol.SessionID{}) ||
			waiting.WorkTurn == (protocol.TurnID{}) || len(state.Turns) != 0 {
			return false
		}
		for _, session := range state.Sessions {
			return len(state.Sessions) == 1 && session.ID == waiting.Assignment && session.Activity.Run != nil &&
				session.Activity.Run.Status == protocol.ConversationStatusCompleted
		}
		return false
	})
	awaitAssistantTaskDetails(w, waiting)
	w.Await("the task pane did not show the outstanding question", func() bool {
		return assistantColumnText(w, assistantTaskModal(w), question)
	})
	replyLabel := assistantTaskCatalog.In("en", "assistant_task_reply_to", "name", roleName)
	reply := awaitAssistantDetailsButton(w, replyLabel)
	// MyGo lists the control label once; Kit's painted caption contributes a
	// second entry. An empty Primary shell only supplies the first.
	occurrences := 0
	for _, text := range w.Tester.Texts() {
		if text == replyLabel {
			occurrences++
		}
	}
	if occurrences < 2 {
		t.Fatalf("reply has an accessibility label but no visible caption: %s", support.String(reply))
	}
	w.Click(reply)
	awaitAssistantTask(w, waiting, waiting.Assignment, title)
	conversation := func() ui.Rect { return assistantTaskConversationPane(w) }
	w.Click(awaitAssistantTaskControl(w, conversation, ui.RoleTextField, support.Label("composer")))
	w.Tester.Type(answer)
	awaitAssistantDraft(w, answer, true)
	w.Click(awaitAssistantTaskControl(w, conversation, ui.RoleButton, support.Label("send")))

	var followUp protocol.TurnID
	w.Await("Reply did not start one follow-up on the original execution", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 1 || len(state.Turns) != 1 || model.calls.Load() != 3 {
			return false
		}
		for _, session := range state.Sessions {
			run := session.Activity.Run
			if session.ID == waiting.Assignment && run != nil && run.Turn != waiting.WorkTurn {
				followUp = run.Turn
				return true
			}
		}
		return false
	})
	awaitAssistantTask(w, waiting, waiting.Assignment, answer)
	backToAssistantTaskDetails(w, waiting)
	dismissAssistantTask(w, waiting)
	w.Click(awaitAssistantItemAction(w, waiting, waiting.Title, false))
	awaitAssistantTaskDetails(w, waiting)
	// Closing and reopening the dialog is not a request to stop this turn.
	stop := support.Label("chat_stop")
	confirmation := func() ui.Rect {
		dialog, ok := w.Tester.AccessByRole(ui.RoleAlertDialog, assistantTaskLabel("stop_title"))
		if ok && !strings.Contains(dialog.Description, assistantItemNumber(waiting)+" "+waiting.Title) {
			t.Fatalf("stop confirmation named the wrong task: %q", dialog.Description)
		}
		return dialog.Bounds
	}
	w.Click(awaitAssistantDetailsButton(w, stop))
	clickAssistantTaskFormButton(w, confirmation, assistantTaskCatalog.In("en", "assistant_group_cancel"))
	w.Await("cancelling confirmation did not leave the exact execution active", func() bool {
		state := w.Controller.Snapshot()
		for _, session := range state.Sessions {
			run := session.Activity.Run
			return len(state.Turns) == 1 && confirmation().W == 0 && session.ID == waiting.Assignment &&
				run != nil && run.Turn == followUp && run.Status == protocol.ConversationStatusRunning
		}
		return false
	})
	w.Click(awaitAssistantDetailsButton(w, stop))
	clickAssistantTaskFormButton(w, confirmation, stop)
	w.Await("Stop did not cancel the exact follow-up on the execution session", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 1 || len(state.Turns) != 0 {
			return false
		}
		for _, session := range state.Sessions {
			run := session.Activity.Run
			return session.ID == waiting.Assignment && run != nil && run.Turn == followUp && run.Status == protocol.ConversationStatusCancelled
		}
		return false
	})
	items, err := store.List()
	if err != nil || len(items) != 1 || items[0].ID != waiting.ID || items[0].Assignment != waiting.Assignment ||
		items[0].Owner != waiting.Owner || items[0].WorkID != waiting.WorkID || items[0].Status != workitems.InProgress || items[0].Delivery != "" {
		t.Fatalf("Stop replaced the work or changed its stage: %+v (%v)", items, err)
	}
	history, err := w.Controller.ReadConversation(w.Ctx, waiting.Assignment, nil)
	hasRun := func(id protocol.TurnID, status protocol.ConversationStatus) bool {
		return slices.ContainsFunc(history.Page.Runs, func(run protocol.ConversationRun) bool { return run.Turn == id && run.Status == status })
	}
	if err != nil || history.Page.Session != waiting.Assignment || len(history.Page.Runs) != 2 ||
		!hasRun(waiting.WorkTurn, protocol.ConversationStatusCompleted) || !hasRun(followUp, protocol.ConversationStatusCancelled) {
		t.Fatalf("the execution did not retain the original completed and cancelled turns: %+v (%v)", history.Page.Runs, err)
	}

	// Changing the primary owner in Details does not relabel the captured
	// executor or create a new execution.
	editLabel := assistantTaskLabel("edit")
	w.Click(awaitAssistantDetailsButton(w, editLabel))
	details := func() ui.Rect { return assistantTaskModal(w) }
	edit := func() ui.Rect {
		form, _ := assistantColumnControl(w, details(), ui.RoleGroup, editLabel)
		return form.Bounds
	}
	chooseAssistantTaskFormOption(w, edit, assistantTaskLabel("owner"), assistantTaskLabel("owner_human"))
	clickAssistantTaskFormButton(w, edit, assistantTaskLabel("save"))
	w.Await("changing the primary owner did not preserve the Node's executor and work link", func() bool {
		updated, err := store.List()
		if err != nil || len(updated) != 1 {
			t.Fatalf("expected exactly one original task: %+v (%v)", updated, err)
		}
		item := updated[0]
		return item.Owner == "self" && item.WorkExecutor == seed.Owner && item.Assignment == waiting.Assignment &&
			item.ID == waiting.ID && item.WorkID == waiting.WorkID && item.WorkTurn == waiting.WorkTurn
	})
	w.Await("the task pane did not distinguish its new primary owner from its actual executor", func() bool {
		pane := assistantTaskModal(w)
		people, peopleShown := assistantColumnControl(w, pane, ui.RoleGroup, assistantTaskLabel("people"))
		ownerLabel, ownerShown := assistantTextBounds(w, people.Bounds, assistantTaskLabel("owner"))
		ownerPicker, hasOwnerPicker := assistantColumnControl(w, people.Bounds, ui.RoleMenuButton, assistantTaskLabel("owner"))
		executorLabel, executorShown := assistantTextBounds(w, people.Bounds, assistantTaskLabel("runner"))
		ownerName, hasOwner := assistantTextBounds(w, people.Bounds, assistantTaskLabel("owner_human"))
		executorName, hasExecutor := assistantTextBounds(w, people.Bounds, roleName)
		return peopleShown && ownerShown && hasOwnerPicker && ownerPicker.Value == assistantTaskLabel("owner_human") &&
			executorShown && hasOwner && hasExecutor && ownerLabel.Y < executorLabel.Y &&
			ownerName.Y < executorLabel.Y && executorName.Y >= ownerLabel.Y+ownerLabel.H
	})
	requests := model.Requests()
	if model.calls.Load() != 3 || len(requests) != 2 || !slices.Contains(requests[0], reportTool) {
		t.Fatalf("expected a real question report and exactly one stopped reply, got %d calls: %v", model.calls.Load(), requests)
	}
}
