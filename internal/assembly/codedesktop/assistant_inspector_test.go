package codedesktop_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestSailryInspectorShowsProjectsRosterAndWaitingTasks(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 910)

	project := w.CreateProject("Design System", t.TempDir())
	roleID, teamID := protocol.NewRoleID(), nativeprotocol.TeamID(protocol.NewRoleID())
	const (
		roleName = "Maya"
		roleDesc = "Audits spacing and keyboard focus."
		teamName = "Design Team"
		teamDesc = "Owns desktop UI consistency and accessibility."
		teamInst = "Check contrast, spacing, and focus order before sign-off."
	)
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "maya", "name": roleName, "revision": 0,
			"description": roleDesc, "read_only": true, "skills": []string{},
			"instructions": "Review UI polish.",
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "design_team", "name": teamName, "revision": 0,
			"description": teamDesc, "instructions": teamInst, "members": []protocol.RoleID{roleID},
		},
	}))

	store := workitems.NewStore(profile)
	item, err := store.Create(workitems.Draft{
		Title:   "Audit inspector timeline",
		Node:    owner.ID(),
		Project: project.ID,
		Owner:   "team:" + teamID.String(),
	})
	if err != nil {
		t.Fatal(err)
	}
	item, err = store.Move(item.ID, item.Revision, workitems.InProgress)
	if err != nil {
		t.Fatal(err)
	}
	callDesktopBoard[workitems.Charter](t, w, "charter_save", project.ID, map[string]any{
		"project": project.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Keep UI consistent and accessible.", "autonomy": workitems.AutonomyPropose,
	})

	// A delivered card produces a real review row in Sailry's waiting list.
	item, err = store.Deliver(item.ID, item.Revision, "Spacing and keyboard focus checked.")
	if err != nil {
		t.Fatal(err)
	}

	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)
	w.Click(awaitAssistantButton(w, assistantBotNavName, true))
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	detailsLabel := assistantTaskCatalog.In("en", "code-assistant-details")
	w.Await("Sailry's inspector did not show the project, executors and pending review", func() bool {
		details := assistantDetails(w)
		return details.W > 0 && assistantColumnText(w, details, project.Name) && assistantColumnText(w, details, roleName) &&
			assistantColumnText(w, details, teamName) && assistantColumnText(w, details, item.Title)
	})
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, detailsLabel))
	w.Await("folding details closed the manager conversation", func() bool {
		main, details := assistantColumns(w)
		field, ok := assistantComposer(w, main)
		return details.W == 0 && ok && !field.Disabled && !field.ReadOnly && assistantColumnText(w, assistantRecipientHeader(w), assistantBotNavName)
	})
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, detailsLabel))
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleButton, item.Title))
	awaitAssistantTaskDetails(w, item)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("closing the review did not restore Sailry", func() bool {
		return assistantTaskModal(w).W == 0 && assistantDetails(w).W > 0 && assistantShowsConversation(w, assistantMain(w))
	})

	// Both executor choices stay in one message. Neither starts its own discussion.
	w.Click(awaitAssistantWorkspaceComposer(w, true, project.Name))
	chooseAssistantMention(w, "@Maya", roleName)
	chooseAssistantMention(w, "@Design", teamName)
	const message = "@Maya @Design Team Check spacing."
	w.Tester.Type("Check spacing.")
	awaitAssistantRecipientDraft(w, message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("Sailry did not give one reply to the two executor mentions", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		return len(script.Requests()) == 1 && len(sessions) == 1 && sessions[0].Association != nil &&
			sessions[0].Association.ID == "sailry" && sessions[0].Activity.Run != nil &&
			sessions[0].Activity.Run.Status == protocol.ConversationStatusCompleted && shown &&
			assistantColumnText(w, log.Bounds, message) && assistantColumnText(w, log.Bounds, "Done")
	})

	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleButton, project.Name))
	w.Await("the inspector project did not open its board", func() bool {
		return assistantBoardVisible(w, assistantMain(w)) && assistantColumnText(w, assistantMain(w), item.Title)
	})
}
