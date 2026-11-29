package codedesktop_test

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestSailryProjectAndSquadMentionsShareOneReply(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	const teamName, trigger = "Release team", "@Release"
	project := w.CreateProject("Release project", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	roleID, teamID := protocol.NewRoleID(), nativeprotocol.TeamID(protocol.NewRoleID())
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{"id": roleID, "key": "reviewer", "name": "Reviewer", "revision": 0,
			"description": "", "read_only": true, "skills": []string{}, "instructions": ""},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{"id": teamID, "key": "release", "name": teamName, "revision": 0,
			"description": "", "instructions": "Coordinate release work.", "members": []protocol.RoleID{roleID}},
	}))
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_bot"), true))
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	assertSailryModelControls(w)
	editor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	selection, focus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	w.Click(editor)
	w.Tester.Type(trigger)
	var projectOption ui.AccessInfo
	w.Await("the group chat search did not offer the real project and team together", func() bool {
		list, shown := assistantMentionList(w, assistantMain(w))
		team, hasTeam := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName)
		row, hasProject := assistantColumnControl(w, list.Bounds, ui.RoleOption, project.Name)
		stable := row.Bounds == projectOption.Bounds
		projectOption = row
		return shown && hasTeam && !team.Disabled && hasProject && !row.Disabled && stable
	})
	w.Click(projectOption)
	prefix := "@" + project.Name + " "
	awaitAssistantRecipientDraft(w, prefix)
	chooseAssistantMention(w, trigger, teamName)
	awaitAssistantRecipientDraft(w, prefix+"@"+teamName+" ")
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	state := w.Controller.Snapshot()
	if w.App.Page != assistant.PageID || w.App.Sidebar.Selected != selection || w.App.FocusedConversation() != focus ||
		len(state.Sessions) != 1 || state.Sessions[0].ID != ordinary.ID || len(state.Turns) != 0 || len(script.Requests()) != 0 {
		t.Fatal("choosing project and team references switched conversations or dispatched the draft")
	}
	w.Tester.Type("Review the release checklist.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	var group protocol.SessionID
	// The team is an executor for the Bot to assign: its mention stays text
	// in the message, and the Bot replies.
	w.Await("the Bot did not reply to the message mentioning the team", func() bool {
		for _, session := range w.Controller.Snapshot().Sessions {
			if a := session.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == view.GroupChatAssociationKind && a.ID == "sailry" &&
				session.Project == nil && session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted {
				group = session.ID
			}
		}
		main, details := assistantColumns(w)
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		_, linked := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
		return group != (protocol.SessionID{}) && !assistantBoardVisible(w, main) && details.W > 0 && mounted && !linked &&
			assistantColumnText(w, transcript.Bounds, "@"+project.Name+" @"+teamName+" Review the release checklist.") &&
			assistantColumnText(w, transcript.Bounds, "Sailry")
	})
	history, err := w.Controller.ReadConversation(w.Ctx, group, nil)
	if err != nil {
		t.Fatal(err)
	}
	var projects, teams int
	for _, entry := range history.Page.Entries {
		if entry.Author != "user" {
			continue
		}
		for _, part := range entry.Parts {
			if part.Kind != "reference" {
				continue
			}
			ref, ok := nodetest.Payload[nativeprotocol.ConversationReference](part.Data)
			if !ok {
				t.Fatalf("invalid saved reference: %+v", part)
			}
			switch ref.Target.Kind {
			case "project_ref":
				target, typed := nodetest.Payload[protocol.ProjectID](ref.Target.Data)
				if !typed || target != project.ID || ref.Label != project.Name {
					t.Fatalf("wrong structured project reference: %+v", ref)
				}
				projects++
			case "team":
				target, typed := nodetest.Payload[nativeprotocol.TeamReference](ref.Target.Data)
				if !typed || target.ID != teamID || target.Revision == 0 || ref.Label != teamName {
					t.Fatalf("wrong structured team reference: %+v", ref)
				}
				teams++
			default:
				t.Fatalf("unexpected saved reference: %+v", ref)
			}
		}
	}
	if projects != 1 || teams != 0 || len(script.Requests()) != 1 {
		t.Fatalf("group turn saved %d project and %d team references with %d model calls; want one project, no team recipient and one call", projects, teams, len(script.Requests()))
	}

}

