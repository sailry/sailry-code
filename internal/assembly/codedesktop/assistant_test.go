package codedesktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	nodetest "github.com/sailry/sailry-code/internal/testsupport/node"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

const (
	assistantBotName    = "Sailry Bot"
	assistantTaskAction = "Task conversation"
)

func TestAssistantWorkspaceKeepsNavigationAndMountsNativeConversation(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	store := workitems.NewStore(n.Profile)
	const title = "Review release notes"
	// Upgrade fixture: earlier profiles can contain an unassigned manual card.
	item, err := store.Create(workitems.Draft{Node: owner.ID(), Title: title})
	if err != nil {
		t.Fatal(err)
	}
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	project := w.CreateProject("Assistant fixture", t.TempDir())
	ordinary := w.OpenProjectSession(project.ID)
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
	put("put_role", `{"expected_revision":0,"role":{"id":"`+roleID+`","key":"reviewer","name":"Release reviewer","revision":0,"description":"","read_only":true,"skills":[],"instructions":""}}`)
	put("put_team", `{"expected_revision":0,"team":{"id":"`+teamID+`","key":"release","name":"Release team","revision":0,"description":"","instructions":"Coordinate release work.","members":["`+roleID+`"]}}`)
	w.App.Navigate(assistant.PageID)
	button := func(name string, sidebar bool) ui.AccessInfo { return awaitAssistantButton(w, name, sidebar) }
	w.Click(button("Board", true))
	w.App.RevealDetails()
	awaitItem := func(status workitems.Status, session protocol.SessionID) {
		t.Helper()
		w.Await("work item was not saved with state "+string(status), func() bool {
			items, err := store.List()
			return err == nil && len(items) == 1 && items[0].ID == item.ID && items[0].Title == title && items[0].Status == status && items[0].Session == session
		})
	}
	awaitItem(workitems.Todo, protocol.SessionID{})
	awaitCard := func() {
		t.Helper()
		w.Await("work item was not rendered in the board", func() bool {
			main, _ := assistantColumns(w)
			return assistantBoardVisible(w, main) && assistantColumnText(w, main, title)
		})
	}
	awaitCard()
	assertAssistantBoardWithoutSelection(w)
	_ = button(assistantBotName, true)
	if w.App.Page != assistant.PageID {
		t.Fatalf("board escaped the assistant workspace: %q", w.App.Page)
	}
	w.Click(button(assistantBotName, true))
	composer := func(welcome bool) ui.AccessInfo {
		t.Helper()
		var field ui.AccessInfo
		w.Await("the embedded native conversation was not mounted", func() bool {
			main, _ := assistantColumns(w)
			entry, ok := assistantComposer(w, main)
			field = entry
			return ok && assistantColumnText(w, main, support.Label("welcome_title")) == welcome
		})
		return field
	}
	assertHistorySize := func(sessions, turns int) {
		t.Helper()
		state := w.Controller.Snapshot()
		if got := len(script.Requests()); len(state.Sessions) != sessions || got != turns || len(state.Turns) != 0 {
			t.Fatalf("unexpected Node activity: %d sessions, %d model calls, %d active turns; want %d sessions and %d calls", len(state.Sessions), got, len(state.Turns), sessions, turns)
		}
	}
	awaitReply := func(text, target string, sent int) protocol.Session {
		t.Helper()
		var result protocol.Session
		w.Await("the first message was not shown and acknowledged for "+target, func() bool {
			if w.Tester.HasText(support.Label("session_changed")) {
				t.Fatalf("viewing %s emitted a stale session conflict", target)
			}
			state := w.Controller.Snapshot()
			for _, s := range state.Sessions {
				if a := s.Association; a != nil && a.Namespace == "sailry-code" && a.Kind == "assistant" && a.ID == target {
					result = s
				}
			}
			log, observed := w.Controller.Conversation(result.ID)
			// The board uses the session's activity, not the turn list or history,
			// for its running strip. Its removal moves the card's Open button.
			run := result.Activity.Run
			return observed && run != nil && run.Status == protocol.ConversationStatusCompleted &&
				!result.Activity.Attention.Unread && len(log.Snapshot.Page.Runs) == 1 && len(state.Turns) == 0 &&
				len(script.Requests()) == sent && w.Tester.HasText(text) && !w.Tester.HasText(support.Label("welcome_title"))
		})
		assertHistorySize(sent+1, sent)
		return result
	}
	field := composer(true)
	assertHistorySize(1, 0)
	const firstMessage = "Draft the release summary."
	w.Click(field)
	w.Tester.Type(firstMessage)
	w.Click(button(support.Label("send"), false))
	assistantSession := awaitReply(firstMessage, "sailry", 1).ID
	if assistantSession == ordinary.ID {
		t.Fatal("the assistant used an unrelated ordinary session")
	}
	const legacyDraft = "Keep the release draft."
	w.Click(composer(false))
	w.Tester.Type(legacyDraft)
	awaitAssistantDraft(w, legacyDraft, false)
	w.Click(button("Board", true))
	w.Click(button("Link to current conversation", false))
	awaitItem(workitems.Todo, assistantSession)
	item.Session = assistantSession
	move := func(label string, status workitems.Status) ui.AccessInfo {
		t.Helper()
		w.Click(button(label, false))
		awaitItem(status, assistantSession)
		// A committed move can precede the board's reload. Target the card's
		// action in its destination lane, not the still-rendered source lane.
		var action ui.AccessInfo
		w.Await("the moved card's task conversation action did not appear in "+label, func() bool {
			lane, shown := w.Tester.AccessByRole(ui.RoleGroup, label)
			entry, found := assistantItemAction(w, item, assistantTaskAction, false)
			action = entry
			return shown && !lane.Offscreen && found && inAssistantColumn(lane.Bounds, entry.Bounds)
		})
		return action
	}
	move("In progress", workitems.InProgress)
	w.Click(move("Done", workitems.Done))
	awaitAssistantTask(w, item, assistantSession, firstMessage)
	awaitAssistantDraft(w, legacyDraft, true)
	assertHistorySize(2, 1)
	w.Click(button(assistantBotName, true))
	awaitAssistantBotConversation(w, item, firstMessage)
	awaitAssistantDraft(w, legacyDraft, false)
	awaitAssistantBotActivity(w)
	w.Click(button(assistantItemNumber(item), false))
	awaitCard()
	awaitAssistantTask(w, item, assistantSession, firstMessage)
	w.Click(button(assistantBotName, true))
	for range 3 {
		w.App.Navigate(native.ConversationPage)
		w.Tester.Frame()
		w.App.Navigate(assistant.PageID)
		awaitAssistantBotConversation(w, item, firstMessage)
		awaitAssistantDraft(w, legacyDraft, false)
		assertHistorySize(2, 1)
	}
	w.Click(button("Release team", true))
	const teamMessage = "Review the release checklist."
	w.Click(composer(true))
	w.Tester.Type(teamMessage)
	w.Click(button("Release reviewer", true))
	composer(true)
	assertHistorySize(2, 1)
	w.Click(button("Release team", true))
	awaitAssistantDraft(w, teamMessage, false)
	w.Click(button(support.Label("send"), false))
	team := awaitReply(teamMessage, "team:"+teamID, 2)
	if team.Roles.Team == nil || team.Roles.Team.ID.String() != teamID {
		t.Fatalf("the first message used the wrong team: %+v", team.Roles)
	}
	w.Click(button("Release reviewer", true))
	composer(true)
	w.Await("the role's title did not replace the team's title", func() bool {
		bounds, ok := w.Tester.Find("Release reviewer")
		return ok && bounds.Y < native.HeaderHeight && bounds.X >= native.RailWidth
	})
	assertHistorySize(3, 2)
	chooseAssistantProject(w, project.Name)
	const roleMessage = "Check the draft for omissions."
	w.Click(composer(true))
	w.Tester.Type(roleMessage)
	w.Click(button(support.Label("send"), false))
	role := awaitReply(roleMessage, "role:"+roleID, 3)
	if role.Project == nil || *role.Project != project.ID || role.Roles.Team != nil || len(role.Roles.Profiles) != 1 || role.Roles.Profiles[0].ID.String() != roleID {
		t.Fatalf("the first message did not capture the single-role project scope: %+v", role)
	}
}

