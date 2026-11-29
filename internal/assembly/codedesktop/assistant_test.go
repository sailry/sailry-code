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
	assistantBotNavName = "Bot"
	// The built-in Bot keeps one name for its group and ordinary history.
	assistantLegacyBotName = assistantBotNavName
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
	w.Tester.SetSize(1760, 910)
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
	callDesktopBoard[workitems.Charter](t, w, "charter_save", project.ID, map[string]any{
		"project": project.ID, "expected_revision": 0, "lead": workitems.LeadBot,
		"goal": "Coordinate release work.", "autonomy": workitems.AutonomyPropose,
	})
	const groupName = "Release sync"
	group, err := store.CreateGroup(workitems.GroupDraft{
		Name: groupName,
		Members: []workitems.GroupMember{
			{Kind: workitems.GroupMemberTeam, ID: teamID},
			{Kind: workitems.GroupMemberRole, ID: roleID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	w.App.Navigate(assistant.PageID)
	button := func(name string, sidebar bool) ui.AccessInfo { return awaitAssistantButton(w, name, sidebar) }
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
	allSections := [2]bool{true, true}
	awaitAssistantRecipientSections(w, allSections)
	if w.App.Page != assistant.PageID {
		t.Fatalf("board escaped the assistant workspace: %q", w.App.Page)
	}
	// Teams and Roles sections must not exist in navigation.
	sidebar := assistantSidebar(assistantMain(w))
	for _, absent := range []string{"Release team", "Release reviewer"} {
		if _, found := assistantColumnControl(w, sidebar, ui.RoleButton, absent); found {
			t.Fatalf("removed recipient %q still appeared in sidebar navigation", absent)
		}
	}
	w.Click(button(assistantBotNavName, true))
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
			main, details := assistantColumns(w)
			transcript, shown := assistantColumnControl(w, main, ui.RoleLog, "")
			return observed && run != nil && run.Status == protocol.ConversationStatusCompleted &&
				!result.Activity.Attention.Unread && len(log.Snapshot.Page.Runs) == 1 && len(state.Turns) == 0 &&
				len(script.Requests()) == sent && !assistantBoardVisible(w, main) && details.W > 0 && shown && assistantColumnText(w, transcript.Bounds, text) &&
				!assistantColumnText(w, main, support.Label("welcome_title"))
		})
		assertHistorySize(sent+1, sent)
		return result
	}
	field := composer(true)
	assertHistorySize(1, 0)
	assertAssistantNoActivity(w)
	const firstMessage = "Draft the release summary."
	w.Click(field)
	w.Tester.Type(firstMessage)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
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
	awaitAssistantRecipientDraft(w, legacyDraft)
	closeAssistantRecipientDetails(w)
	awaitCard()
	w.Click(awaitAssistantItemAction(w, item, "Link to current conversation", false))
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
	backToAssistantTaskDetails(w, item)
	dismissAssistantTask(w, item)
	assertHistorySize(2, 1)
	w.Click(button(assistantBotNavName, true))
	awaitAssistantLinkedConversation(w, item, firstMessage)
	awaitAssistantRecipientDraft(w, legacyDraft)
	w.Click(awaitAssistantRecipientButton(w, assistantItemNumber(item)))
	openAssistantTaskConversation(w, item)
	awaitAssistantTask(w, item, assistantSession, firstMessage)
	awaitAssistantDraft(w, legacyDraft, true)
	backToAssistantTaskDetails(w, item)
	dismissAssistantTask(w, item)
	awaitAssistantBoardOnly(w)
	w.Click(button(assistantBotNavName, true))
	for range 3 {
		w.App.Navigate(native.ConversationPage)
		w.Tester.Frame()
		w.App.Navigate(assistant.PageID)
		awaitAssistantLinkedConversation(w, item, firstMessage)
		awaitAssistantRecipientDraft(w, legacyDraft)
		assertHistorySize(2, 1)
	}
	closeAssistantRecipientDetails(w)
	awaitCard()
	w.Click(button(project.Name, true))
	const leadMessage = "Review the release checklist."
	w.Click(composer(true))
	w.Tester.Type(leadMessage)
	w.Click(button(groupName, true))
	composer(true)
	assertHistorySize(2, 1)
	w.Click(button(project.Name, true))
	awaitAssistantRecipientDraft(w, leadMessage)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	leadSess := awaitReply(leadMessage, "project:"+project.ID.String(), view.ProjectLeadAssociationKind, 2)
	if leadSess.Project != nil || leadSess.Roles.Execution != protocol.ConversationExecutionModel ||
		leadSess.Roles.Team != nil || len(leadSess.Roles.Profiles) != 0 {
		t.Fatalf("the Bot project lead turn used the wrong execution or project: %+v", leadSess)
	}
	w.Click(composer(false))
	const leadFollowUp = "Keep lead follow-up draft."
	w.Tester.Type(leadFollowUp)
	awaitAssistantRecipientDraft(w, leadFollowUp)
	assertHistorySize(3, 2)
	w.Click(button(groupName, true))
	const groupMessage = "Check the draft for omissions."
	w.Click(composer(true))
	w.Tester.Type(groupMessage)
	awaitAssistantRecipientDraft(w, groupMessage)
	w.Await("the group chat title did not replace the project lead title", func() bool {
		return assistantColumnText(w, assistantRecipientHeader(w), groupName) &&
			!assistantColumnText(w, assistantRecipientHeader(w), project.Name)
	})
	assertHistorySize(3, 2)
	w.Click(awaitAssistantRecipientButton(w, support.Label("send")))
	groupSess := awaitReply(groupMessage, group.Key(), view.NamedGroupChatAssociationKind, 3)
	if groupSess.Project != nil || groupSess.Association == nil || groupSess.Association.ID != group.Key() {
		t.Fatalf("the named group turn used the wrong association or project: %+v", groupSess)
	}
	w.Click(composer(false))
	ordinarySelection, ordinaryFocus := w.App.Sidebar.Selected, w.App.FocusedConversation()
	chooseAssistantMention(w, "@Assistant", project.Name)
	awaitAssistantRecipientDraft(w, "@"+project.Name+" ")
	chooseAssistantMention(w, "@Release", "Release reviewer")
	const roleMention = "@Release reviewer "
	combined := "@" + project.Name + " " + roleMention
	awaitAssistantRecipientDraft(w, combined)
	w.Await("selecting project and role references replaced the group transcript", func() bool {
		transcript, mounted := assistantColumnControl(w, assistantMain(w), ui.RoleLog, "")
		return mounted && assistantColumnText(w, transcript.Bounds, groupMessage) && !assistantWorkspaceProjectControl(w, project.Name)
	})
	if w.App.Page != assistant.PageID || w.App.Sidebar.Selected != ordinarySelection || w.App.FocusedConversation() != ordinaryFocus {
		t.Fatal("project and role references changed the original conversation selection")
	}
	assertHistorySize(4, 3)
	w.Click(button(project.Name, true))
	composer(false)
	awaitAssistantRecipientDraft(w, leadFollowUp)
	w.Click(button(groupName, true))
	composer(false)
	awaitAssistantRecipientDraft(w, combined)
	captured := w.App.DraftComposer(groupSess.ID.String())
	if captured == nil || captured.Project != "" || len(captured.References) != 2 ||
		captured.References[0].ID != project.ID.String() || captured.References[1].ID != roleID ||
		captured.References[0].Kind == captured.References[1].Kind {
		t.Fatal("the group chat draft did not retain distinct project and role chips in the same unscoped conversation")
	}
	assertHistorySize(4, 3)

	// Disclosing any section must not change the selected group chat, even when
	// its own row disappears. Exercise mixed states, not just closing and reopening all.
	sections := allSections
	for _, index := range []int{0, 1, 0, 1} {
		section := assistantRecipientSections[index]
		w.Click(awaitAssistantTaskControl(w, func() ui.Rect {
			main, _ := assistantColumns(w)
			return assistantSidebar(main)
		}, ui.RoleDisclosure, assistantTaskCatalog.In("en", section.key)))
		sections[index] = !sections[index]
		awaitAssistantRecipientSections(w, sections)
		awaitAssistantRecipientDraft(w, combined)
		w.Await("folding the sidebar changed the active group conversation", func() bool {
			main, details := assistantColumns(w)
			transcript, shown := assistantColumnControl(w, main, ui.RoleLog, "")
			_, observed := w.Controller.Conversation(groupSess.ID)
			return !assistantBoardVisible(w, main) && details.W > 0 && shown && observed && assistantColumnText(w, transcript.Bounds, groupMessage) &&
				assistantColumnText(w, assistantRecipientHeader(w), groupName)
		})
		assertHistorySize(4, 3)
	}
	closeAssistantRecipientDetails(w)
	awaitCard()
	w.Click(button(groupName, true))
	composer(false)
	awaitAssistantRecipientDraft(w, combined)
	closeAssistantRecipientDetails(w)
	assertHistorySize(4, 3)
}

