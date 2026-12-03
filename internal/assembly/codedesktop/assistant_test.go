package codedesktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantWorkspaceKeepsNavigationAndMountsNativeConversation(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	w.Tester.SetSize(1760, 910)
	project := w.CreateProject("Assistant fixture", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
	const ordinaryTitle = "Release planning"
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{
		Session: ordinary.ID, ExpectedRevision: ordinary.Revision, Title: ordinaryTitle,
	}})
	put := func(kind, data string) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"kind": kind, "data": json.RawMessage(data)})
		if err != nil {
			t.Fatal(err)
		}
		var command protocol.Command
		if err := json.Unmarshal(body, &command); err != nil {
			t.Fatal(err)
		}
		w.Do(command)
	}
	roleID, teamID := protocol.NewRoleID().String(), protocol.NewRoleID().String()
	fixtureModel := `{"provider":"` + ordinary.Config.Provider.String() + `","model":"` + ordinary.Config.Model + `"}`
	put("put_role", `{"expected_revision":0,"role":{"id":"`+roleID+`","key":"reviewer","name":"Release reviewer","revision":0,"description":"","read_only":true,"skills":[],"instructions":"","model":`+fixtureModel+`}}`)
	put("put_team", `{"expected_revision":0,"team":{"id":"`+teamID+`","key":"release","name":"Release team","revision":0,"description":"","instructions":"Coordinate release work.","members":["`+roleID+`"],"model":`+fixtureModel+`}}`)
	callDesktopBoard[workitems.Charter](t, w, "charter_save", project.ID, map[string]any{
		"project": project.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Coordinate release work.", "autonomy": workitems.AutonomyPropose,
	})
	// The same Chat sidebar contains native project conversations and both kinds of contact.
	w.App.Navigate(native.ConversationPage)
	for _, name := range []string{"Release team", "Release reviewer"} {
		awaitAssistantButton(w, name, true)
	}
	button := func(name string, sidebar bool) ui.AccessInfo { return awaitAssistantButton(w, name, sidebar) }
	w.Click(button("Release reviewer", true))
	composer := func(welcome bool) ui.AccessInfo { return awaitAssistantWorkspaceComposer(w, welcome, project.Name) }
	assertHistorySize := func(sessions, turns int) {
		t.Helper()
		state := w.Controller.Snapshot()
		if got := len(script.Requests()); len(state.Sessions) != sessions || got != turns || len(state.Turns) != 0 {
			t.Fatalf("unexpected Node activity: %d sessions, %d model calls, %d active turns; want %d sessions and %d calls", len(state.Sessions), got, len(state.Turns), sessions, turns)
		}
	}
	awaitReply := func(text, target, kind string, sent int) protocol.Session {
		t.Helper()
		var result protocol.Session
		w.Await("the first message was not shown and acknowledged for "+target, func() bool {
			if w.Tester.HasText(support.Label("session_changed")) {
				t.Fatalf("viewing %s emitted a stale session conflict", target)
			}
			state := w.Controller.Snapshot()
			for _, s := range state.Sessions {
				if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == kind && a.ID == target {
					result = s
				}
			}
			log, observed := w.Controller.Conversation(result.ID)
			run := result.Activity.Run
			main, _ := assistantColumns(w)
			transcript, shown := assistantColumnControl(w, main, ui.RoleLog, "")
			return observed && run != nil && run.Status == protocol.ConversationStatusCompleted &&
				!result.Activity.Attention.Unread && len(log.Snapshot.Page.Runs) == 1 && len(state.Turns) == 0 &&
				len(script.Requests()) == sent && shown && assistantColumnText(w, transcript.Bounds, text) &&
				!assistantWelcomeShown(w, main)
		})
		assertHistorySize(sent+1, sent)
		return result
	}
	field := composer(true)
	assertHistorySize(1, 0)
	const firstMessage = "Draft the release summary."
	w.Click(field)
	w.Tester.Type(firstMessage)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	bot := awaitReply(firstMessage, roleID, workitems.BotDeskAssociation, 1)
	if bot.Project != nil {
		t.Fatalf("sending directly in Bot chat used project %s", *bot.Project)
	}
	assistantSession := bot.ID
	if assistantSession == ordinary.ID {
		t.Fatal("the assistant used an unrelated ordinary session")
	}
	const legacyDraft = "Keep the release draft."
	w.Click(composer(false))
	w.Tester.Type(legacyDraft)
	awaitAssistantRecipientDraft(w, legacyDraft)
	for range 3 {
		w.Click(button(ordinaryTitle, true))
		w.Await("the project's ordinary conversation did not open from the shared sidebar", func() bool {
			return w.App.Page == native.ConversationPage && w.App.FocusedConversation() == ordinary.ID.String() && assistantShowsConversation(w, assistantMain(w))
		})
		w.Click(button("Release reviewer", true))
		awaitAssistantRecipientDraft(w, legacyDraft)
		assertHistorySize(2, 1)
	}
	// Folding the project list keeps the current transcript and unsent draft.
	for _, expanded := range []bool{false, true} {
		w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantSidebar(assistantMain(w)) },
			ui.RoleDisclosure, support.Label("projects")))
		awaitAssistantProjectSection(w, project.Name, expanded)
		awaitAssistantRecipientDraft(w, legacyDraft)
		assertHistorySize(2, 1)
	}
}

