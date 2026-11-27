package codedesktop_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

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
		title      = "Verify the release package"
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
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	role := protocol.NewRoleID()
	nodetest.Command(t, owner, nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": role, "key": "package-reviewer", "name": roleName, "revision": 0, "read_only": true,
			"description": "", "skills": []string{},
			"instructions": "Review the package in the selected project.",
			"model":        map[string]any{"provider": config.Provider, "model": config.Model},
		},
	}))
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
	start := awaitAssistantDetailsButton(w, assistantTaskLabel("start"))
	w.Await("the seeded project and primary role were not shown in task details", func() bool {
		_, details := assistantColumns(w)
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
		main, details := assistantColumns(w)
		return assistantColumnText(w, main, report) && assistantColumnText(w, details, report) && !assistantShowsConversation(w, details)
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
	w.Click(awaitAssistantButton(w, "Board", true))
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
