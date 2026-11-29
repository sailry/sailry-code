package codedesktop_test

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantProjectReferenceCoexistsWithGroupChatTeamMention(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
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
	assertAssistantGroupChatSettings(w)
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
		row, found := assistantColumnControl(w, assistantRecipientHistory(w), ui.RoleButton, oldTitle)
		stable := oldRow.Bounds == row.Bounds
		oldRow = row
		return found && stable && !row.Disabled
	})
	w.Click(oldRow)
	w.Await("legacy ordinary history did not show the plain mention and a writable editor", func() bool {
		main, details := assistantColumns(w)
		field, writing := assistantComposer(w, main)
		editor = field
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		_, link := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
		row, shown := assistantColumnControl(w, assistantSidebar(main), ui.RoleButton, assistantTaskCatalog.In("en", "assistant_bot"))
		_, observed := w.Controller.Conversation(old)
		return !assistantBoardVisible(w, main) && details.W > 0 && writing && !field.ReadOnly && !field.Disabled && mounted && observed && shown && (row.Checked || row.Selected) && !link &&
			!assistantWorkspaceProjectControl(w, project.Name) && assistantColumnText(w, assistantRecipientHeader(w), assistantLegacyBotName) &&
			assistantColumnText(w, transcript.Bounds, plainMessage)
	})
	w.Click(editor)
	w.Tester.Type(trigger)
	w.Await("the old ordinary Bot @ picker did not open", func() bool {
		_, open := assistantMentionList(w, assistantMain(w))
		return open
	})
	list, _ := assistantMentionList(w, assistantMain(w))
	if option, found := assistantColumnControl(w, list.Bounds, ui.RoleOption, teamName); found && !option.Disabled {
		t.Fatal("an ordinary Bot session offered a selectable team recipient")
	}
	const suffix = " team is still ordinary text."
	w.Tester.Type(suffix)
	awaitAssistantRecipientDraft(w, trigger+suffix)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("the writable old Bot did not save plain text to its original ordinary session", func() bool {
		state := w.Controller.Snapshot()
		if len(state.Sessions) != 3 || len(state.Turns) != 0 || len(script.Requests()) != 3 {
			return false
		}
		for _, session := range state.Sessions {
			a := session.Association
			if session.ID == old && session.Project == nil && a != nil && a.Namespace == "sailry-code" && a.Kind == "assistant" && a.ID == "sailry" &&
				session.Activity.Run != nil && session.Activity.Run.Status == protocol.ConversationStatusCompleted {
				transcript, mounted := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
				_, link := assistantColumnControl(w, transcript.Bounds, ui.RoleLink, teamName)
				log, observed := w.Controller.Conversation(old)
				return mounted && !link && observed && len(log.Snapshot.Page.Runs) == 2 &&
					assistantColumnText(w, transcript.Bounds, trigger+suffix)
			}
		}
		return false
	})
}