// A Bot chat's welcome sits near its editor; once it has turns, a short
// history reads from the top as any chat's does, without moving after it
// first shows.
func TestSailryKeepsWelcomeNearInputAndHistoryAtTop(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	config := nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 910)
	welcome := "Release Bot"
	w.Do(nodetest.DecodeCommand(t, "put_role", map[string]any{
		"expected_revision": 0,
		"role": map[string]any{
			"id": protocol.NewRoleID(), "key": "release_bot", "name": welcome, "revision": 0,
			"description": "", "read_only": false, "skills": []string{}, "instructions": "",
			"model": map[string]any{"provider": config.Provider, "model": config.Model},
		},
	}))
	openAssistantSidebar(w, welcome)
	awaitGap := func(anchor string, transcript bool, maxGap float32) ui.AccessInfo {
		t.Helper()
		var field ui.AccessInfo
		var gap float32
		var lastVisible bool
		w.Await(fmt.Sprintf("%q and the group editor did not reach stable bounds", anchor), func() bool {
			main, _ := assistantColumns(w)
			entry, composing := assistantComposer(w, main)
			field = entry
			column := main
			if transcript {
				log, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
				if !mounted {
					return false
				}
				column = log.Bounds
			}
			distance, visible := assistantComposerGap(w, column, entry.Bounds, anchor)
			stable := visible && composing && lastVisible && distance == gap
			gap, lastVisible = distance, visible && composing
			return stable
		})
		if gap < 0 || gap > maxGap {
			t.Errorf("%q ended %.1f px above the group editor; want 0–%.0f px", anchor, gap, maxGap)
		}
		return field
	}
	// The Bot's starter prompts sit between its welcome and the editor.
	w.Click(awaitGap(welcome, false, 128))
	const message = "A short chat message."
	w.Tester.Type(message)
	awaitAssistantRecipientDraft(w, message)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	// The first frame that shows the message is where it stays.
	var first, top float32
	seen, frames := false, 0
	w.Await("the short history did not settle at the transcript's top", func() bool {
		log, mounted := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		if !mounted {
			return false
		}
		anchor, shown := assistantTextBounds(w, log.Bounds, message)
		if !shown || !assistantColumnText(w, log.Bounds, "Done") {
			return false
		}
		top = anchor.Y - log.Bounds.Y
		if !seen {
			first, seen = top, true
		}
		frames++
		return frames >= 3
	})
	if top != first || top < 0 || top > 120 {
		t.Errorf("the message showed %.1f px under the transcript's top, then %.1f px; want it to stay within 120 px", first, top)
	}
	if len(script.Requests()) != 1 {
		t.Fatal("the layout check did not make exactly one scripted turn")
	}
}

// The Shell's workspace details have their own saved width. Read the actual
// dividers and window size. With no details, the main column spans to the window edge.
func assistantColumns(w *support.Window) (main, details ui.Rect) {
	return assistantColumnsWithLabels(w, support.Label)
}

func assistantColumnsWithLabels(w *support.Window, label func(string) string) (main, details ui.Rect) {
	var nav, side ui.Rect
	for _, entry := range w.Tester.AccessAll() {
		if b := entry.Bounds; entry.Offscreen || b.W <= 0 || b.H <= b.W {
			continue
		}
		switch entry.Name {
		case label("sidebar_toggle"):
			nav = entry.Bounds
		case label("details"):
			side = entry.Bounds
		}
	}
	window := w.Bounds()
	left, top := nav.X+nav.W/2, nav.Y
	if nav.W <= 0 || left >= window.W || top >= window.H {
		return ui.Rect{}, ui.Rect{}
	}
	right := window.W
	if split := side.X + side.W/2; side.W > 0 && split > left && split < right {
		right = split
		details = ui.Rect{X: right, Y: side.Y, W: window.W - right, H: window.H - side.Y}
	}
	return ui.Rect{X: left, Y: top, W: right - left, H: window.H - top}, details
}

