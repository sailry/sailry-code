package codedesktop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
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
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/node"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

const (
	assistantGroupChatName = "Sailry Group Chat"
	assistantLegacyBotName = "Sailry Bot"
)

var assistantBoardStages = [...]string{"To do", "In progress", "In review", "Done"}

var assistantTaskSourceAction = assistantTaskLabel("source")

func assistantTaskSessionAction(item workitems.Item) string {
	if item.Assignment != (protocol.SessionID{}) {
		return assistantTaskLabel("execution")
	}
	return assistantTaskLabel("linked")
}

func TestAssistantWorkspaceKeepsNavigationAndMountsNativeConversation(t *testing.T) {
	script := nodetest.NewScript(nodetest.Step{}, nodetest.Step{}, nodetest.Step{})
	profile := filepath.Join(t.TempDir(), "profile")
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	store := workitems.NewStore(n.Profile)
	const title = "Review release notes"
	// A manual card can have a primary owner without a linked conversation.
	item, err := store.Create(workitems.Draft{Node: owner.ID(), Title: title, Owner: "self"})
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
	_ = button(assistantGroupChatName, true)
	if w.App.Page != assistant.PageID {
		t.Fatalf("board escaped the assistant workspace: %q", w.App.Page)
	}
	w.Click(button(assistantGroupChatName, true))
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
	bot := awaitReply(firstMessage, "sailry", view.GroupChatAssociationKind, 1)
	if bot.Project != nil {
		t.Fatalf("sending directly in group chat used project %s", *bot.Project)
	}
	assistantSession := bot.ID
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
		dragAssistantCard(w, item, label, assistantDragRelease)
		awaitItem(status, assistantSession)
		awaitAssistantCardInLane(w, item, label)
		assertHistorySize(2, 1)
		// A committed move can precede the board's reload. Target the card's
		// action in its destination lane, not the still-rendered source lane.
		var action ui.AccessInfo
		w.Await("the moved card's task conversation action did not appear in "+label, func() bool {
			lane, shown := w.Tester.AccessByRole(ui.RoleGroup, label)
			entry, found := assistantItemAction(w, item, assistantTaskLabel("open_conversation"), false)
			action = entry
			return shown && !lane.Offscreen && found && inAssistantColumn(lane.Bounds, entry.Bounds)
		})
		return action
	}
	move("In progress", workitems.InProgress)
	move("In review", workitems.InReview)
	// The explicit shortcut still opens the conversation. A title or a
	// conversation's task reference opens only the task details.
	w.Click(move("Done", workitems.Done))
	awaitAssistantTask(w, item, assistantSession, firstMessage)
	awaitAssistantDraft(w, legacyDraft, true)
	closeAssistantTaskConversation(w, item)
	dismissAssistantTask(w, item)
	assertHistorySize(2, 1)
	w.Click(button(assistantGroupChatName, true))
	awaitAssistantLinkedConversation(w, item, firstMessage)
	awaitAssistantDraft(w, legacyDraft, false)
	awaitAssistantBotActivity(w)
	w.Click(button(assistantItemNumber(item), false))
	openAssistantTaskConversation(w, item)
	awaitAssistantTask(w, item, assistantSession, firstMessage)
	dismissAssistantTask(w, item)
	w.Click(button(assistantGroupChatName, true))
	for range 3 {
		w.App.Navigate(native.ConversationPage)
		w.Tester.Frame()
		w.App.Navigate(assistant.PageID)
		awaitAssistantLinkedConversation(w, item, firstMessage)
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
	team := awaitReply(teamMessage, "team:"+teamID, "assistant", 2)
	if team.Project != nil || team.Roles.Team == nil || team.Roles.Team.ID.String() != teamID {
		t.Fatalf("the first message used the wrong team or project: %+v", team)
	}
	w.Click(composer(false))
	chooseAssistantMention(w, "@Assistant", project.Name)
	awaitAssistantDraft(w, "@"+project.Name+" ", false)
	assertHistorySize(3, 2)
	w.Click(button("Release reviewer", true))
	const roleMessage = "Check the draft for omissions."
	w.Click(composer(true))
	w.Tester.Type(roleMessage)
	awaitAssistantDraft(w, roleMessage, false)
	w.Await("the role's title did not replace the team's title", func() bool {
		bounds, ok := w.Tester.Find("Release reviewer")
		return ok && bounds.Y < native.HeaderHeight && bounds.X >= native.RailWidth
	})
	assertHistorySize(3, 2)
	w.Click(button(support.Label("send"), false))
	role := awaitReply(roleMessage, "role:"+roleID, "assistant", 3)
	if role.Project != nil || role.Roles.Team != nil || len(role.Roles.Profiles) != 1 || role.Roles.Profiles[0].ID.String() != roleID {
		t.Fatalf("the first message did not capture the projectless single role: %+v", role)
	}
	w.Click(composer(false))
	ordinarySelection, ordinaryFocus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	chooseAssistantMention(w, "@Assistant", project.Name)
	awaitAssistantDraft(w, "@"+project.Name+" ", false)
	chooseAssistantMention(w, "@Release", "Release reviewer")
	const roleMention = "@Release reviewer "
	combined := "@" + project.Name + " " + roleMention
	awaitAssistantDraft(w, combined, false)
	w.Await("selecting project and role references replaced the role transcript", func() bool {
		main, _ := assistantColumns(w)
		transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
		return mounted && assistantColumnText(w, transcript.Bounds, roleMessage) && !assistantWorkspaceProjectControl(w, project.Name)
	})
	if w.App.Page != assistant.PageID || w.App.Sidebar.Selected != ordinarySelection || w.App.FocusedConversation() != ordinaryFocus {
		t.Fatal("project and role references changed the original conversation selection")
	}
	assertHistorySize(4, 3)
	w.Click(button("Release team", true))
	composer(false)
	awaitAssistantDraft(w, "@"+project.Name+" ", false)
	w.Click(button("Release reviewer", true))
	composer(false)
	awaitAssistantDraft(w, combined, false)
	captured := w.App.DraftComposer(role.ID.String())
	if captured == nil || captured.Project != "" || len(captured.References) != 2 ||
		captured.References[0].ID != project.ID.String() || captured.References[1].ID != roleID ||
		captured.References[0].Kind == captured.References[1].Kind {
		t.Fatal("the role draft did not retain distinct project and role chips in the same unscoped conversation")
	}
	assertHistorySize(4, 3)
}

