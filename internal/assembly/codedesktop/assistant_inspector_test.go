package codedesktop_test

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestGroupContactCardShowsWaitingTaskAndMemberMention(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 1250)

	project := w.CreateProject("Design System", t.TempDir())
	roleID, teamID := protocol.NewRoleID(), nativeprotocol.TeamID(protocol.NewRoleID())
	const (
		roleName = "Maya"
		roleDesc = "Audits spacing and keyboard focus."
		teamName = "Design Team"
		teamDesc = "Owns desktop UI consistency and accessibility."
		teamInst = "Check contrast, spacing, and focus order before sign-off."
	)
	fixtureModel := map[string]any{"provider": config.Provider, "model": config.Model}
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": roleID, "key": "maya", "name": roleName, "revision": 0,
			"description": roleDesc, "read_only": true, "skills": []string{},
			"instructions": "Review UI polish.", "model": fixtureModel,
		},
	}))
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{
		"expected_revision": 0,
		"team": map[string]any{
			"id": teamID, "key": "design_team", "name": teamName, "revision": 0,
			"description": teamDesc, "instructions": teamInst, "lead": roleID, "members": []protocol.RoleID{roleID},
			"model": fixtureModel,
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
		"project": project.ID, "expected_revision": 0, "lead": "team:" + teamID.String(),
		"goal": "Keep UI consistent and accessible.", "autonomy": workitems.AutonomyPropose,
	})

	// A pre-reviewed card with an owner ask appears in the group Contact Card's waiting state.
	item, err = store.Deliver(item.ID, item.Revision, "Spacing and keyboard focus checked.")
	if err != nil {
		t.Fatal(err)
	}
	const ownerAsk = "Approve inspector timeline"
	item, err = store.CompletePreReviewWithAsk(item.ID, item.Revision, "Spacing and focus verified.", ownerAsk)
	if err != nil {
		t.Fatal(err)
	}

	openAssistantContactCard(w, teamName)
	awaitAssistantWorkspaceComposer(w, false, project.Name)
	w.Await("group contact card did not show the team overview and waiting task", func() bool {
		main := assistantMain(w)
		return assistantColumnText(w, main, teamName) && assistantColumnText(w, main, item.Title) &&
			assistantColumnText(w, main, ownerAsk+" · "+teamName) && assistantColumnText(w, main, "Group settings")
	})

	// A task row's context menu answers its state, and mentions it in the chat.
	row, _ := assistantTextBounds(w, assistantMain(w), item.Title)
	w.Tester.RightClickAt(row.X+row.W/2, row.Y+row.H/2)
	w.Tester.Frame()
	label := func(key string) string { return assistantTaskCatalog.In("en", key) }
	if menu := w.Tester.Menu(); !slices.Contains(menu, label("assistant_task_menu_mention")) || !slices.Contains(menu, label("assistant_boss_confirm")) ||
		!slices.Contains(menu, label("assistant_boss_rework")) || !slices.Contains(menu, label("assistant_task_menu_copy_number")) {
		t.Fatalf("waiting task menu = %q", menu)
	}
	if err := w.Tester.ChooseMenuItem(label("assistant_task_menu_mention")); err != nil {
		t.Fatal(err)
	}
	w.Await("Mention in chat did not put the task in the draft", func() bool {
		main, _ := assistantColumns(w)
		field, ok := assistantComposer(w, main)
		return ok && strings.Contains(field.Value, "#T-"+strconv.FormatUint(item.ID, 10))
	})
	w.Tester.Key(ui.Cmd, ui.KeyA)
	w.Tester.Key(0, ui.KeyBackspace)

	w.Click(awaitAssistantWorkspaceComposer(w, false, project.Name))
	chooseAssistantMention(w, "@Maya", roleName)
	const message = "@Maya Check spacing."
	w.Tester.Type("Check spacing.")
	awaitAssistantRecipientDraft(w, message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	w.Await("group chat did not give one reply to the member mention", func() bool {
		sessions := w.Controller.Snapshot().Sessions
		log, shown := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		// The card needed the conversation's first message, one request before this.
		return len(script.Requests()) == 2 && len(sessions) == 1 && sessions[0].Association != nil &&
			sessions[0].Association.ID == teamID.String() && sessions[0].Activity.Run != nil &&
			sessions[0].Activity.Run.Status == protocol.ConversationStatusCompleted && shown &&
			assistantColumnText(w, log.Bounds, message) && assistantColumnText(w, log.Bounds, "Done")
	})
}