// The Shell's workspace details have their own saved width. Read the actual
// dividers and window size. With no details, the board spans to the window edge.
func assistantColumns(w *support.Window) (main, details ui.Rect) {
	var nav, side ui.Rect
	for _, entry := range w.Tester.AccessAll() {
		if b := entry.Bounds; entry.Offscreen || b.W <= 0 || b.H <= b.W {
			continue
		}
		switch entry.Name {
		case support.Label("sidebar_toggle"):
			nav = entry.Bounds
		case support.Label("details"):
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
	if bounds, ok := w.Tester.Find(text); ok && inAssistantColumn(column, bounds) {
		return true
	}
	for _, entry := range w.Tester.AccessAll() {
		if entry.Name == text && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return true
		}
	}
	return false
}

func assistantItemNumber(item workitems.Item) string { return fmt.Sprintf("#T-%d", item.ID) }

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

func assistantSidebar(main ui.Rect) ui.Rect {
	return ui.Rect{X: native.RailWidth, Y: main.Y, W: main.X - native.RailWidth, H: main.H}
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
		found = entry
		return ok && !entry.Disabled
	})
	return found
}

func assistantShowsConversation(w *support.Window, column ui.Rect) bool {
	_, composer := assistantComposer(w, column)
	_, transcript := assistantColumnControl(w, column, ui.RoleLog, "")
	return composer || transcript
}