func TestAssistantGroupChatKeepsWelcomeAndShortHistoryNearInput(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 910)
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, assistantGroupChatName, true))
	welcome := support.Label("welcome_title")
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
	w.Click(awaitGap(welcome, false, 48))
	const message = "A short chat message."
	w.Tester.Type(message)
	awaitAssistantDraft(w, message, false)
	w.Click(awaitAssistantButton(w, support.Label("send"), false))
	awaitGap("Done", true, 96)
	if len(script.Requests()) != 1 {
		t.Fatal("the layout check did not make exactly one scripted turn")
	}
}

// The Shell's workspace details have their own saved width. Read the actual
// dividers and window size. With no details, the board spans to the window edge.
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
	if bounds, ok := w.Tester.Find(text); ok && inAssistantColumn(column, bounds) {
		return bounds, true
	}
	for _, entry := range w.Tester.AccessAll() {
		if entry.Name == text && !entry.Offscreen && inAssistantColumn(column, entry.Bounds) {
			return entry.Bounds, true
		}
	}
	return ui.Rect{}, false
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

func assistantComposerGap(w *support.Window, column, editor ui.Rect, text string) (float32, bool) {
	anchor, shown := assistantTextBounds(w, column, text)
	return editor.Y - (anchor.Y + anchor.H), shown && editor.X < anchor.X+anchor.W && anchor.X < editor.X+editor.W
}