func inAssistantColumn(column, b ui.Rect) bool {
	return b.W > 0 && b.H > 0 && b.X >= column.X && b.Y >= column.Y &&
		b.X+b.W <= column.X+column.W && b.Y+b.H <= column.Y+column.H
}

func assistantColumnText(w *support.Window, column ui.Rect, text string) bool {
	_, ok := assistantTextBounds(w, column, text)
	return ok
}

func assistantTextBounds(w *support.Window, column ui.Rect, text string) (ui.Rect, bool) {
	for _, entry := range w.Tester.AccessAll() {
		if (entry.Name == text || entry.Value == text) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return entry.Bounds, true
		}
	}
	if bounds, ok := w.Tester.Find(text); ok && inAssistantColumn(column, bounds) {
		return bounds, true
	}
	return ui.Rect{}, false
}

// assistantLowestTextBounds is the last-drawn copy of text in column, as
// a welcome's name below the column header that repeats it.
func assistantLowestTextBounds(w *support.Window, column ui.Rect, text string) (ui.Rect, bool) {
	var found ui.Rect
	var shown bool
	for _, entry := range w.Tester.AccessAll() {
		if (entry.Name == text || entry.Value == text) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) && (!shown || entry.Bounds.Y > found.Y) {
			found, shown = entry.Bounds, true
		}
	}
	return found, shown
}

// assistantWelcomeShown reports a conversation that has not started: a
// named agent's welcome shows its avatar and name, with no transcript yet.
func assistantWelcomeShown(w *support.Window, column ui.Rect) bool {
	_, history := assistantColumnControl(w, column, ui.RoleLog, "")
	return !history
}

func assistantColumnControl(w *support.Window, column ui.Rect, role ui.Role, name string) (ui.AccessInfo, bool) {
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == role && (name == "" || entry.Name == name) && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return entry, true
		}
	}
	return ui.AccessInfo{}, false
}

func assistantComposer(w *support.Window, column ui.Rect) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, column, ui.RoleTextField, support.Label("composer"))
}

func assistantComposerGap(w *support.Window, column, editor ui.Rect, text string) (float32, bool) {
	anchor, shown := assistantLowestTextBounds(w, column, text)
	return editor.Y - (anchor.Y + anchor.H), shown && editor.X < anchor.X+anchor.W && anchor.X < editor.X+editor.W
}

func awaitAssistantWorkspaceComposer(w *support.Window, welcome bool, projects ...string) ui.AccessInfo {
	w.T.Helper()
	var field ui.AccessInfo
	w.Await(fmt.Sprintf("recipient chat did not show a writable composer without project controls (welcome=%t)", welcome), func() bool {
		main, _ := assistantColumns(w)
		entry, ok := assistantComposer(w, main)
		field = entry
		if !ok || entry.Disabled || entry.ReadOnly || assistantWorkspaceProjectControl(w, projects...) {
			return false
		}
		return assistantWelcomeShown(w, main) == welcome
	})
	return field
}

func assistantMentionList(w *support.Window, column ui.Rect) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, column, ui.RoleList, support.Label("reference_title"))
}

func chooseAssistantMention(w *support.Window, query, label string) {
	w.T.Helper()
	w.Tester.Type(query)
	var option ui.AccessInfo
	w.Await("no assistant @ option "+label, func() bool {
		main, _ := assistantColumns(w)
		list, shown := assistantMentionList(w, main)
		row, found := assistantColumnControl(w, list.Bounds, ui.RoleOption, label)
		stable := row.Bounds == option.Bounds
		option = row
		return shown && found && !row.Disabled && stable
	})
	w.Click(option)
}

func assistantSidebar(main ui.Rect) ui.Rect {
	return ui.Rect{X: native.RailWidth, Y: main.Y, W: main.X - native.RailWidth, H: main.H}
}

func awaitAssistantProjectSection(w *support.Window, project string, expanded bool) {
	w.T.Helper()
	w.Await(fmt.Sprintf("project disclosure did not settle to %v", expanded), func() bool {
		sidebar := assistantSidebar(assistantMain(w))
		trigger, shown := assistantColumnControl(w, sidebar, ui.RoleDisclosure, support.Label("projects"))
		_, row := assistantColumnControl(w, sidebar, ui.RoleDisclosure, project)
		return shown && !trigger.Disabled && trigger.Expanded == expanded && row == expanded
	})
}