func TestContactInspectorProjectsLiveBotAndSquadMemories(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, nodetest.NewScript(nodetest.Step{}), node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	fixtureModel := &nativeprotocol.RoleModel{Provider: config.Provider, Model: config.Model}
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1640, 1400)
	project := w.CreateProject("Design system", t.TempDir())
	createRole := func(key, name string) protocol.RoleID {
		t.Helper()
		role := nativeprotocol.DefaultRoleProfile()
		role.ID, role.Key, role.Name = protocol.NewRoleID(), key, name
		role.Description, role.Instructions = name+" reviews changes.", "Review changes."
		role.Model = fixtureModel
		w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{"expected_revision": 0, "role": role}))
		return role.ID
	}
	maya, kai := createRole("maya", "Maya"), createRole("kai", "Kai")
	squad := nativeprotocol.DefaultTeamProfile()
	squad.ID, squad.Key, squad.Name = nativeprotocol.NewTeamID(), "studio", "Studio"
	squad.Members, squad.Instructions = []protocol.RoleID{maya, kai}, "Review together."
	squad.Model = fixtureModel
	w.Do(nodetest.DecodeCommand(t, "put_team", map[string]any{"expected_revision": 0, "team": squad}))
	label := func(key string) string { return assistantTaskCatalog.In("en", key) }
	card := func() ui.Rect { return assistantMain(w) }
	openAssistantContactCard(w, "Maya")
	w.Await("a Bot without memories showed a memory section", func() bool {
		return assistantColumnText(w, card(), "Maya reviews changes.") && !assistantColumnText(w, card(), label("assistant_contact_memory"))
	})
	onMemorySettings := func(role protocol.RoleID) bool {
		return w.App.Settings.Section == "settings_memory" && w.App.Settings.ManagedNode == owner.ID().String() && w.App.Settings.MemorySettings.Bot == role.String()
	}
	closeEditor := func() {
		t.Helper()
		w.Tester.Key(0, ui.KeyEscape)
		w.Await("the memory editor did not close", func() bool {
			_, found := w.Tester.AccessByRole(ui.RoleTextField, support.Label("memory_title"))
			return !found
		})
	}
	put := func(role protocol.RoleID, title string, project *string) protocol.MemorySummary {
		t.Helper()
		id := role.String()
		return support.Result[protocol.MemoryEntry](t, w.Do(protocol.Command{Kind: "save_memory_entry", Data: protocol.CommandSaveMemoryEntryPayload{
			Bot: &id, Project: project, Title: title, Kind: "reference", Body: "Details of " + title,
		}})).Summary
	}
	projectID := project.ID.String()
	titles := []string{"Label contrast", "Keyboard focus", "Error states", "Tab order", "Empty lists", "Release checklist"}
	var entries []protocol.MemorySummary
	for _, title := range titles {
		entries = append(entries, put(maya, title, &projectID))
	}
	put(kai, "Private API rules", nil)
	slices.SortFunc(entries, func(a, b protocol.MemorySummary) int {
		if age := cmp.Compare(b.UpdatedAtMs, a.UpdatedAtMs); age != 0 {
			return age
		}
		return strings.Compare(a.ID, b.ID)
	})
	selected := entries[0].Title
	updated := assistantTaskCatalog.In("en", "assistant_contact_memory_updated", "when", time.UnixMilli(entries[0].UpdatedAtMs).Local().Format("2006-01-02 15:04"))
	w.Await("the live contact card did not show five updated entries from this Bot", func() bool {
		y := float32(-1)
		for _, entry := range entries[:5] {
			button, shown := assistantColumnControl(w, card(), ui.RoleButton, entry.Title)
			if !shown || button.Bounds.Y <= y {
				return false
			}
			y = button.Bounds.Y
		}
		_, older := assistantColumnControl(w, card(), ui.RoleButton, entries[5].Title)
		hasProject := assistantColumnText(w, card(), updated+" · "+project.Name)
		_, other := assistantColumnControl(w, card(), ui.RoleButton, "Private API rules")
		_, all := assistantColumnControl(w, card(), ui.RoleButton, label("assistant_contact_memory_all"))
		return !older && hasProject && !other && all && assistantColumnText(w, card(), support.Label("memory_reference"))
	})
	w.Click(awaitAssistantTaskControl(w, card, ui.RoleButton, selected))
	w.Await("the entry did not open its saved content in memory settings", func() bool {
		title, found := w.Tester.AccessByRole(ui.RoleTextField, support.Label("memory_title"))
		for _, field := range w.Tester.AccessAll() {
			if field.Name == support.Label("memory_body") && field.Value == "Details of "+selected {
				return onMemorySettings(maya) && found && title.Value == selected && w.Tester.HasText(support.Label("memory_editor"))
			}
		}
		return false
	})
	closeEditor()
	openAssistantContactCard(w, "Maya")
	w.Click(awaitAssistantTaskControl(w, card, ui.RoleButton, label("assistant_contact_memory_all")))
	w.Await("View all did not scope the memory page to this Bot", func() bool {
		return onMemorySettings(maya) && w.Tester.HasText(titles[0]) && w.Tester.HasText(titles[5]) && !w.Tester.HasText("Private API rules")
	})
	// A Group without a lead cannot start its chat, so it shows no card yet.
	openAssistantSidebar(w, "Studio")
	w.Await("the squad showed a memory section of its own", func() bool {
		return assistantColumnText(w, card(), "Choose group lead") &&
			!assistantColumnText(w, card(), label("assistant_contact_memory"))
	})
}