func awaitAssistantWorkspaceComposer(w *support.Window, welcome bool, projects ...string) ui.AccessInfo {
	w.T.Helper()
	var field ui.AccessInfo
	w.Await(fmt.Sprintf("workspace composer did not show its content without project controls (welcome=%t)", welcome), func() bool {
		main, _ := assistantColumns(w)
		entry, ok := assistantComposer(w, main)
		field = entry
		if !ok || entry.Disabled || entry.ReadOnly || assistantWorkspaceProjectControl(w, projects...) {
			return false
		}
		title := support.Label("welcome_title")
		if welcome {
			return assistantColumnText(w, main, title)
		}
		_, history := assistantColumnControl(w, main, ui.RoleLog, "")
		return history && !assistantColumnText(w, main, title)
	})
	return field
}

func assistantMentionList(w *support.Window, main ui.Rect) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, main, ui.RoleList, support.Label("reference_title"))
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
	_, lanes := assistantBoardLaneBounds(w, assistantBoardStages)
	return w.App.Page == assistant.PageID && !newShown && !historyShown &&
		!assistantShowsConversation(w, main) && lanes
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
	return w.Tester.HasText("Waiting for you") || w.Tester.HasText("Results") || w.Tester.HasText("Follow-up")
}

func assertAssistantBoardWithoutSelection(w *support.Window) {
	w.T.Helper()
	main, details := assistantColumns(w)
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleButton && entry.Checked && strings.HasPrefix(entry.Description, "#T-") &&
			!entry.Offscreen && inAssistantColumn(main, entry.Bounds) {
			w.T.Fatalf("unexpected selected board card: %s", entry.Description)
		}
	}
	if assistantShowsConversation(w, details) || assistantHasActivity(w) {
		w.T.Fatal("an unselected board must not show a conversation or Bot activity")
	}
}

func awaitAssistantBotActivity(w *support.Window) {
	w.T.Helper()
	w.App.RevealDetails()
	w.Await("Bot view did not show waiting, running and results in details", func() bool {
		_, details := assistantColumns(w)
		return assistantColumnText(w, details, "Waiting for you") && assistantColumnText(w, details, "In progress") &&
			assistantColumnText(w, details, "Results")
	})
}

