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
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantTeamMentionIsOnlyInteractiveInGroupChat(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	const teamName, trigger = "Release team", "@Release"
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
	w.Click(awaitAssistantButton(w, assistantGroupChatName, true))
	var editor ui.AccessInfo
	w.Await("the global group chat did not open an unsent draft", func() bool {
		main, _ := assistantColumns(w)
		field, ok := assistantComposer(w, main)
		editor = field
		return ok && !field.Disabled && assistantColumnText(w, assistantHeader(w), assistantGroupChatName) &&
			assistantColumnText(w, main, support.Label("welcome_title"))
	})
	w.Click(editor)
	w.Tester.Type(trigger)
	var option ui.AccessInfo
	w.Await("the group chat did not offer the real Release team recipient", func() bool {
		main, _ := assistantColumns(w)
		list, shown := assistantColumnControl(w, main, ui.RoleList, support.Label("reference_title"))
		row, found := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName)
		option = row
		return shown && found && !row.Disabled
	})
	w.Click(option)
	awaitAssistantDraft(w, "@"+teamName+" ", false)
	if len(w.Controller.Snapshot().Sessions) != 0 || len(script.Requests()) != 0 {
		t.Fatal("choosing a team mention sent the unsent draft")
	}
	w.Tester.Type("Review the release checklist.")
	w.Click(awaitAssistantButton(w, support.Label("send"), false))
	var group protocol.SessionID
	w.Await("the native group transcript did not show an actionable team mention", func() bool {
		for _, session := range w.Controller.Snapshot().Sessions {
			if a := session.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == view.GroupChatAssociationKind && a.ID == "sailry" &&
				session.Project == nil && session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted {
				group = session.ID
			}
		}
		main, _ := assistantColumns(w)
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		link, shown := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
		return group != (protocol.SessionID{}) && mounted && shown && link.Focusable && !link.Disabled
	})
	history, err := w.Controller.ReadConversation(w.Ctx, group, nil)
	if err != nil {
		t.Fatal(err)
	}
	var referencedTeam bool
	for _, entry := range history.Page.Entries {
		if entry.Author != "user" {
			continue
		}
		for _, part := range entry.Parts {
			ref, ok := nodetest.Payload[nativeprotocol.ConversationReference](part.Data)
			if part.Kind == "reference" && ok && ref.Target.Kind == "team" && ref.Label == teamName {
				target, ok := nodetest.Payload[nativeprotocol.TeamReference](ref.Target.Data)
				referencedTeam = ok && target.ID == teamID && target.Revision > 0
			}
		}
	}
	if !referencedTeam || len(script.Requests()) != 1 {
		t.Fatal("the group message did not persist the selected team's exact native reference")
	}

	// An older unscoped Bot session is still writable. Opening it inside the
	// global entry must use its saved kind, not the group draft's kind.
	const oldTitle = "Legacy ordinary Bot"
	const plainMessage = "@Release team is plain legacy text."
	old := support.Result[protocol.QueuedTurn](t, w.Do(nodetest.DecodeCommand(t, "start_session", map[string]any{
		"config": config, "title": oldTitle, "use_explicit_config": true,
		"message":     protocol.ConversationInput{Text: plainMessage},
		"association": view.ConversationAssociation{Namespace: "sailry-code", Kind: "assistant", ID: "sailry"},
	}))).Session
	var historyButton, oldRow ui.AccessInfo
	w.Await("the global group entry lost its native history control", func() bool {
		entry, ok := assistantHeaderButton(w, "chat_connection_history")
		historyButton = entry
		return ok && !entry.Disabled
	})
	w.Click(historyButton)
	w.Await("the real ordinary Bot session was not listed in group chat history", func() bool {
		dialog, shown := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, "")
		row, found := assistantColumnControl(w, dialog.Bounds, ui.RoleButton, oldTitle)
		stable := oldRow.Bounds == row.Bounds
		oldRow = row
		return shown && found && stable && !row.Disabled
	})
	w.Click(oldRow)
	w.Await("legacy ordinary history did not show the plain mention and a writable editor", func() bool {
		main, _ := assistantColumns(w)
		field, writing := assistantComposer(w, main)
		editor = field
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		_, link := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
		row, selected := assistantColumnControl(w, assistantSidebar(main), ui.RoleButton, assistantGroupChatName)
		return writing && !field.ReadOnly && !field.Disabled && mounted && selected && row.Checked && !link &&
			assistantColumnText(w, assistantHeader(w), assistantLegacyBotName) && assistantColumnText(w, transcript.Bounds, plainMessage)
	})
	w.Click(editor)
	w.Tester.Type(trigger)
	w.Await("the old ordinary Bot @ picker did not open", func() bool {
		main, _ := assistantColumns(w)
		_, open := assistantColumnControl(w, main, ui.RoleList, support.Label("reference_title"))
		return open
	})
	main, _ := assistantColumns(w)
	list, _ := assistantColumnControl(w, main, ui.RoleList, support.Label("reference_title"))
	if option, found := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName); found && !option.Disabled {
		t.Fatal("an ordinary Bot session offered a selectable team recipient")
	}
	const suffix = " team is still ordinary text."
	w.Tester.Type(suffix)
	awaitAssistantDraft(w, trigger+suffix, false)
	w.Click(awaitAssistantButton(w, support.Label("send"), false))
	w.Await("the writable old Bot did not save plain text to its original ordinary session", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 3 {
			return false
		}
		for _, session := range state.Sessions {
			a := session.Association
			if session.ID == old && session.Project == nil && a != nil && a.Namespace == "sailry-code" && a.Kind == "assistant" && a.ID == "sailry" &&
				session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted {
				main, _ := assistantColumns(w)
				transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
				_, link := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
				log, observed := w.Controller.Conversation(old)
				return mounted && !link && observed && len(log.Snapshot.Page.Runs) == 2 &&
					assistantColumnText(w, transcript.Bounds, trigger+suffix)
			}
		}
		return false
	})
}