func assistantBoardVisible(w *support.Window, main ui.Rect) bool {
	_, newShown := assistantColumnControl(w, w.Bounds(), ui.RoleButton, support.Label("chat_new"))
	_, historyShown := assistantColumnControl(w, w.Bounds(), ui.RoleButton, support.Label("chat_connection_history"))
	return w.App.Page == assistant.PageID && !newShown && !historyShown &&
		!assistantShowsConversation(w, main) && assistantColumnText(w, main, "To do") &&
		assistantColumnText(w, main, "In progress") && assistantColumnText(w, main, "Done")
}

func assistantHeader(w *support.Window) ui.Rect {
	return ui.Rect{X: native.RailWidth, W: w.Bounds().W - native.RailWidth, H: native.HeaderHeight}
}

func assistantHeaderButton(w *support.Window, key string) (ui.AccessInfo, bool) {
	main, _ := assistantColumns(w)
	header := ui.Rect{X: main.X, W: main.W, H: native.HeaderHeight}
	return assistantColumnControl(w, header, ui.RoleButton, support.Label(key))
}

func assistantHasActivity(w *support.Window) bool {
	return w.Tester.HasText("Waiting for you") || w.Tester.HasText("Following")
}

func assertAssistantBoardWithoutSelection(w *support.Window) {
	w.T.Helper()
	_, details := assistantColumns(w)
	if assistantShowsConversation(w, details) || assistantHasActivity(w) {
		w.T.Fatal("an unselected board must not show a conversation or Bot activity")
	}
}

func awaitAssistantBotActivity(w *support.Window) {
	w.T.Helper()
	w.App.RevealDetails()
	w.Await("Bot view did not show both activity sections in details", func() bool {
		_, details := assistantColumns(w)
		return assistantColumnText(w, details, "Waiting for you") && assistantColumnText(w, details, "Following")
	})
}

func awaitAssistantDraft(w *support.Window, text string, right bool) {
	w.T.Helper()
	w.Await(fmt.Sprintf("the native draft %q is missing (details=%t)", text, right), func() bool {
		column, details := assistantColumns(w)
		if right {
			column = details
		}
		field, ok := assistantComposer(w, column)
		return ok && field.Value == text
	})
}