func awaitAssistantDraft(w *support.Window, text string, right bool) {
	w.T.Helper()
	w.Await(fmt.Sprintf("the native draft %q is missing (details=%t)", text, right), func() bool {
		column, _ := assistantColumns(w)
		if right {
			column = assistantTaskModal(w)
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

// assistantCardGrip returns the card's item number, which is part of the card
// surface rather than its title or conversation buttons, and the lane holding it.
func assistantCardGrip(w *support.Window, item workitems.Item) (grip, lane ui.Rect, stage string, ok bool) {
	main, _ := assistantColumns(w)
	bounds, found := w.Tester.Find(assistantItemNumber(item))
	if !found || !inAssistantColumn(main, bounds) {
		return ui.Rect{}, ui.Rect{}, "", false
	}
	for _, label := range assistantBoardStages {
		entry, shown := w.Tester.AccessByRole(ui.RoleGroup, label)
		if shown && !entry.Offscreen && inAssistantColumn(entry.Bounds, bounds) {
			return bounds, entry.Bounds, label, true
		}
	}
	return ui.Rect{}, ui.Rect{}, "", false
}

func assistantMovableCard(w *support.Window, item workitems.Item) (ui.AccessInfo, bool) {
	card, shown := assistantItemAction(w, item, item.Title, false)
	hint := assistantTaskCatalog.In("en", "assistant_move_hint")
	return card, shown && strings.Contains(card.Description, hint)
}

// How a pointer drag of a board card ends.
type assistantDragEnd int

const (
	assistantDragRelease assistantDragEnd = iota // pointer up over the destination
	assistantDragEscape                          // Escape, then pointer up over the destination
	assistantDragCancel                          // the system takes the press (pointercancel)
)

// dragAssistantCard presses the card surface, moves in steps well past the
// drag threshold to the stage lane and ends the gesture. Dragging within the
// card's own lane drops below the card, not back on its starting point.
func dragAssistantCard(w *support.Window, item workitems.Item, stage string, end assistantDragEnd) {
	w.T.Helper()
	var x0, y0, x1, y1 float32
	var previous [4]float32
	w.Await(fmt.Sprintf("no draggable card %s or visible lane %q", assistantItemNumber(item), stage), func() bool {
		_, movable := assistantMovableCard(w, item)
		grip, source, from, ok := assistantCardGrip(w, item)
		lane, shown := w.Tester.AccessByRole(ui.RoleGroup, stage)
		// The board can render cached cards while its reload disables moves.
		if !movable || !ok || !shown || lane.Offscreen {
			previous = [4]float32{}
			return false
		}
		x0, y0 = grip.X+grip.W/2, grip.Y+grip.H/2
		x1, y1 = lane.Bounds.X+lane.Bounds.W/2, lane.Bounds.Y+lane.Bounds.H/2
		if stage == from {
			x1, y1 = source.X+source.W/2, source.Y+source.H-8
		}
		points := [4]float32{x0, y0, x1, y1}
		stable := points == previous
		previous = points
		// A stacked narrow board scrolls; the drop point must be on screen.
		main, _ := assistantColumns(w)
		return stable && inAssistantColumn(main, ui.Rect{X: x1 - 1, Y: y1 - 1, W: 2, H: 2})
	})
	if d := max(x1-x0, x0-x1, y1-y0, y0-y1); d < 16 {
		w.T.Fatalf("drag of %s to %q moves only %.0f DIPs", assistantItemNumber(item), stage, d)
	}
	w.Tester.Move(x0, y0)
	w.Tester.Frame()
	w.Tester.Press(x0, y0)
	const steps = 8
	for k := 1; k <= steps; k++ {
		f := float32(k) / steps
		w.Tester.Move(x0+(x1-x0)*f, y0+(y1-y0)*f)
		w.Tester.Advance(17 * time.Millisecond)
		w.Tester.Frame()
	}
	switch end {
	case assistantDragEscape:
		w.Tester.Key(0, ui.KeyEscape)
		w.Tester.Frame()
		w.Tester.Release(x1, y1)
	case assistantDragCancel:
		w.Tester.CancelPress()
	default:
		w.Tester.Release(x1, y1)
	}
	w.Tester.Frame()
}

// awaitAssistantCardInLane waits for the card in the lane, still unselected:
// a drag is not a click, so it neither opens the task nor its conversation.
func awaitAssistantCardInLane(w *support.Window, item workitems.Item, stage string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not settle unselected in %q", assistantItemNumber(item), stage), func() bool {
		main, details := assistantColumns(w)
		_, _, lane, found := assistantCardGrip(w, item)
		title, shown := assistantItemAction(w, item, item.Title, false)
		return found && lane == stage && shown && !title.Checked && assistantBoardVisible(w, main) &&
			!assistantShowsConversation(w, details) && assistantTaskModal(w).W == 0
	})
}

// settleAssistantBoard draws frames long enough for a late move to commit.
func settleAssistantBoard(w *support.Window) {
	for range 20 {
		w.Tester.Advance(17 * time.Millisecond)
		w.Tester.Frame()
	}
}

func awaitAssistantItemAction(w *support.Window, item workitems.Item, label string, right bool) ui.AccessInfo {
	w.T.Helper()
	location := "board card"
	if right {
		location = "activity row"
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

// The task dialog is independent of the Shell's details column (which still
// hosts Bot activity). Never use the board's title as proof the dialog opened.
func assistantTaskModal(w *support.Window) ui.Rect {
	dialog, _ := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, "")
	return dialog.Bounds
}

func dismissAssistantTask(w *support.Window, item workitems.Item) {
	w.T.Helper()
	if assistantTaskModal(w).W == 0 {
		w.T.Fatal("no task dialog to dismiss")
	}
	w.Tester.Key(0, ui.KeyEscape)
	w.Await("closing task details did not return focus to the original card", func() bool {
		card, shown := assistantItemAction(w, item, item.Title, false)
		return assistantTaskModal(w).W == 0 && shown && card.Focused && !card.Checked
	})
}

func awaitAssistantTaskDetails(w *support.Window, item workitems.Item) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not open task details without a conversation", assistantItemNumber(item)), func() bool {
		dialog, shown := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, assistantItemNumber(item)+" "+item.Title)
		pane := dialog.Bounds
		return w.App.Page == assistant.PageID && shown && assistantColumnText(w, pane, item.Title) &&
			!assistantShowsConversation(w, pane) && !assistantColumnText(w, pane, assistantTaskLabel("none"))
	})
}