// openAssistantSidebar enters a Code surface through its ordinary Chat sidebar row.
func openAssistantSidebar(w *support.Window, name string) {
	w.T.Helper()
	w.App.Navigate(native.ConversationPage)
	w.Click(awaitAssistantButton(w, name, true))
}

// openAssistantContactCard opens a Bot's or Group's conversation with its
// contact card: a new chat has no card until its first message, so one is
// sent when the contact has no conversation yet.
func openAssistantContactCard(w *support.Window, name string) {
	w.T.Helper()
	openAssistantSidebar(w, name)
	// The chat mounts its conversation a few frames after the row opens it:
	// what it shows counts once it holds for several frames.
	var field ui.AccessInfo
	var fresh bool
	steady := 0
	w.Await("the chat with "+name+" did not settle", func() bool {
		main, _ := assistantColumns(w)
		entry, ok := assistantComposer(w, main)
		_, conversation := assistantColumnControl(w, main, ui.RoleLog, "")
		welcome := assistantWelcomeShown(w, main)
		if !ok || entry.Disabled || welcome == conversation || welcome != fresh {
			field, fresh, steady = entry, welcome, 0
			return false
		}
		field, steady = entry, steady+1
		return steady >= 5
	})
	if !fresh {
		return
	}
	w.Click(field)
	w.Tester.Type("Hello")
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	// The docked chat keeps its draft selection; the card shows once the
	// message admits the conversation.
	w.Await("the first message to "+name+" did not bring its contact card", func() bool {
		main := assistantMain(w)
		for _, key := range []string{"assistant_card_bot_settings", "assistant_card_group_settings"} {
			if _, ok := assistantColumnControl(w, main, ui.RoleButton, assistantTaskCatalog.In("en", key)); ok {
				return true
			}
		}
		return false
	})
}