func assistantItemAction(w *support.Window, item workitems.Item, label string, right bool) (ui.AccessInfo, bool) {
	main, details := assistantColumns(w)
	column := main
	if right {
		column = details
	}
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleButton && entry.Name == label && entry.Focusable && !entry.Disabled && !entry.Offscreen &&
			(label == item.Title || strings.Contains(entry.Description, item.Title)) && strings.Contains(entry.Description, assistantItemNumber(item)) &&
			inAssistantColumn(column, entry.Bounds) {
			return entry, true
		}
	}
	return ui.AccessInfo{}, false
}

func awaitAssistantItemAction(w *support.Window, item workitems.Item, label string, right bool) ui.AccessInfo {
	w.T.Helper()
	location := "board card"
	if right {
		location = "Following row"
	}
	var action ui.AccessInfo
	var previous ui.Rect
	w.Await("no settled "+label+" on the "+location+" for "+assistantItemNumber(item), func() bool {
		entry, found := assistantItemAction(w, item, label, right)
		stable := entry.Bounds == previous
		action, previous = entry, entry.Bounds
		return found && stable
	})
	return action
}

func awaitAssistantTask(w *support.Window, item workitems.Item, target protocol.SessionID, messages ...string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not open task session %s alongside the board", assistantItemNumber(item), target), func() bool {
		main, details := assistantColumns(w)
		card, found := assistantItemAction(w, item, item.Title, false)
		// The shared native transcript exposes a log; a delegated conversation
		// intentionally has no composer, and a board preview is not a log.
		transcript, mounted := assistantColumnControl(w, details, ui.RoleLog, "")
		_, observed := w.Controller.Conversation(target)
		// MyGo exports AccessSelected on ordinary buttons as Checked.
		if !mounted || !observed || !found || !card.Checked || !assistantBoardVisible(w, main) || assistantHasActivity(w) {
			return false
		}
		for _, message := range messages {
			if !assistantColumnText(w, transcript.Bounds, message) {
				return false
			}
		}
		return true
	})
}

func awaitAssistantBotConversation(w *support.Window, item workitems.Item, message string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("Bot did not show the linked session %s for %s", item.Session, assistantItemNumber(item)), func() bool {
		main, details := assistantColumns(w)
		field, mounted := assistantComposer(w, main)
		// Only the conversation linked by item.Session renders this reference.
		_, linked := assistantColumnControl(w, main, ui.RoleButton, assistantItemNumber(item))
		// These cases open Details. Its divider appears only once the opening
		// motion stops shifting the composer, which callers next click.
		return w.App.Page == assistant.PageID && details.W > 0 && mounted && !field.Disabled && !field.ReadOnly &&
			!assistantShowsConversation(w, details) && linked &&
			(message == "" || assistantColumnText(w, main, message))
	})
}

func chooseAssistantProject(w *support.Window, label string) {
	w.T.Helper()
	var filter, option ui.AccessInfo
	w.Await("assistant project selector was unavailable", func() bool {
		entry, ok := assistantProjectPicker(w)
		filter = entry
		return ok && !entry.Disabled
	})
	w.Click(filter)
	// The Kit popup is animated; use its settled bounds for the pointer click.
	w.Tester.Advance(200 * time.Millisecond)
	w.Await("no assistant project option "+label, func() bool {
		for _, entry := range w.Tester.AccessAll() {
			if entry.Name == label && (entry.Role == ui.RoleMenuItem || entry.Role == ui.RoleMenuItemCheckBox) &&
				!entry.Disabled && !entry.Offscreen && entry.Bounds.W > 0 && entry.Bounds.H > 0 {
				option = entry
				return true
			}
		}
		return false
	})
	// A card can show the same text as a project option. Click the actual menu item.
	w.Click(option)
	w.Await("assistant project was not selected: "+label, func() bool {
		return assistantProjectShown(w, label)
	})
}