func awaitAssistantUnlinkedTaskDetails(w *support.Window, item workitems.Item) {
	w.T.Helper()
	awaitAssistantTaskDetails(w, item)
	w.Await("an unlinked task showed a conversation action or an empty conversation section", func() bool {
		pane := assistantTaskModal(w)
		for _, key := range []string{"execution", "source", "linked"} {
			if _, mounted := assistantColumnControl(w, pane, ui.RoleButton, assistantTaskLabel(key)); mounted {
				return false
			}
		}
		_, editing := w.Tester.AccessByRole(ui.RoleGroup, assistantTaskLabel("edit"))
		_, titleField := w.Tester.AccessByRole(ui.RoleTextField, assistantTaskLabel("title"))
		return !editing && !titleField && !assistantShowsConversation(w, pane) &&
			!assistantColumnText(w, pane, assistantTaskCatalog.In("en", "assistant_unlinked"))
	})
}

func awaitAssistantDetailsButton(w *support.Window, label string) ui.AccessInfo {
	w.T.Helper()
	return awaitAssistantTaskControl(w, func() ui.Rect {
		return assistantTaskModal(w)
	}, ui.RoleButton, label)
}

func openAssistantTaskConversation(w *support.Window, item workitems.Item) {
	w.T.Helper()
	awaitAssistantTaskDetails(w, item)
	toggle := awaitAssistantDetailsButton(w, assistantTaskSessionAction(item))
	if toggle.Expanded {
		w.T.Fatalf("task conversation for %s was already expanded", assistantItemNumber(item))
	}
	w.Click(toggle)
}

// The pane has both an open action in each fact row and a tab with the same
// name. The tabs share the dedicated conversation bar with Fold.
func assistantTaskConversationTabs(w *support.Window) ui.Rect {
	details := assistantTaskModal(w)
	fold, ok := assistantColumnControl(w, details, ui.RoleButton, assistantTaskLabel("fold"))
	if !ok {
		return ui.Rect{}
	}
	return ui.Rect{X: details.X, Y: fold.Bounds.Y, W: details.W, H: fold.Bounds.H}
}

func closeAssistantTaskConversation(w *support.Window, item workitems.Item) {
	w.T.Helper()
	w.Click(awaitAssistantDetailsButton(w, assistantTaskLabel("fold")))
	awaitAssistantTaskDetails(w, item)
	w.Await("folding did not collapse the task's conversation controls", func() bool {
		details := assistantTaskModal(w)
		for _, entry := range w.Tester.AccessAll() {
			if entry.Role == ui.RoleButton && inAssistantColumn(details, entry.Bounds) &&
				(entry.Name == assistantTaskLabel("fold") || entry.Expanded &&
					(entry.Name == assistantTaskSessionAction(item) || entry.Name == assistantTaskSourceAction)) {
				return false
			}
		}
		return true
	})
}

func awaitAssistantTask(w *support.Window, item workitems.Item, target protocol.SessionID, messages ...string) {
	w.T.Helper()
	awaitAssistantTaskTranscript(w, item, target, assistantTaskSessionAction(item), messages...)
}