// A Bot chat's welcome sits near its editor; once it has turns, a short
// history reads from the top as any chat's does, without moving after it
// first shows.
func TestAssistantGroupChatKeepsWelcomeNearInputAndHistoryAtTop(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "profile")
	script := nodetest.NewScript(nodetest.Step{})
	owner := nodetest.Start(t, profile, script, node.Options{Assembly: codehost.Assembly()})
	t.Cleanup(func() { _ = owner.Stop(context.Background()) })
	nodetest.SessionConfig(t, owner, 32000, protocol.PermissionFull)
	n := support.Node{T: t, Ctx: t.Context(), Owner: owner, Profile: profile}
	w := n.Connect(codedesktop.ForProfile(profile))
	w.Tester.SetSize(1568, 910)
	w.App.Navigate(assistant.PageID)
	w.Click(awaitAssistantButton(w, assistantBotNavName, true))
	welcome := support.Label("welcome_title")
	awaitGap := func(anchor string, transcript bool, maxGap float32) ui.AccessInfo {
		t.Helper()
		var field ui.AccessInfo
		var gap float32
		var lastVisible bool
		w.Await(fmt.Sprintf("%q and the group editor did not reach stable bounds", anchor), func() bool {
			main, details := assistantColumns(w)
			entry, composing := assistantComposer(w, main)
			field = entry
			if assistantBoardVisible(w, main) || details.W <= 0 {
				return false
			}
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
	w.Click(awaitGap(welcome, false, 96))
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
	w.Await(fmt.Sprintf("recipient chat did not show a writable composer without project controls (welcome=%t)", welcome), func() bool {
		main, details := assistantColumns(w)
		entry, ok := assistantComposer(w, main)
		field = entry
		if !ok || entry.Disabled || entry.ReadOnly || assistantBoardVisible(w, main) || details.W <= 0 || assistantWorkspaceProjectControl(w, projects...) {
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

var assistantRecipientSections = [...]struct{ key, recipient string }{
	{"assistant_projects", "Assistant fixture"},
	{"assistant_group_chats", "Release sync"},
}

func awaitAssistantRecipientSections(w *support.Window, expanded [2]bool) {
	w.T.Helper()
	w.Await(fmt.Sprintf("assistant sidebar sections did not settle to %v", expanded), func() bool {
		main, _ := assistantColumns(w)
		sidebar := assistantSidebar(main)
		for i, section := range assistantRecipientSections {
			trigger, shown := assistantColumnControl(w, sidebar, ui.RoleDisclosure, assistantTaskCatalog.In("en", section.key))
			_, row := assistantColumnControl(w, sidebar, ui.RoleButton, section.recipient)
			if !shown || trigger.Disabled || trigger.Expanded != expanded[i] || row != expanded[i] {
				return false
			}
		}
		return true
	})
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

func assistantMain(w *support.Window) ui.Rect {
	main, _ := assistantColumns(w)
	return main
}

func assistantDetails(w *support.Window) ui.Rect {
	_, details := assistantColumns(w)
	return details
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

func assistantBoardVisible(w *support.Window, main ui.Rect) bool {
	header := assistantColumnHeader(main)
	_, newShown := assistantColumnControl(w, header, ui.RoleButton, support.Label("chat_new"))
	_, historyShown := assistantColumnControl(w, header, ui.RoleButton, support.Label("chat_connection_history"))
	if w.App.Page != assistant.PageID || newShown || historyShown || assistantShowsConversation(w, main) ||
		!assistantColumnText(w, header, "Board") {
		return false
	}
	// The board may scroll most of its lanes beyond the viewport. At least one
	// actual lane must intersect the main body; a shell title is not a board.
	if _, mounted := assistantBoardLaneBounds(w, assistantBoardStages); mounted {
		for _, entry := range w.Tester.AccessAll() {
			b := entry.Bounds
			if entry.Role == ui.RoleGroup && !entry.Offscreen && slices.Contains(assistantBoardStages[:], entry.Name) &&
				b.X+b.W > main.X && b.X < main.X+main.W && b.Y >= main.Y && b.H > 0 {
				return true
			}
		}
	}
	return false
}

func assistantHeader(w *support.Window) ui.Rect {
	return ui.Rect{X: native.RailWidth, W: w.Bounds().W - native.RailWidth, H: native.HeaderHeight}
}

func assistantColumnHeader(column ui.Rect) ui.Rect {
	return ui.Rect{X: column.X, W: column.W, H: native.HeaderHeight}
}

func assistantRecipientHeader(w *support.Window) ui.Rect {
	return assistantColumnHeader(assistantMain(w))
}

func assistantHeaderButton(w *support.Window, key string) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, assistantRecipientHeader(w), ui.RoleButton, support.Label(key))
}

func assistantRecipientHistory(w *support.Window) ui.Rect {
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleDialog && !entry.Offscreen {
			if _, search := assistantColumnControl(w, entry.Bounds, ui.RoleTextField, support.Label("connection_search")); search {
				return entry.Bounds
			}
		}
	}
	return ui.Rect{}
}

func assistantReadOnlyTranscript(w *support.Window, column ui.Rect) (ui.AccessInfo, bool) {
	if _, composing := assistantComposer(w, column); composing {
		return ui.AccessInfo{}, false
	}
	for _, key := range []string{"send", "chat_stop", "approval_receipt", "approval_allow_once", "approval_reject"} {
		if _, live := assistantColumnControl(w, column, ui.RoleButton, support.Label(key)); live {
			return ui.AccessInfo{}, false
		}
	}
	return assistantColumnControl(w, column, ui.RoleLog, "")
}

func closeAssistantRecipientDetails(w *support.Window) {
	w.T.Helper()
	w.Click(awaitAssistantButton(w, "Board", true))
	awaitAssistantBoardOnly(w)
}

func awaitAssistantBoardOnly(w *support.Window) {
	w.T.Helper()
	w.Await("the board did not remain visible with recipient details closed", func() bool {
		main, details := assistantColumns(w)
		detailsBtn, detailsOffered := assistantColumnControl(w, assistantHeader(w), ui.RoleButton, assistantTaskCatalog.In("en", "code-assistant-details"))
		return (!detailsOffered || detailsBtn.Disabled) && details.W == 0 && assistantTaskModal(w).W == 0 && assistantRecipientHistory(w).W == 0 &&
			assistantBoardVisible(w, main)
	})
}

func assertAssistantBoardWithoutSelection(w *support.Window) {
	w.T.Helper()
	main, details := assistantColumns(w)
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleButton && (entry.Checked || entry.Selected) && strings.HasPrefix(entry.Description, "#T-") &&
			!entry.Offscreen && inAssistantColumn(main, entry.Bounds) {
			w.T.Fatalf("unexpected selected board card: %s", entry.Description)
		}
	}
	if details.W != 0 || assistantTaskModal(w).W != 0 {
		w.T.Fatal("an unselected board must not show recipient details or a task dialog")
	}
}

func assistantActivityButton(w *support.Window) (ui.AccessInfo, bool) {
	return assistantColumnControl(w, assistantRecipientHeader(w), ui.RoleMenuButton, assistantTaskCatalog.In("en", "assistant_activity_menu"))
}

func assistantActivityMenu(w *support.Window, anchor ui.Rect) ui.Rect {
	for _, entry := range w.Tester.AccessAll() {
		menu := entry.Bounds
		if entry.Role == ui.RoleMenu && !entry.Offscreen && menu.W > 0 && menu.H > 0 &&
			menu.X < anchor.X+anchor.W && anchor.X < menu.X+menu.W && menu.Y >= anchor.Y+anchor.H {
			return menu
		}
	}
	return ui.Rect{}
}

func assertAssistantNoActivity(w *support.Window) {
	w.T.Helper()
	if _, shown := assistantActivityButton(w); shown {
		w.T.Fatal("an empty recipient has an Activity control")
	}
}

func openAssistantActivityMenu(w *support.Window, count int) ui.Rect {
	w.T.Helper()
	var trigger ui.AccessInfo
	w.Await(fmt.Sprintf("the recipient's Activity control did not show %d", count), func() bool {
		var found bool
		trigger, found = assistantActivityButton(w)
		badge, _, _ := strings.Cut(trigger.Description, "\n")
		main := assistantMain(w)
		return found && !trigger.Disabled && badge == fmt.Sprint(count) && assistantActivityMenu(w, trigger.Bounds).W == 0 &&
			!assistantColumnText(w, main, assistantTaskCatalog.In("en", "assistant_waiting")) &&
			!assistantColumnText(w, main, assistantTaskCatalog.In("en", "assistant_running")) &&
			!assistantColumnText(w, main, assistantTaskCatalog.In("en", "assistant_results"))
	})
	w.Click(trigger)
	return trigger.Bounds
}

func awaitAssistantActivityRow(w *support.Window, anchor ui.Rect, title, projectAndRecipient string) ui.AccessInfo {
	w.T.Helper()
	var row ui.AccessInfo
	w.Await("the recipient's activity popover did not show "+title, func() bool {
		menu := assistantActivityMenu(w, anchor)
		for _, role := range []ui.Role{ui.RoleMenuItem, ui.RoleMenuItemCheckBox} {
			if entry, ok := assistantColumnControl(w, menu, role, title); ok && !entry.Disabled &&
				assistantColumnText(w, entry.Bounds, projectAndRecipient) {
				stable := row.Bounds == entry.Bounds
				row = entry
				return stable
			}
		}
		return false
	})
	return row
}

func awaitAssistantActivityClosed(w *support.Window, anchor ui.Rect) {
	w.T.Helper()
	w.Await("the Activity popover did not close", func() bool {
		return assistantActivityMenu(w, anchor).W == 0
	})
}

func awaitAssistantDraft(w *support.Window, text string, taskConversation bool) {
	w.T.Helper()
	if taskConversation {
		awaitAssistantDraftIn(w, text, assistantTaskConversationPane)
		return
	}
	awaitAssistantDraftIn(w, text, func(w *support.Window) ui.Rect {
		main, _ := assistantColumns(w)
		return main
	})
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

func assistantItemAction(w *support.Window, item workitems.Item, label string, _ bool) (ui.AccessInfo, bool) {
	column, _ := assistantColumns(w)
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
	bounds, found := assistantTextBounds(w, main, assistantItemNumber(item))
	if !found {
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

// awaitAssistantCardInLane waits for the unselected card without a task dialog.
// The independently owned recipient details can stay open alongside the board.
func awaitAssistantCardInLane(w *support.Window, item workitems.Item, stage string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not settle unselected in %q", assistantItemNumber(item), stage), func() bool {
		main, _ := assistantColumns(w)
		_, _, lane, found := assistantCardGrip(w, item)
		title, shown := assistantItemAction(w, item, item.Title, false)
		return found && lane == stage && shown && !title.Checked && !title.Selected &&
			assistantBoardVisible(w, main) && assistantTaskModal(w).W == 0
	})
}

// settleAssistantBoard draws frames long enough for a late move to commit.
func settleAssistantBoard(w *support.Window) {
	for range 20 {
		w.Tester.Advance(17 * time.Millisecond)
		w.Tester.Frame()
	}
}

func awaitAssistantItemAction(w *support.Window, item workitems.Item, label string, _ bool) ui.AccessInfo {
	w.T.Helper()
	var action ui.AccessInfo
	var previous ui.Rect
	w.Await("no settled "+label+" on the board card for "+assistantItemNumber(item), func() bool {
		entry, found := assistantItemAction(w, item, label, false)
		stable := entry.Bounds == previous
		action, previous = entry, entry.Bounds
		return found && stable
	})
	return action
}

// The task dialog is independent of the Shell's recipient details column.
// Never use the board's title as proof the dialog opened.
func assistantTaskModal(w *support.Window) ui.Rect {
	for _, entry := range w.Tester.AccessAll() {
		if entry.Role == ui.RoleDialog && !entry.Offscreen && strings.HasPrefix(entry.Name, "#T-") && inAssistantColumn(w.Bounds(), entry.Bounds) {
			return entry.Bounds
		}
	}
	return ui.Rect{}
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

func assistantTaskDetailsPane(w *support.Window) ui.Rect {
	body, _ := assistantColumnControl(w, assistantTaskModal(w), ui.RoleScroll, assistantTaskLabel("details"))
	return body.Bounds
}

func awaitAssistantTaskDetails(w *support.Window, item workitems.Item) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not show the task details in place of a conversation", assistantItemNumber(item)), func() bool {
		dialog, shown := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, assistantItemNumber(item)+" "+item.Title)
		_, back := assistantColumnControl(w, dialog.Bounds, ui.RoleButton, assistantTaskLabel("back"))
		return w.App.Page == assistant.PageID && shown && !back && assistantColumnText(w, assistantTaskDetailsPane(w), item.Title) &&
			!assistantShowsConversation(w, dialog.Bounds) && !assistantColumnText(w, dialog.Bounds, "None")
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
			!assistantColumnText(w, pane, "Not linked")
	})
}

func awaitAssistantDetailsButton(w *support.Window, label string) ui.AccessInfo {
	w.T.Helper()
	return awaitAssistantTaskControl(w, func() ui.Rect {
		return assistantTaskModal(w)
	}, ui.RoleButton, label)
}

func assistantTaskConversationChoices(w *support.Window) ui.Rect {
	section, _ := assistantColumnControl(w, assistantTaskModal(w), ui.RoleGroup, assistantTaskLabel("conversations"))
	return section.Bounds
}

func awaitAssistantTaskConversationChoice(w *support.Window, label string, expanded bool) ui.AccessInfo {
	w.T.Helper()
	button := awaitAssistantTaskControl(w, func() ui.Rect { return assistantTaskConversationChoices(w) }, ui.RoleButton, label)
	if button.Expanded != expanded {
		w.T.Fatalf("task conversation %q expanded = %t; want %t", label, button.Expanded, expanded)
	}
	return button
}

func openAssistantTaskConversation(w *support.Window, item workitems.Item) {
	w.T.Helper()
	awaitAssistantTaskDetails(w, item)
	w.Click(awaitAssistantTaskConversationChoice(w, assistantTaskSessionAction(item), false))
}

// In a wide dialog the conversation replaces the left column, not the
// properties sidebar. On a narrow sheet it takes the entire dialog.
func assistantTaskConversationPane(w *support.Window) ui.Rect {
	pane := assistantTaskModal(w)
	if choices := assistantTaskConversationChoices(w); choices.W > 0 {
		pane.W = choices.X - pane.X
	}
	if _, back := assistantColumnControl(w, pane, ui.RoleButton, assistantTaskLabel("back")); !back {
		return ui.Rect{}
	}
	return pane
}

func backToAssistantTaskDetails(w *support.Window, item workitems.Item) {
	w.T.Helper()
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantTaskConversationPane(w) }, ui.RoleButton, assistantTaskLabel("back")))
	awaitAssistantTaskDetails(w, item)
}