func openAssistantProjectSettings(w *support.Window, project string) string {
	w.T.Helper()
	const group = "Project maintainers"
	var teamID nativeprotocol.TeamID
	for _, team := range w.Controller.Snapshot().Teams {
		if team.Name == group {
			teamID = team.ID
			break
		}
	}
	create := teamID == (nativeprotocol.TeamID{})
	if create {
		var model *nativeprotocol.RoleModel
		for _, p := range w.Controller.Snapshot().Providers {
			if p.Enabled && len(p.Models) > 0 {
				id := p.DefaultModel
				if id == "" {
					id = p.Models[0].ID
				}
				model = &nativeprotocol.RoleModel{Provider: p.ID, Model: id}
				break
			}
		}
		role := nativeprotocol.DefaultRoleProfile()
		role.ID, role.Key, role.Name = protocol.NewRoleID(), "maintainer", "Maintainer"
		role.Model = model
		w.Do(nodetest.DecodeCommand(w.T, "put_role", map[string]any{"expected_revision": 0, "role": role}))
		team := nativeprotocol.DefaultTeamProfile()
		team.ID, team.Key, team.Name = nativeprotocol.NewTeamID(), "maintainers", group
		team.Members = []protocol.RoleID{role.ID}
		team.Model = model
		w.Do(nodetest.DecodeCommand(w.T, "put_team", map[string]any{"expected_revision": 0, "team": team}))
		teamID = team.ID
	}
	openAssistantContactCard(w, group)
	card := func() ui.Rect { return assistantMain(w) }
	// Switch to the Contact Card's Projects tab (kit.Segmented uses RoleRadio/RoleButton).
	w.Await("contact card Projects tab did not appear", func() bool {
		for _, e := range w.Tester.AccessAll() {
			if e.Name == assistantTaskCatalog.In("en", "assistant_card_tab_projects") && !e.Disabled && !e.Offscreen &&
				(e.Role == ui.RoleRadio || e.Role == ui.RoleButton || e.Role == ui.RoleTab) {
				w.Click(e)
				return true
			}
		}
		return false
	})
	if create {
		bind := awaitAssistantTaskControl(w, card, ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_group_bind_project"))
		clickAssistantProjectOption(w, bind, project)
	}
	// Open the bound project's settings from its row menu.
	more := awaitAssistantTaskControl(w, card, ui.RoleMenuButton, "More actions")
	clickAssistantProjectOption(w, more, assistantTaskCatalog.In("en", "assistant_contact_configure"))
	return "team:" + teamID.String()
}

func awaitAssistantButton(w *support.Window, name string, sidebar bool) ui.AccessInfo {
	w.T.Helper()
	var found ui.AccessInfo
	w.Await("no enabled assistant button "+name, func() bool {
		column, _ := assistantColumns(w)
		if sidebar {
			column = assistantSidebar(column)
		}
		entry, ok := assistantColumnControl(w, column, ui.RoleButton, name)
		stable := found.Bounds == entry.Bounds
		found = entry
		return ok && !entry.Disabled && stable
	})
	return found
}

func assistantMain(w *support.Window) ui.Rect {
	main, _ := assistantColumns(w)
	return main
}

func awaitAssistantRecipientButton(w *support.Window, name string) ui.AccessInfo {
	w.T.Helper()
	return awaitAssistantTaskControl(w, func() ui.Rect { return assistantMain(w) }, ui.RoleButton, name)
}

func assistantPopoverAbove(w *support.Window, trigger ui.AccessInfo) (ui.AccessInfo, bool) {
	if !trigger.Expanded {
		return ui.AccessInfo{}, false
	}
	for _, entry := range w.Tester.AccessAll() {
		b, anchor := entry.Bounds, trigger.Bounds
		if entry.Role == ui.RolePopup && !entry.Offscreen && b.W > 0 && b.H > 0 &&
			b.X < anchor.X+anchor.W && anchor.X < b.X+b.W && b.Y+b.H <= anchor.Y {
			return entry, true
		}
	}
	return ui.AccessInfo{}, false
}

func assistantShowsConversation(w *support.Window, column ui.Rect) bool {
	_, composer := assistantComposer(w, column)
	_, transcript := assistantColumnControl(w, column, ui.RoleLog, "")
	return composer || transcript
}

func assistantColumnHeader(column ui.Rect) ui.Rect {
	return ui.Rect{X: column.X, W: column.W, H: native.HeaderHeight}
}

func assistantRecipientHeader(w *support.Window) ui.Rect {
	return assistantColumnHeader(assistantMain(w))
}

func awaitAssistantDraft(w *support.Window, text string) {
	w.T.Helper()
	awaitAssistantDraftIn(w, text, assistantMain)
}

func awaitAssistantRecipientDraft(w *support.Window, text string) {
	w.T.Helper()
	awaitAssistantDraftIn(w, text, assistantMain)
}

func awaitAssistantDraftIn(w *support.Window, text string, column func(*support.Window) ui.Rect) {
	w.T.Helper()
	w.Await(fmt.Sprintf("the native draft %q is missing", text), func() bool {
		field, ok := assistantComposer(w, column(w))
		return ok && field.Value == text
	})
}

func clickAssistantProjectOption(w *support.Window, picker ui.AccessInfo, label string) {
	w.T.Helper()
	w.Click(picker)
	// The Kit popup is animated; use its settled bounds for the pointer click.
	w.Tester.Advance(200 * time.Millisecond)
	var option ui.AccessInfo
	w.Await("no assistant project option "+label, func() bool {
		entry, ok := assistantMenuOption(w, label)
		option = entry
		return ok
	})
	w.Click(option)
}

func assistantMenuOption(w *support.Window, label string) (ui.AccessInfo, bool) {
	for _, entry := range w.Tester.AccessAll() {
		if entry.Name == label && (entry.Role == ui.RoleMenuItem || entry.Role == ui.RoleMenuItemCheckBox) &&
			!entry.Disabled && !entry.Offscreen && entry.Bounds.W > 0 && entry.Bounds.H > 0 {
			return entry, true
		}
	}
	return ui.AccessInfo{}, false
}

func assistantWorkspaceProjectControl(w *support.Window, projects ...string) bool {
	column := assistantMain(w)
	column.Y, column.H = 0, column.Y+column.H
	labels := append([]string{"Project", support.Label("composer_workspace_no_project"), support.Label("composer_no_project")}, projects...)
	for _, entry := range w.Tester.AccessAll() {
		if !entry.Offscreen && inAssistantColumn(column, entry.Bounds) && (entry.Role == ui.RoleMenuButton || entry.Role == ui.RoleButton) &&
			slices.Contains(labels, entry.Name) {
			return true
		}
	}
	return false
}

func assistantHasGroupChatOverrides(w *support.Window, column ui.Rect, label func(string) string) bool {
	labels := []string{
		label("composer_mode_code"), label("composer_mode_plan"), label("composer_mode_flagship"),
		label("composer_permission_ask"), label("composer_permission_project"), label("composer_permission_full"),
		label("composer_execution_model"), label("composer_team_manage"), label("composer_team_lead"),
	}
	for _, entry := range w.Tester.AccessAll() {
		if !entry.Offscreen && (entry.Role == ui.RoleButton || entry.Role == ui.RoleMenuButton) &&
			inAssistantColumn(column, entry.Bounds) && slices.Contains(labels, entry.Name) {
			return true
		}
	}
	return false
}
