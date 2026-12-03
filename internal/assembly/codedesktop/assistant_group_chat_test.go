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

func TestBotProjectMentionKeepsSingleConversationAndSavesReference(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	const roleName, trigger = "Reviewer", "@Release"
	project := w.CreateProject("Release project", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	roleID := protocol.NewRoleID()
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{"id": roleID, "key": "reviewer", "name": roleName, "revision": 0,
			"description": "", "read_only": true, "skills": []string{}, "instructions": "",
			"model": map[string]any{"provider": config.Provider, "model": config.Model}},
	}))
	openAssistantSidebar(w, roleName)
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	assertSailryModelControls(w)
	editor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	selection, focus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	w.Click(editor)
	w.Tester.Type(trigger)
	var projectOption ui.AccessInfo
	w.Await("the Bot mention search did not offer the real project", func() bool {
		list, shown := assistantMentionList(w, assistantMain(w))
		row, hasProject := assistantColumnControl(w, list.Bounds, ui.RoleOption, project.Name)
		stable := row.Bounds == projectOption.Bounds
		projectOption = row
		return shown && hasProject && !row.Disabled && stable
	})
	w.Click(projectOption)
	prefix := "@" + project.Name + " "
	awaitAssistantRecipientDraft(w, prefix)
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	state := w.Controller.Snapshot()
	if w.App.Page != assistant.PageID || w.App.Sidebar.Selected != selection || w.App.FocusedConversation() != focus ||
		len(state.Sessions) != 1 || state.Sessions[0].ID != ordinary.ID || len(state.Turns) != 0 || len(script.Requests()) != 0 {
		t.Fatal("choosing project reference switched conversations or dispatched the draft")
	}
	w.Tester.Type("Review the release checklist.")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	var desk protocol.SessionID
	w.Await("the Bot did not reply to the message mentioning the project", func() bool {
		for _, session := range w.Controller.Snapshot().Sessions {
			if a := session.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == workitems.BotDeskAssociation && a.ID == roleID.String() &&
				session.Project == nil && session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted {
				desk = session.ID
			}
		}
		main, _ := assistantColumns(w)
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		return desk != (protocol.SessionID{}) && mounted &&
			assistantColumnText(w, transcript.Bounds, "@"+project.Name+" Review the release checklist.") &&
			assistantColumnText(w, transcript.Bounds, "Done")
	})
	history, err := w.Controller.ReadConversation(w.Ctx, desk, nil)
	if err != nil {
		t.Fatal(err)
	}
	var projects int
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
			if ref.Target.Kind == "project_ref" {
				target, typed := nodetest.Payload[protocol.ProjectID](ref.Target.Data)
				if !typed || target != project.ID || ref.Label != project.Name {
					t.Fatalf("wrong structured project reference: %+v", ref)
				}
				projects++
			}
		}
	}
	if projects != 1 || len(script.Requests()) != 1 {
		t.Fatalf("Bot turn saved %d project references with %d model calls; want 1 and 1", projects, len(script.Requests()))
	}
}

func assertSailryModelControls(w *support.Window) {
	w.T.Helper()
	if assistantHasGroupChatOverrides(w, assistantMain(w), support.Label) {
		w.T.Fatal("the chat exposed a mode, permission, or execution identity switch")
	}
	// A wide composer shows its controls inline; a narrow one folds them
	// into settings, which must hold no such switch either.
	settings := support.Label("composer_settings")
	if _, compact := assistantColumnControl(w, assistantMain(w), ui.RoleButton, settings); !compact {
		return
	}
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
