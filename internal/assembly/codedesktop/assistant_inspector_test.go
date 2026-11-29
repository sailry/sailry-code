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

func TestAssistantChatInspectorShowsInfoMembersTasksAndTimeline(t *testing.T) {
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
	const groupName = "Design Sync"
	if _, err := store.CreateGroup(workitems.GroupDraft{
		Name: groupName,
		Members: []workitems.GroupMember{
			{Kind: workitems.GroupMemberTeam, ID: teamID.String()},
			{Kind: workitems.GroupMemberRole, ID: roleID.String()},
		},
	}); err != nil {
		t.Fatal(err)
	}

	w.App.Navigate(assistant.PageID)
	awaitAssistantBoardOnly(w)

	// Teams and Roles sections are removed from navigation.
	sidebar := assistantSidebar(assistantMain(w))
	if _, leaked := assistantColumnControl(w, sidebar, ui.RoleButton, teamName); leaked {
		t.Fatal("team row must NOT appear in Assistant navigation")
	}
	if _, leaked := assistantColumnControl(w, sidebar, ui.RoleButton, roleName); leaked {
		t.Fatal("role row must NOT appear in Assistant navigation")
	}

	// Selecting a chartered project opens its Lead chat in the main pane and
	// renders its charter, lead Bot identity, related tasks, and timeline in
	// the right details column. A Bot lead has no team members to list.
	w.Click(awaitAssistantButton(w, project.Name, true))
	awaitAssistantWorkspaceComposer(w, true, project.Name)

	detailsLabel := assistantTaskCatalog.In("en", "code-assistant-details")
	w.Await("the project lead inspector did not render profile, members, related tasks, and timeline", func() bool {
		main, details := assistantColumns(w)
		if assistantBoardVisible(w, main) || details.W <= 0 {
			return false
		}
		return assistantColumnText(w, details, "Keep UI consistent and accessible.") &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_bot")) &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_settings_schedule")) &&
			!assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_inspector_team_members")) &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_inspector_tasks")) &&
			assistantColumnText(w, details, item.Title) &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_inspector_timeline")) &&
			assistantColumnText(w, details, assistantTaskCatalog.In("en", "assistant_task_record_created"))
	})

	// Toggling the Details header button folds only the right inspector; the
	// conversation stays active and writable in the main pane.
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, detailsLabel))
	w.Await("folding Details closed the chat instead of hiding only the inspector", func() bool {
		main, details := assistantColumns(w)
		field, ok := assistantComposer(w, main)
		return details.W == 0 && !assistantBoardVisible(w, main) && ok && !field.Disabled && !field.ReadOnly &&
			assistantColumnText(w, assistantRecipientHeader(w), project.Name)
	})

	// Toggling Details back restores the inspector beside the same chat.
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, detailsLabel))
	w.Await("reopening Details did not restore the lead inspector", func() bool {
		_, details := assistantColumns(w)
		return details.W > 0 && assistantColumnText(w, details, item.Title)
	})

	// Clicking a related task in the inspector opens its modal right over the chat;
	// dismissing the modal leaves the chat open in the main pane.
	taskRow := awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleButton, item.Title)
	w.Click(taskRow)
	awaitAssistantTaskDetails(w, item)
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("dismissing a task opened from the inspector did not return to the active chat", func() bool {
		main, details := assistantColumns(w)
		_, composing := assistantComposer(w, main)
		return assistantTaskModal(w).W == 0 && !assistantBoardVisible(w, main) && composing && details.W > 0
	})

	// In a named group chat, bare @ lists its team and role members, clicking a
	// member in the inspector inserts @Maya into the composer, and the Bot,
	// not Maya, replies: members are executors the Bot assigns.
	w.Click(awaitAssistantButton(w, groupName, true))
	editor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	w.Click(editor)
	w.Tester.Type("@")
	w.Await("bare @ in named group chat did not list its member role and team", func() bool {
		list, shown := assistantMentionList(w, assistantMain(w))
		roleOpt, hasRole := assistantColumnControl(w, list.Bounds, ui.RoleOption, roleName)
		teamOpt, hasTeam := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName)
		return shown && hasRole && !roleOpt.Disabled && hasTeam && !teamOpt.Disabled
	})
	w.Tester.Key(0, ui.KeyEscape)
	w.Tester.Key(0, ui.KeyBackspace)
	awaitAssistantRecipientDraft(w, "")

	memberRow := awaitAssistantTaskControl(w, func() ui.Rect { return assistantDetails(w) }, ui.RoleButton, roleName)
	w.Click(memberRow)
	awaitAssistantRecipientDraft(w, "@"+roleName+" ")
	if !assistantColumnText(w, assistantRecipientHeader(w), groupName) {
		t.Fatal("clicking a group member in the inspector switched away from the group chat")
	}
	w.Tester.Type("Check spacing.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("the Bot did not reply to the message mentioning Maya", func() bool {
		if len(script.Requests()) != 1 {
			return false
		}
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		return shown && assistantColumnText(w, log.Bounds, "@"+roleName+" Check spacing.") &&
			assistantColumnText(w, log.Bounds, "Sailry") && assistantColumnText(w, log.Bounds, "Done")
	})

	// An unaddressed turn in the named group chat renders Sailry as default speaker.
	w.Click(awaitAssistantWorkspaceComposer(w, false, project.Name))
	w.Tester.Type("Summarize status.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("unaddressed named group turn did not render Sailry as default speaker", func() bool {
		if len(script.Requests()) != 2 {
			return false
		}
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		return shown && assistantColumnText(w, log.Bounds, "Summarize status.") &&
			assistantColumnText(w, log.Bounds, "Sailry")
	})

	// In top-level Bot chat, bare @ lists both teams and roles, the inspector
	// lists no members, and unaddressed replies show Sailry.
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_bot"), true))
	groupEditor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	w.Click(groupEditor)
	w.Tester.Type("@")
	w.Await("bare @ in Bot chat did not list both team and role", func() bool {
		list, shown := assistantMentionList(w, assistantMain(w))
		teamOpt, hasTeam := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName)
		roleOpt, hasRole := assistantColumnControl(w, list.Bounds, ui.RoleOption, roleName)
		return shown && hasTeam && !teamOpt.Disabled && hasRole && !roleOpt.Disabled
	})
	w.Tester.Key(0, ui.KeyEscape)
	w.Tester.Key(0, ui.KeyBackspace)
	awaitAssistantRecipientDraft(w, "")

	// A Bot has no members: its inspector lists the projects it leads.
	if _, listed := assistantColumnControl(w, assistantDetails(w), ui.RoleButton, teamName); listed {
		t.Fatal("the Bot's inspector lists a team as a member")
	}
	w.Tester.Type("Hello group.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("unaddressed Bot chat reply did not render Sailry as default speaker", func() bool {
		if len(script.Requests()) != 3 {
			return false
		}
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		return shown && assistantColumnText(w, log.Bounds, "Hello group.") &&
			assistantColumnText(w, log.Bounds, "Sailry")
	})

	// Clicking Board in navigation restores the full-width work board with no details column.
	closeAssistantRecipientDetails(w)
	awaitAssistantCardInLane(w, item, "In progress")
}
