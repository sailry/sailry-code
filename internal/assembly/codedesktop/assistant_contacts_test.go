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
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantChatSidebarInstallsTemplateAndCreatesBot(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	model := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, model, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1640, 940)

	project := w.CreateProject("Release", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	const title = "Release notes"
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Title: title,
	}})
	row := awaitAssistantButton(w, title, true)
	w.Tester.RightClickAt(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2)
	w.Tester.Frame()
	if err := w.Tester.ChooseMenuItem(support.Label("workspace_pin")); err != nil {
		t.Fatal(err)
	}

	sidebar := func() ui.Rect { return assistantSidebar(assistantMain(w)) }
	label := func(key string) string { return assistantTaskCatalog.In("en", key) }
	w.Await("the Bots, group chats and project groups did not appear in sidebar order", func() bool {
		last := float32(-1)
		for _, name := range []string{support.Label("conversation"), support.Label("sidebar_pinned"), label("assistant_bots"), label("assistant_squads"), support.Label("projects")} {
			b, visible := assistantTextBounds(w, sidebar(), name)
			if !visible || b.Y <= last {
				return false
			}
			last = b.Y
		}
		return true
	})
	rail := ui.Rect{W: native.RailWidth, H: w.Bounds().H}
	if entry, found := assistantColumnControl(w, rail, ui.RoleButton, label("assistant_work")); found {
		t.Fatalf("the Chat rail still exposes a separate Work entry: %+v", entry)
	}
	w.Click(awaitAssistantTaskControl(w, sidebar, ui.RoleMenuButton, label("assistant_contact_add")))
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleMenuItem, label("assistant_contact_template")))
	w.Await("Install Bot did not navigate to the Market Bots tab", func() bool {
		return w.App.Page == "page:settings_plugins" && w.App.Settings.MarketKind == 3
	})
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantTaskControl(w, sidebar, ui.RoleMenuButton, label("assistant_contact_add")))
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleMenuItem, label("assistant_contact_new_bot")))
	presets := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, label("assistant_contact_new_bot"))
		return d.Bounds
	}
	fillAssistantTaskField(w, presets, "Name", "Tech Architect")
	fillAssistantTaskField(w, presets, "Identifier", "architect")
	fillAssistantTaskField(w, presets, "Description", "Evaluates technical options and system boundaries.")
	w.Click(awaitAssistantTaskControl(w, presets, ui.RoleButton, "Model"))
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleOption, "fixture"))
	fillAssistantTaskField(w, presets, "Instructions", "Evaluate technical trade-offs and system boundaries.")
	clickAssistantTaskFormButton(w, presets, "Save")
	var architect protocol.RoleID
	w.Await("creating the custom Bot did not persist the Tech Architect Bot", func() bool {
		roles := w.Controller.Snapshot().Roles
		if len(roles) != 1 {
			return false
		}
		r := roles[0]
		architect = r.ID
		return r.Revision == 1 && r.Key == "architect" && r.Name == "Tech Architect" && !r.ReadOnly && r.Instructions != "" && r.Appearance != nil
	})

	openAssistantSidebar(w, "Tech Architect")
	field := awaitAssistantWorkspaceComposer(w, true)
	w.Await("the installed Bot's desk did not show its identity, description and prompts", func() bool {
		// The welcome names the Bot; its description is in the Contact Card.
		main, _ := assistantColumns(w)
		return w.App.Page == assistant.PageID && assistantColumnText(w, assistantRecipientHeader(w), "Tech Architect") &&
			assistantColumnText(w, main, w.Controller.Snapshot().Roles[0].Description) &&
			anyContactPrompt(w, main) && assistantColumnText(w, sidebar(), "Tech Architect")
	})
	if state := w.Controller.Snapshot(); len(state.Sessions) != 1 || state.Sessions[0].ID != ordinary.ID || len(model.Requests()) != 0 {
		t.Fatal("opening the Bot admitted a conversation before its first message")
	}
	const message = "What can you help me explore?"
	w.Click(field)
	w.Tester.Type(message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	var desk protocol.SessionID
	w.Await("the first Bot message did not create a projectless conversation owned by Tech Architect", func() bool {
		for _, s := range w.Controller.Snapshot().Sessions {
			if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == workitems.BotDeskAssociation && a.ID == architect.String() && s.Project == nil {
				desk = s.ID
				return s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted && len(model.Requests()) == 1
			}
		}
		return false
	})

	const draft = "Keep this draft for Tech Architect."
	w.Click(awaitAssistantWorkspaceComposer(w, false))
	w.Tester.Type(draft)
	awaitAssistantRecipientDraft(w, draft)
	add := awaitAssistantTaskControl(w, sidebar, ui.RoleMenuButton, label("assistant_contact_add"))
	w.Click(add)
	for _, action := range []string{"assistant_contact_new_bot", "assistant_contact_new_squad", "assistant_contact_template"} {
		awaitAssistantTaskControl(w, w.Bounds, ui.RoleMenuItem, label(action))
	}
	w.Click(awaitAssistantTaskControl(w, w.Bounds, ui.RoleMenuItem, label("assistant_contact_new_bot")))
	dialog := func() ui.Rect {
		d, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, label("assistant_contact_new_bot"))
		return d.Bounds
	}
	fillAssistantTaskField(w, dialog, "Name", "Release reviewer")
	if w.App.Page != assistant.PageID {
		t.Fatalf("creating a Bot left its originating conversation for %q", w.App.Page)
	}
	fillAssistantTaskField(w, dialog, "Identifier", "release-reviewer")
	clickAssistantTaskFormButton(w, dialog, "Save")
	w.Await("the new Bot did not reach the Node role library", func() bool {
		for _, role := range w.Controller.Snapshot().Roles {
			if role.Name == "Release reviewer" && role.Key == "release-reviewer" && role.ID != architect && role.Revision == 1 {
				return true
			}
		}
		return false
	})

	awaitAssistantRecipientDraft(w, draft)
	if w.App.Page != assistant.PageID {
		t.Fatalf("saving the Bot left the conversation for %q", w.App.Page)
	}
	openAssistantSidebar(w, "Release reviewer")
	awaitAssistantWorkspaceComposer(w, true)
	w.Click(awaitAssistantButton(w, "Tech Architect", true))
	w.Await("returning to Tech Architect did not recover the same Bot conversation", func() bool {
		state := w.Controller.Snapshot()
		transcript, ok := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		_, observed := w.Controller.Conversation(desk)
		return observed && ok && assistantColumnText(w, transcript.Bounds, message) && len(state.Sessions) == 2 && len(model.Requests()) == 1
	})
}