func assistantProjectPicker(w *support.Window) (ui.AccessInfo, bool) {
	var picker ui.AccessInfo
	var found bool
	window := w.Bounds()
	window.X, window.W = native.RailWidth, window.W-native.RailWidth
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleMenuButton && entry.Name == "Project" && !entry.Offscreen && inAssistantColumn(window, entry.Bounds) {
			if found {
				return ui.AccessInfo{}, false // The title and footer must not both expose the picker.
			}
			picker, found = entry, true
		}
	}
	return picker, found
}

func assistantProjectShown(w *support.Window, label string) bool {
	picker, ok := assistantProjectPicker(w)
	return ok && !picker.Expanded && (picker.Value == label || assistantColumnText(w, picker.Bounds, label))
}

func assistantBotProjectAtBottom(w *support.Window) bool {
	main, _ := assistantColumns(w)
	picker, shown := assistantProjectPicker(w)
	field, composing := assistantComposer(w, main)
	return shown && composing && inAssistantColumn(main, picker.Bounds) && picker.Bounds.Y >= field.Bounds.Y+field.Bounds.H
}

func TestAssistantBoardDefaultsToAllProjectsAndFiltersCards(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	store, node := workitems.NewStore(n.Profile), n.Owner.ID()
	first := w.CreateProject("Atlas project", t.TempDir())
	second := w.CreateProject("Beacon project", t.TempDir())
	empty := w.CreateProject("Cedar project", t.TempDir())
	// Legacy bindings give each project a distinct, already-existing Bot session.
	atlasSession := w.OpenProjectSession(first.ID)
	beaconSession := w.OpenProjectSession(second.ID)
	const atlasHistory, beaconHistory = "Atlas review history", "Beacon review history"
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{Session: atlasSession.ID, ExpectedRevision: atlasSession.Revision, Title: atlasHistory}})
	w.Do(protocol.Command{Kind: "rename_session", Data: protocol.CommandRenameSessionPayload{Session: beaconSession.ID, ExpectedRevision: beaconSession.Revision, Title: beaconHistory}})
	for _, legacy := range []struct {
		project protocol.ProjectID
		session protocol.SessionID
	}{{first.ID, atlasSession.ID}, {second.ID, beaconSession.ID}} {
		scope := workitems.Scope{Node: node, Project: legacy.project, Target: "sailry"}
		if err := store.SaveBinding(workitems.Binding{Scope: scope}, workitems.Binding{Scope: scope, Session: legacy.session, Ready: true}); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(draft workitems.Draft, status workitems.Status) workitems.Item {
		t.Helper()
		item, err := store.Create(draft)
		if err == nil && status != workitems.Todo {
			item, err = store.Move(item.ID, item.Revision, status)
		}
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	atlas := seed(workitems.Draft{Title: "Review build", Node: node, Project: first.ID, Session: atlasSession.ID}, workitems.Todo)
	beacon := seed(workitems.Draft{Title: "Polish docs", Node: node, Project: second.ID, Session: beaconSession.ID}, workitems.InProgress)
	unassigned := seed(workitems.Draft{Title: "Close old issue", Node: node}, workitems.Done)
	foreign := seed(workitems.Draft{Title: "Other Node item", Node: protocol.NodeID{1}}, workitems.Todo)

	button := func(name string) ui.AccessInfo { return awaitAssistantButton(w, name, false) }
	sidebarButton := func(name string) ui.AccessInfo { return awaitAssistantButton(w, name, true) }
	chooseProject := func(label string) {
		t.Helper()
		chooseAssistantProject(w, label)
	}
	awaitBoard := func(filter string, showAtlas, showBeacon, showUnassigned bool) {
		t.Helper()
		w.Await("board did not show the expected cards under "+filter, func() bool {
			main, _ := assistantColumns(w)
			header := assistantHeader(w)
			picker, shown := assistantProjectPicker(w)
			showsCard := func(title string) bool { return assistantColumnText(w, main, title) }
			return assistantBoardVisible(w, main) && shown && inAssistantColumn(header, picker.Bounds) &&
				assistantColumnText(w, header, "Board") && assistantProjectShown(w, filter) &&
				showsCard(atlas.Title) == showAtlas && showsCard(beacon.Title) == showBeacon &&
				showsCard(unassigned.Title) == showUnassigned && !showsCard(foreign.Title)
		})
	}
	w.App.Navigate(assistant.PageID)
	w.App.RevealDetails()
	awaitBoard("All projects", true, true, true)
	assertAssistantBoardWithoutSelection(w)
	w.Click(button("In progress"))
	atlas.Status, atlas.Revision = workitems.InProgress, atlas.Revision+1
	w.Await("moving a card in the all-projects view did not preserve its project", func() bool {
		items, err := store.List()
		if err != nil || len(items) != 4 || items[0].UpdatedAt < atlas.UpdatedAt {
			return false
		}
		expected := atlas
		expected.UpdatedAt = items[0].UpdatedAt
		if items[0] != expected || items[1] != beacon || items[2] != unassigned || items[3] != foreign {
			return false
		}
		atlas = items[0]
		return true
	})

	chooseProject("No project")
	awaitBoard("No project", false, false, true)
	chooseProject("All projects")
	awaitBoard("All projects", true, true, true)
	chooseProject(empty.Name)
	awaitBoard(empty.Name, false, false, false)
	w.Click(button("Show all projects"))
	awaitBoard("All projects", true, true, true)
	chooseProject(second.Name)
	awaitBoard(second.Name, false, true, false)
	w.Click(sidebarButton(assistantBotName))
	w.Await("board filter changed the conversation project", func() bool {
		main, _ := assistantColumns(w)
		return assistantBotProjectAtBottom(w) && assistantProjectShown(w, "No project") &&
			assistantColumnText(w, main, support.Label("welcome_title"))
	})
	chooseProject(second.Name)
	awaitAssistantBotConversation(w, beacon, "")
	const beaconMessage = "Beacon review context."
	main, _ := assistantColumns(w)
	field, _ := assistantComposer(w, main)
	w.Click(field)
	w.Tester.Type(beaconMessage)
	w.Click(button(support.Label("send")))
	w.Await("the original Beacon session did not finish its turn", func() bool {
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == beacon.Session && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				return true
			}
		}
		return false
	})
	awaitAssistantBotConversation(w, beacon, beaconMessage)
	chooseProject(first.Name)
	awaitAssistantBotConversation(w, atlas, "")
	main, _ = assistantColumns(w)
	field, _ = assistantComposer(w, main)
	const atlasDraft = "Preserve my Atlas draft."
	w.Click(field)
	w.Tester.Type(atlasDraft)
	awaitAssistantDraft(w, atlasDraft, false)

	w.Click(sidebarButton("Board"))
	awaitBoard(second.Name, false, true, false)
	assertAssistantBoardWithoutSelection(w)
	w.Click(awaitAssistantItemAction(w, beacon, beacon.Title, false))
	awaitAssistantTask(w, beacon, beacon.Session, beaconMessage)
	awaitBoard(second.Name, false, true, false)
	_, details := assistantColumns(w)
	taskField, ok := assistantComposer(w, details)
	if !ok {
		t.Fatal("the linked Beacon conversation has no composer in details")
	}
	const beaconDraft = "Keep the Beacon task draft."
	w.Click(taskField)
	w.Tester.Type(beaconDraft)
	awaitAssistantDraft(w, beaconDraft, true)
	w.Click(sidebarButton(assistantBotName))
	awaitAssistantBotConversation(w, atlas, "")
	awaitAssistantDraft(w, atlasDraft, false)
	if !assistantProjectShown(w, first.Name) {
		t.Fatal("opening a Beacon task changed the selected Bot project")
	}
	var newConversation, history ui.AccessInfo
	w.Await("the Bot title did not show both native session controls", func() bool {
		var newShown, historyShown bool
		newConversation, newShown = assistantHeaderButton(w, "chat_new")
		history, historyShown = assistantHeaderButton(w, "chat_connection_history")
		return newShown && historyShown && !newConversation.Disabled && !history.Disabled && assistantBotProjectAtBottom(w) &&
			assistantColumnText(w, assistantHeader(w), assistantBotName)
	})
	sidebarSelection := w.App.Sidebar.Selected
	w.Click(newConversation)
	w.Await("New conversation did not open an empty local draft in the same Bot/project", func() bool {
		main, _ := assistantColumns(w)
		field, composing := assistantComposer(w, main)
		newConversation, shown := assistantHeaderButton(w, "chat_new")
		row, rowShown := assistantColumnControl(w, assistantSidebar(main), ui.RoleButton, assistantBotName)
		var historyShown bool
		history, historyShown = assistantHeaderButton(w, "chat_connection_history")
		return composing && field.Value == "" && shown && newConversation.Disabled && historyShown && !history.Disabled &&
			rowShown && row.Checked && w.App.Sidebar.Selected == sidebarSelection &&
			assistantProjectShown(w, first.Name) && assistantColumnText(w, main, support.Label("welcome_title"))
	})
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
		t.Fatal("opening an empty native draft changed Node history")
	}
	// Native history must use the active Bot/project, not the last task preview.
	w.Click(history)
	var historyBounds ui.Rect
	var restore ui.AccessInfo
	w.Await("the Bot's session history did not list Atlas", func() bool {
		dialog, shown := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, "")
		historyBounds = dialog.Bounds
		entry, ok := assistantColumnControl(w, historyBounds, ui.RoleButton, atlasHistory)
		settled := entry.Bounds == restore.Bounds
		restore = entry
		_, search := assistantColumnControl(w, historyBounds, ui.RoleTextField, support.Label("connection_search"))
		return shown && search && ok && settled && !entry.Disabled
	})
	if _, found := assistantColumnControl(w, historyBounds, ui.RoleButton, beaconHistory); found {
		t.Fatal("the Atlas Bot history leaked a session from Beacon")
	}
	w.Click(restore)
	awaitAssistantBotConversation(w, atlas, "")
	awaitAssistantDraft(w, atlasDraft, false)
	if !assistantProjectShown(w, first.Name) || w.App.Sidebar.Selected != sidebarSelection {
		t.Fatal("restoring the Atlas draft changed the current project or sidebar selection")
	}

	w.Click(sidebarButton("Board"))
	chooseProject(first.Name)
	awaitBoard(first.Name, true, false, false)
	w.Click(sidebarButton(assistantBotName))
	awaitAssistantBotConversation(w, atlas, "")
	awaitAssistantBotActivity(w)
	// The board hides Beacon under the Atlas filter. Bot activity still lists
	// and can open that conversation independently of the board filter.
	w.Click(awaitAssistantItemAction(w, beacon, "Open conversation", true))
	awaitAssistantBotConversation(w, beacon, beaconMessage)
	awaitAssistantDraft(w, beaconDraft, false)
	w.Click(button(assistantItemNumber(beacon)))
	awaitBoard("All projects", true, true, true)
	awaitAssistantTask(w, beacon, beacon.Session, beaconMessage)
	awaitAssistantDraft(w, beaconDraft, true)
	if _, ok := w.Tester.AccessByRole(ui.RoleTextField, "New work item"); ok {
		t.Fatal("the board still offers manual task creation")
	}
	if _, ok := w.Tester.AccessByRole(ui.RoleButton, "Add"); ok {
		t.Fatal("the board still offers an Add button")
	}
	if items, err := store.List(); err != nil || len(items) != 4 || items[0] != atlas || items[1] != beacon || items[2] != unassigned || items[3] != foreign {
		t.Fatalf("reading and filtering changed existing cards: %+v, %v", items, err)
	}
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
		t.Fatalf("board navigation changed Node history: %d sessions, %d active turns, %d model calls", len(state.Sessions), len(state.Turns), len(script.Requests()))
	}
}