func awaitAssistantTask(w *support.Window, item workitems.Item, target protocol.SessionID, messages ...string) {
	w.T.Helper()
	awaitAssistantTaskTranscript(w, item, target, assistantTaskSessionAction(item), messages...)
}

func awaitAssistantTaskTranscript(w *support.Window, item workitems.Item, target protocol.SessionID, label string, messages ...string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("%s did not replace task details with %s (%s)", assistantItemNumber(item), label, target), func() bool {
		dialog, open := assistantColumnControl(w, w.Bounds(), ui.RoleDialog, assistantItemNumber(item)+" "+item.Title)
		pane := assistantTaskConversationPane(w)
		_, observed := w.Controller.Conversation(target)
		_, brief := assistantColumnControl(w, dialog.Bounds, ui.RoleGroup, assistantTaskLabel("description"))
		if !open || !observed || pane.W == 0 || w.App.Page != assistant.PageID || assistantTaskDetailsPane(w).W != 0 || brief {
			return false
		}
		if choices := assistantTaskConversationChoices(w); choices.W > 0 {
			row, shown := assistantColumnControl(w, choices, ui.RoleButton, label)
			if !shown || !row.Expanded {
				return false
			}
		}
		var transcript ui.AccessInfo
		var mounted bool
		if label == assistantTaskSourceAction {
			transcript, mounted = assistantReadOnlyTranscript(w, dialog.Bounds)
			if !assistantColumnText(w, pane, assistantTaskLabel("source_read_only")) {
				return false
			}
		} else {
			transcript, mounted = assistantColumnControl(w, pane, ui.RoleLog, "")
			field, composing := assistantComposer(w, pane)
			if !composing || field.ReadOnly {
				return false
			}
			if len(messages) == 0 {
				// Until the first turn, the native view shows a composer and an
				// empty-state notice instead of a transcript log.
				return !mounted && !field.Disabled && assistantColumnText(w, pane, support.Label("chat_sidebar_empty"))
			}
		}
		if !mounted || !inAssistantColumn(pane, transcript.Bounds) {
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
		transcript, history := assistantColumnControl(w, main, ui.RoleLog, "")
		_, observed := w.Controller.Conversation(item.Session)
		return !assistantBoardVisible(w, main) && details.W > 0 && mounted && !field.Disabled && !field.ReadOnly && linked && observed &&
			(message == "" || history && assistantColumnText(w, transcript.Bounds, message))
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
	main, _ := assistantColumns(w)
	return assistantColumnControl(w, assistantColumnHeader(main), ui.RoleMenuButton, "Project")
}

func assistantBoardProjectShown(w *support.Window, label string) bool {
	picker, ok := assistantBoardProjectPicker(w)
	return ok && !picker.Expanded && (picker.Value == label || assistantColumnText(w, picker.Bounds, label))
}

func assistantWorkspaceProjectControl(w *support.Window, projects ...string) bool {
	column := assistantMain(w)
	column.Y, column.H = 0, column.Y+column.H // Include the chat header; board view is not mounted in chat mode.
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
			header := assistantColumnHeader(main)
			picker, shown := assistantBoardProjectPicker(w)
			showsCard := func(title string) bool { return assistantColumnText(w, main, title) }
			return assistantBoardVisible(w, main) && shown && inAssistantColumn(header, picker.Bounds) &&
				assistantColumnText(w, header, "Board") && assistantBoardProjectShown(w, filter) &&
				showsCard(atlas.Title) == showAtlas && showsCard(beacon.Title) == showBeacon &&
				showsCard(unassigned.Title) == showUnassigned && !showsCard(foreign.Title)
		})
	}
	w.App.Navigate(assistant.PageID)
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
			main, details := assistantColumns(w)
			field, composing := assistantComposer(w, main)
			editor = field
			// The Bot's chat is continuous: history only, no New chat.
			_, newShown := assistantHeaderButton(w, "chat_new")
			historyButton, historyShown := assistantHeaderButton(w, "chat_connection_history")
			row, rowShown := assistantColumnControl(w, assistantSidebar(main), ui.RoleButton, assistantBotNavName)
			return !assistantBoardVisible(w, main) && details.W > 0 && composing && !field.Disabled && !field.ReadOnly && field.Value == draft &&
				noBotPicker() && !newShown && historyShown && !historyButton.Disabled &&
				rowShown && (row.Checked || row.Selected) && assistantColumnText(w, main, support.Label("welcome_title"))
		})
		return editor
	}
	const beaconMessage = "Beacon review context."
	w.Click(awaitAssistantItemAction(w, beacon, beacon.Title, false))
	w.Tester.SetSize(1000, support.Height)
	openAssistantTaskConversation(w, beacon)
	awaitAssistantTask(w, beacon, beacon.Session)
	taskField, ok := assistantComposer(w, assistantTaskConversationPane(w))
	if !ok {
		t.Fatal("the linked Beacon conversation has no composer in details")
	}
	w.Click(taskField)
	w.Tester.Type(beaconMessage)
	w.Await("the Beacon task composer did not offer send", func() bool {
		entry, ok := assistantColumnControl(w, assistantTaskConversationPane(w), ui.RoleButton, support.Label("send"))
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
	taskField, _ = assistantComposer(w, assistantTaskConversationPane(w))
	w.Click(taskField)
	w.Tester.Type(beaconDraft)
	awaitAssistantDraft(w, beaconDraft, true)
	backToAssistantTaskDetails(w, beacon)
	dismissAssistantTask(w, beacon)
	awaitBoard(second.Name, false, true, false)

	w.Tester.SetSize(1760, support.Height)
	w.Click(sidebarButton(assistantBotNavName))
	const botDraft = "Keep the global Bot draft."
	w.Click(awaitBotWelcome("")) // Neither the Beacon filter nor its last task selects the Bot's project.
	w.Tester.Type(botDraft)
	awaitAssistantRecipientDraft(w, botDraft)
	sidebarSelection := w.App.Sidebar.Selected
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantRecipientHeader(w) }, ui.RoleButton, support.Label("chat_connection_history")))
	var restore ui.AccessInfo
	w.Await("the global Bot history did not list both pre-existing project sessions", func() bool {
		dialog := assistantRecipientHistory(w)
		entry, atlasShown := assistantColumnControl(w, dialog, ui.RoleButton, atlasHistory)
		beaconRow, beaconShown := assistantColumnControl(w, dialog, ui.RoleButton, beaconHistory)
		stable := restore.Bounds == beaconRow.Bounds
		restore = beaconRow
		return atlasShown && !entry.Disabled && beaconShown && !restore.Disabled && stable
	})
	w.Click(restore)
	awaitLegacyBeacon := func() {
		t.Helper()
		w.Await("the global Bot did not show the legacy Beacon transcript without project controls", func() bool {
			main, details := assistantColumns(w)
			transcript, mounted := assistantReadOnlyTranscript(w, main)
			_, linked := assistantColumnControl(w, main, ui.RoleButton, assistantItemNumber(beacon))
			_, observed := w.Controller.Conversation(beacon.Session)
			var shown bool
			newConversation, shown = assistantHeaderButton(w, "chat_new")
			return !assistantBoardVisible(w, main) && details.W > 0 && mounted && observed && linked && shown && !newConversation.Disabled && noBotPicker() &&
				assistantColumnText(w, assistantRecipientHeader(w), assistantLegacyBotName) &&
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
	awaitAssistantBoardOnly(w)
	awaitBoard(second.Name, false, true, false)
	chooseProject(first.Name)
	awaitBoard(first.Name, true, false, false)
	w.Click(sidebarButton(assistantBotNavName))
	awaitBotWelcome(botDraft)
	// A historical follow-up is not an active run or a result. It stays on
	// the board, and the history control can still restore the exact legacy
	// transcript even while the Atlas filter hides its work item.
	assertAssistantNoActivity(w)
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantRecipientHeader(w) }, ui.RoleButton, support.Label("chat_connection_history")))
	w.Click(awaitAssistantTaskControl(w, func() ui.Rect { return assistantRecipientHistory(w) }, ui.RoleButton, beaconHistory))
	awaitLegacyBeacon()
	w.Click(awaitAssistantRecipientButton(w, assistantItemNumber(beacon)))
	openAssistantTaskConversation(w, beacon)
	awaitAssistantTask(w, beacon, beacon.Session, beaconMessage)
	awaitAssistantDraft(w, beaconDraft, true)
	backToAssistantTaskDetails(w, beacon)
	dismissAssistantTask(w, beacon)
	awaitAssistantBoardOnly(w)
	awaitBoard("All projects", true, true, true)
	if items, err := store.List(); err != nil || len(items) != 4 || items[0] != atlas || items[1] != beacon || items[2] != unassigned || items[3] != foreign {
		t.Fatalf("reading and filtering changed existing cards: %+v, %v", items, err)
	}
	if state := w.Controller.Snapshot(); len(state.Sessions) != 2 || len(state.Turns) != 0 || len(script.Requests()) != 1 {
		t.Fatalf("board navigation changed Node history: %d sessions, %d active turns, %d model calls", len(state.Sessions), len(state.Turns), len(script.Requests()))
	}
}