func assertSailryModelControls(w *support.Window) {
	w.T.Helper()
	settings := support.Label("composer_settings")
	w.Click(awaitAssistantRecipientButton(w, settings))
	w.Await("the group chat's compact settings did not open", func() bool {
		main := assistantMain(w)
		trigger, shown := assistantColumnControl(w, main, ui.RoleButton, settings)
		panel, open := assistantPopoverAbove(w, trigger)
		if !shown || !open {
			return false
		}
		if assistantHasGroupChatOverrides(w, main, support.Label) || assistantHasGroupChatOverrides(w, panel.Bounds, support.Label) {
			w.T.Fatal("the group chat exposed a mode, permission, or execution identity switch")
		}
		return true
	})
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("group chat settings did not close", func() bool {
		trigger, shown := assistantColumnControl(w, assistantMain(w), ui.RoleButton, settings)
		return shown && !trigger.Expanded
	})
}

func TestSailryLegacyProjectConversationStaysInReadOnlyHistory(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	project := w.CreateProject("Legacy project", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	const title, message = "Saved project conversation", "Retain the original project transcript."
	association := view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "sailry"}
	legacy := support.Result[protocol.QueuedTurn](t, w.Do(nodetest.DecodeCommand(t, "start_session", map[string]any{
		"project": project.ID, "config": config, "title": title, "use_explicit_config": true,
		"message": protocol.ConversationInput{Text: message}, "association": association,
	}))).Session
	preserved := func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
			return false
		}
		var hasOrdinary, hasLegacy bool
		for _, session := range state.Sessions {
			hasOrdinary = hasOrdinary || session.ID == ordinary.ID
			hasLegacy = hasLegacy || session.ID == legacy && session.Project != nil && *session.Project == project.ID &&
				session.Association != nil && reflect.DeepEqual(*session.Association, association) &&
				session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted
		}
		return hasOrdinary && hasLegacy
	}
	w.Await("the fixture did not save the legacy project conversation", preserved)
	before, err := w.Controller.ReadConversation(w.Ctx, legacy, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_bot"), true))
	editor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	selection, focus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	w.Click(editor)
	const draft = "Keep the Sailry draft."
	w.Tester.Type(draft)
	awaitAssistantRecipientDraft(w, draft)
	clickHeader := func(key string) {
		t.Helper()
		var button ui.AccessInfo
		w.Await("no assistant header button "+key, func() bool {
			var found bool
			button, found = assistantHeaderButton(w, key)
			return found && !button.Disabled
		})
		w.Click(button)
	}
	clickHeader("chat_connection_history")
	var historyRow ui.AccessInfo
	w.Await("the project-scoped record was missing from group chat history", func() bool {
		row, found := assistantColumnControl(w, assistantRecipientHistory(w), ui.RoleButton, title)
		stable := row.Bounds == historyRow.Bounds
		historyRow = row
		return found && !row.Disabled && stable
	})
	w.Click(historyRow)
	w.Await("the legacy project conversation was not shown as read-only history", func() bool {
		main, details := assistantColumns(w)
		log, shown := assistantReadOnlyTranscript(w, main)
		_, observed := w.Controller.Conversation(legacy)
		return !assistantBoardVisible(w, main) && details.W > 0 && shown && observed && !assistantWorkspaceProjectControl(w, project.Name) &&
			assistantColumnText(w, log.Bounds, message) && assistantColumnText(w, log.Bounds, "Done")
	})
	w.Click(awaitAssistantButton(w, assistantBotNavName, true))
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	awaitAssistantRecipientDraft(w, draft)
	closeAssistantRecipientDetails(w)
	after, err := w.Controller.ReadConversation(w.Ctx, legacy, nil)
	if err != nil || !reflect.DeepEqual(after.Page.Entries, before.Page.Entries) || !preserved() ||
		w.App.Page != assistant.PageID || w.App.Sidebar.Selected != selection || w.App.FocusedConversation() != focus {
		t.Fatalf("viewing project history changed the original conversation, transcript, or draft: %v", err)
	}
}