func TestAssistantNamedGroupBotRepliesWhenARoleIsMentioned(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	const groupName, roleName = "Release discussion", "Reviewer"
	role := protocol.NewRoleID()
	group, err := workitems.NewStore(profile).CreateGroup(workitems.GroupDraft{Name: groupName, Members: []workitems.GroupMember{
		{Kind: workitems.GroupMemberRole, ID: role.String()},
	}})
	if err != nil {
		t.Fatal(err)
	}
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 910)
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{"id": role, "key": "release-reviewer", "name": roleName, "revision": 0,
			"description": "", "read_only": true, "skills": []string{}, "instructions": "Review the current release."},
	}))
	project := w.CreateProject("Release project", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, groupName, true))
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	w.Tester.SetSize(1000, 800)
	assertAssistantGroupChatSettings(w)
	w.Tester.SetSize(1568, 910)
	editor := awaitAssistantWorkspaceComposer(w, true, project.Name)
	selection, focus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	w.Click(editor)
	chooseAssistantMention(w, "@Release", project.Name)
	prefix := "@" + project.Name + " "
	awaitAssistantRecipientDraft(w, prefix)
	chooseAssistantMention(w, "@Review", roleName)
	awaitAssistantRecipientDraft(w, prefix+"@"+roleName+" ")
	state := w.Controller.Snapshot()
	if len(state.Sessions) != 1 || state.Sessions[0].ID != ordinary.ID || len(state.Turns) != 0 || len(script.Requests()) != 0 ||
		w.App.Page != assistant.PageID || w.App.Sidebar.Selected != selection || w.App.FocusedConversation() != focus {
		t.Fatal("the named group references switched the original conversation or dispatched an unsent draft")
	}
	const request = "Review the release checklist."
	w.Tester.Type(request)
	awaitAssistantRecipientDraft(w, prefix+"@"+roleName+" "+request)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	var admitted protocol.Session
	w.Await("the named group did not complete the Bot reply in its own conversation", func() bool {
		state := w.Controller.Snapshot()
		for _, s := range state.Sessions {
			if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == view.NamedGroupChatAssociationKind && a.ID == group.Key() &&
				s.Project == nil && s.Delegation == nil && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				admitted = s
			}
		}
		return admitted.ID != (protocol.SessionID{}) && len(state.Turns) == 0
	})
	state = w.Controller.Snapshot()
	if len(state.Sessions) != 2 || !slices.ContainsFunc(state.Sessions, func(s protocol.Session) bool { return s.ID == ordinary.ID }) || len(script.Requests()) != 1 {
		t.Fatalf("the role mention spawned a session, removed the original, or made another model call: %d sessions, %d model calls", len(state.Sessions), len(script.Requests()))
	}
	if m := admitted.Association.Members; m == nil || len(m.Teams) != 0 || !slices.Equal(m.Roles, []protocol.RoleID{role}) ||
		admitted.Roles.Team != nil || len(admitted.Roles.Profiles) != 0 {
		t.Fatal("one addressed turn changed the original group membership or default execution identity")
	}
	history, err := w.Controller.ReadConversation(w.Ctx, admitted.ID, nil)
	if err != nil || len(history.Page.Runs) != 1 || history.Page.Runs[0].Status != protocol.ConversationStatusCompleted {
		t.Fatalf("expected one completed addressed turn in the named group: %+v, %v", history.Page.Runs, err)
	}
	turn := history.Page.Runs[0]
	var replies int
	var refs []nativeprotocol.ConversationReference
	for _, entry := range history.Page.Entries {
		if entry.Turn != turn.Turn {
			continue
		}
		for _, part := range entry.Parts {
			switch {
			case entry.Author == "user" && part.Kind == "reference":
				ref, ok := nodetest.Payload[nativeprotocol.ConversationReference](part.Data)
				if !ok {
					t.Fatalf("invalid saved named group reference: %+v", part)
				}
				refs = append(refs, ref)
			case entry.Author == "assistant" && entry.Speaker != roleName && part.Kind == "text":
				if text, ok := nodetest.Payload[string](part.Data); ok && text == "Done" {
					replies++
				}
			}
		}
	}
	if replies != 1 || len(refs) != 1 {
		t.Fatalf("the Bot did not reply to the original turn with only the project reference: %d replies, %+v", replies, refs)
	}
	projectID, projectTyped := nodetest.Payload[protocol.ProjectID](refs[0].Target.Data)
	if refs[0].Target.Kind != "project_ref" || refs[0].Label != project.Name || !projectTyped || projectID != project.ID {
		t.Fatalf("named group did not save an exact typed project reference: %+v", refs)
	}
	w.Await("the Bot's reply did not show with the role mentioned as text", func() bool {
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		_, linked := assistantColumnControl(w, log.Bounds, ui.RoleLink, roleName)
		return shown && !linked && assistantColumnText(w, log.Bounds, "@"+project.Name+" @"+roleName+" "+request) &&
			assistantColumnText(w, log.Bounds, "Sailry") && assistantColumnText(w, log.Bounds, "Done")
	})
}

func assertAssistantGroupChatSettings(w *support.Window) {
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

func TestAssistantLegacyProjectConversationStaysInReadOnlyHistory(t *testing.T) {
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
	const draft = "Keep the new group chat draft."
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
	clickHeader("chat_new")
	awaitAssistantWorkspaceComposer(w, true, project.Name)
	awaitAssistantRecipientDraft(w, draft)
	closeAssistantRecipientDetails(w)
	after, err := w.Controller.ReadConversation(w.Ctx, legacy, nil)
	if err != nil || !reflect.DeepEqual(after.Page.Entries, before.Page.Entries) || !preserved() ||
		w.App.Page != assistant.PageID || w.App.Sidebar.Selected != selection || w.App.FocusedConversation() != focus {
		t.Fatalf("viewing project history changed the original conversation, transcript, or draft: %v", err)
	}
}