func TestSquadSidebarActionOpensOverTheCurrentConversation(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nodetest.NewScript(), node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	role := assistantTaskFixtureRole(t, owner, "Reviewer")
	w := n.Connect(codedesktop.ForProfile(profile))
	team := nativeprotocol.DefaultTeamProfile()
	team.ID, team.Key, team.Name = nativeprotocol.NewTeamID(), "review", "Review team"
	team.Members = []protocol.RoleID{role}
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{"expected_revision": 0, "team": team}))

	project := w.CreateProject("Review", t.TempDir())
	session := w.OpenProjectSession(project.ID)
	w.Click(awaitAssistantButton(w, assistantTaskCatalog.In("en", "assistant_contact_new_squad"), true))
	modal := awaitAssistantTaskControl(w, w.Bounds, ui.RoleDialog, "New group")
	if w.App.Page != native.ConversationPage || w.App.Sidebar.Selected != session.ID.String() {
		t.Fatalf("the group editor replaced the originating session on %q", w.App.Page)
	}
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return modal.Bounds }, ui.RoleButton, "Cancel"))
	w.Await("cancelling the group editor did not return to the same conversation", func() bool {
		_, open := w.Tester.AccessByRole(ui.RoleDialog, "New group")
		return !open && w.App.Page == native.ConversationPage && w.App.Sidebar.Selected == session.ID.String()
	})
}

// anyContactPrompt reports whether the welcome shows one of a Bot's starter
// prompts; the welcome picks a random few from the pool.
func anyContactPrompt(w *support.Window, area ui.Rect) bool {
	for _, key := range []string{"ability", "project", "bug", "feature", "review", "refactor", "test", "perf"} {
		if assistantColumnText(w, area, assistantTaskCatalog.In("en", "assistant_contact_prompt_"+key)) {
			return true
		}
	}
	return false
}