func awaitAssistantTaskTranscript(w *support.Window, item workitems.Item, target protocol.SessionID, label string, messages ...string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not open %s (%s) alongside the board", assistantItemNumber(item), label, target), func() bool {
		details := assistantTaskModal(w)
		_, observed := w.Controller.Conversation(target)
		if !observed || details.W == 0 || w.App.Page != assistant.PageID {
			return false
		}
		if assistantTaskConversationTabs(w).W == 0 {
			return false
		}
		transcript, mounted := assistantColumnControl(w, details, ui.RoleLog, "")
		if len(messages) == 0 {
			// The pinned native view shows a composer and an empty-state notice
			// instead of a transcript log until the first turn exists.
			field, composing := assistantComposer(w, details)
			return !mounted && composing && !field.Disabled && !field.ReadOnly && assistantColumnText(w, details, support.Label("chat_sidebar_empty"))
		}
		// A delegated conversation intentionally has no composer, and a board
		// preview is not a transcript log.
		if !mounted {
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

func awaitAssistantLinkedConversation(w *support.Window, item workitems.Item, message string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("the workspace did not show the linked session %s for %s", item.Session, assistantItemNumber(item)), func() bool {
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

func chooseAssistantBoardProject(w *support.Window, label string) {
	w.T.Helper()
	var filter ui.AccessInfo
	w.Await("assistant board filter was unavailable", func() bool {
		entry, ok := assistantBoardProjectPicker(w)
		filter = entry
		return ok && !entry.Disabled
	})
	clickAssistantProjectOption(w, filter, label)
	w.Await("assistant board was not filtered by "+label, func() bool {
		return assistantBoardProjectShown(w, label)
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

func assistantBoardProjectPicker(w *support.Window) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, assistantHeader(w), ui.RoleMenuButton, "Project")
}

func assistantBoardProjectShown(w *support.Window, label string) bool {
	picker, ok := assistantBoardProjectPicker(w)
	return ok && !picker.Expanded && (picker.Value == label || assistantColumnText(w, picker.Bounds, label))
}

func assistantWorkspaceProjectControl(w *support.Window, projects ...string) bool {
	labels := []string{"Project", support.Label("composer_workspace_no_project"), support.Label("composer_no_project")}
	return assistantHasProjectControl(w, append(labels, projects...)...)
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

func assistantHasProjectControl(w *support.Window, labels ...string) bool {
	for _, entry := range w.Tester.AccessAll() {
		if !entry.Offscreen && entry.Bounds.X >= native.RailWidth && entry.Bounds.W > 0 && entry.Bounds.H > 0 &&
			(entry.Role == ui.RoleMenuButton || entry.Role == ui.RoleButton) && slices.Contains(labels, entry.Name) {
			return true
		}
	}
	return false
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
	beacon := seed(workitems.Draft{Title: "Polish docs", Node: node, Project: second.ID, Session: beaconSession.ID, Owner: "self"}, workitems.InProgress)
	unassigned := seed(workitems.Draft{Title: "Close old issue", Node: node}, workitems.Done)
	foreign := seed(workitems.Draft{Title: "Other Node item", Node: protocol.NodeID{1}}, workitems.Todo)

	button := func(name string) ui.AccessInfo { return awaitAssistantButton(w, name, false) }
	sidebarButton := func(name string) ui.AccessInfo { return awaitAssistantButton(w, name, true) }
	chooseProject := func(label string) {
		t.Helper()
		chooseAssistantBoardProject(w, label)
	}
	awaitBoard := func(filter string, showAtlas, showBeacon, showUnassigned bool) {
		t.Helper()
		w.Await("board did not show the expected cards under "+filter, func() bool {
			main, _ := assistantColumns(w)
			header := assistantHeader(w)
			picker, shown := assistantBoardProjectPicker(w)
			showsCard := func(title string) bool { return assistantColumnText(w, main, title) }
			return assistantBoardVisible(w, main) && shown && inAssistantColumn(header, picker.Bounds) &&
				assistantColumnText(w, header, "Board") && assistantBoardProjectShown(w, filter) &&
				showsCard(atlas.Title) == showAtlas && showsCard(beacon.Title) == showBeacon &&
				showsCard(unassigned.Title) == showUnassigned && !showsCard(foreign.Title)
		})
	}
	w.App.Navigate(assistant.PageID)
	w.App.RevealDetails()
	awaitBoard("All projects", true, true, true)
	assertAssistantBoardWithoutSelection(w)
	unchanged := func(reason string) {
		t.Helper()
		settleAssistantBoard(w)
		items, err := store.List()
		if err != nil || len(items) != 4 || items[0] != atlas || items[1] != beacon || items[2] != unassigned || items[3] != foreign {
			t.Fatalf("%s changed the cards: %+v, %v", reason, items, err)
		}
		if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 0 {
			t.Fatalf("%s ran work: %d sessions, %d active turns, %d model calls", reason, len(state.Sessions), len(state.Turns), len(script.Requests()))
		}
		awaitAssistantCardInLane(w, atlas, "To do")
		awaitBoard("All projects", true, true, true)
	}
	dragAssistantCard(w, atlas, "To do", assistantDragRelease)
	unchanged("dropping a card in its own lane")
	dragAssistantCard(w, atlas, "In review", assistantDragEscape)
	unchanged("a drag given up with Escape")
	dragAssistantCard(w, atlas, "In review", assistantDragCancel)
	unchanged("a canceled press")
	// In review is empty in every project; the drop lands on its empty state.
	dragAssistantCard(w, atlas, "In review", assistantDragRelease)
	atlas.Status, atlas.Revision = workitems.InReview, atlas.Revision+1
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
	awaitAssistantCardInLane(w, atlas, "In review")
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 0 {
		t.Fatalf("dropping a card ran work: %d sessions, %d active turns, %d model calls", len(state.Sessions), len(state.Turns), len(script.Requests()))
	}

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
	noBotPicker := func() bool {
		return !assistantWorkspaceProjectControl(w, first.Name, second.Name, empty.Name)
	}
	var newConversation ui.AccessInfo
	awaitBotWelcome := func(draft string) ui.AccessInfo {
		t.Helper()
		var editor ui.AccessInfo
		w.Await("the global Bot did not show its independent projectless draft", func() bool {
			main, _ := assistantColumns(w)
			field, composing := assistantComposer(w, main)
			editor = field
			newButton, newShown := assistantHeaderButton(w, "chat_new")
			historyButton, historyShown := assistantHeaderButton(w, "chat_connection_history")
			row, rowShown := assistantColumnControl(w, assistantSidebar(main), ui.RoleButton, assistantGroupChatName)
			return composing && field.Value == draft && noBotPicker() && newShown && newButton.Disabled &&
				historyShown && !historyButton.Disabled && rowShown && row.Checked && assistantColumnText(w, main, support.Label("welcome_title"))
		})
		return editor
	}
	const beaconMessage = "Beacon review context."
	w.Click(awaitAssistantItemAction(w, beacon, beacon.Title, false))
	w.Tester.SetSize(1000, support.Height)
	openAssistantTaskConversation(w, beacon)
	awaitAssistantTask(w, beacon, beacon.Session)
	details := assistantTaskModal(w)
	taskField, ok := assistantComposer(w, details)
	if !ok {
		t.Fatal("the linked Beacon conversation has no composer in details")
	}
	w.Click(taskField)
	w.Tester.Type(beaconMessage)
	w.Await("the Beacon task composer did not offer send", func() bool {
		entry, ok := assistantColumnControl(w, assistantTaskModal(w), ui.RoleButton, support.Label("send"))
		taskField = entry
		return ok && !entry.Disabled
	})
	w.Click(taskField)
	w.Await("the original Beacon session did not finish its turn", func() bool {
		for _, s := range w.Controller.Snapshot().Sessions {
			if s.ID == beacon.Session && s.Activity.Run != nil && s.Activity.Run.Status == protocol.ConversationStatusCompleted {
				return true
			}
		}
		return false
	})
	awaitAssistantTask(w, beacon, beacon.Session, beaconMessage)
	const beaconDraft = "Keep the Beacon task draft."
	details = assistantTaskModal(w)
	taskField, _ = assistantComposer(w, details)
	w.Click(taskField)
	w.Tester.Type(beaconDraft)
	awaitAssistantDraft(w, beaconDraft, true)
	closeAssistantTaskConversation(w, beacon)
	dismissAssistantTask(w, beacon)
	awaitBoard(second.Name, false, true, false)

	w.Tester.SetSize(support.Width, support.Height)
	w.Click(sidebarButton(assistantGroupChatName))
	const botDraft = "Keep the global Bot draft."
	w.Click(awaitBotWelcome("")) // Neither the Beacon filter nor its last task selects the Bot's project.
	w.Tester.Type(botDraft)
	awaitAssistantDraft(w, botDraft, false)
	sidebarSelection := w.App.Sidebar.Selected
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantHeader(w) }, ui.RoleButton, support.Label("chat_connection_history")))
	var restore ui.AccessInfo
	w.Await("the global Bot history did not list both pre-existing project sessions", func() bool {
		dialog, shown := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, "")
		entry, atlasShown := assistantColumnControl(w, dialog.Bounds, ui.RoleButton, atlasHistory)
		beaconRow, beaconShown := assistantColumnControl(w, dialog.Bounds, ui.RoleButton, beaconHistory)
		stable := restore.Bounds == beaconRow.Bounds
		restore = beaconRow
		_, search := assistantColumnControl(w, dialog.Bounds, ui.RoleTextField, support.Label("connection_search"))
		return shown && search && atlasShown && !entry.Disabled && beaconShown && !restore.Disabled && stable
	})
	w.Click(restore)
	awaitLegacyBeacon := func() {
		t.Helper()
		w.Await("the global Bot did not show the legacy Beacon transcript without project controls", func() bool {
			main, _ := assistantColumns(w)
			transcript, mounted := assistantColumnControl(w, main, ui.RoleLog, "")
			_, linked := assistantColumnControl(w, main, ui.RoleButton, assistantItemNumber(beacon))
			_, composing := assistantComposer(w, main)
			_, send := assistantColumnControl(w, main, ui.RoleButton, support.Label("send"))
			var shown bool
			newConversation, shown = assistantHeaderButton(w, "chat_new")
			return mounted && linked && !composing && !send && shown && !newConversation.Disabled && noBotPicker() &&
				assistantColumnText(w, assistantHeader(w), assistantLegacyBotName) &&
				assistantColumnText(w, transcript.Bounds, beaconMessage) && w.App.Sidebar.Selected == sidebarSelection
		})
	}
	awaitLegacyBeacon()
	w.Click(newConversation)
	awaitBotWelcome(botDraft)
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
		t.Fatal("opening legacy history or returning to the global draft changed Node history")
	}

	w.Click(sidebarButton("Board"))
	awaitBoard(second.Name, false, true, false)
	chooseProject(first.Name)
	awaitBoard(first.Name, true, false, false)
	w.Click(sidebarButton(assistantGroupChatName))
	awaitBotWelcome(botDraft)
	awaitAssistantBotActivity(w)
	// The board hides Beacon under the Atlas filter. Bot activity still lists
	// and can open that conversation independently of the board filter.
	w.Click(awaitAssistantItemAction(w, beacon, "Open conversation", true))
	awaitLegacyBeacon()
	w.Click(button(assistantItemNumber(beacon)))
	openAssistantTaskConversation(w, beacon)
	awaitAssistantTask(w, beacon, beacon.Session, beaconMessage)
	awaitAssistantDraft(w, beaconDraft, true)
	dismissAssistantTask(w, beacon)
	awaitBoard("All projects", true, true, true)
	if items, err := store.List(); err != nil || len(items) != 4 || items[0] != atlas || items[1] != beacon || items[2] != unassigned || items[3] != foreign {
		t.Fatalf("reading and filtering changed existing cards: %+v, %v", items, err)
	}
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
		t.Fatalf("board navigation changed Node history: %d sessions, %d active turns, %d model calls", len(state.Sessions), len(state.Turns), len(script.Requests()))
	}
}
