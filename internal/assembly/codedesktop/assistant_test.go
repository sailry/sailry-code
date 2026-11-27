package codedesktop_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-code/internal/assembly/codedesktop"
	"github.com/sailry/sailry-code/internal/assembly/codehost"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	assistant "github.com/sailry/sailry-code/modules/code/assistant/desktop"
	workitems "github.com/sailry/sailry-code/modules/code/assistant/service"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestAssistantWorkspaceKeepsNavigationAndMountsNativeConversation(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	store := workitems.NewStore(n.Profile)
	const title = "Review release notes"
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
	button := func(prefix string, sidebar bool) ui.AccessInfo {
		t.Helper()
		var found ui.AccessInfo
		w.Await("no enabled assistant control "+prefix, func() bool {
			for _, entry := range w.Tester.AccessAll() {
				if entry.Role != ui.RoleButton || entry.Offscreen || entry.Disabled || entry.Bounds.W <= 0 || entry.Bounds.H <= 0 || !strings.HasPrefix(entry.Name, prefix) {
					continue
				}
				if sidebar && (entry.Bounds.X < native.RailWidth || entry.Bounds.X+entry.Bounds.W > native.RailWidth+w.App.NavWidth+1) {
					continue
				}
				found = entry
				return true
			}
			return false
		})
		return found
	}
	w.Click(button("Board", true))
	var titleField ui.AccessInfo
	w.Await("work item input is not available", func() bool {
		var shown bool
		titleField, shown = w.Tester.AccessByRole(ui.RoleTextField, "New work item")
		return shown && !titleField.Offscreen && titleField.Bounds.W > 0
	})
	w.Click(titleField)
	w.Tester.Type(title)
	w.Click(button("Add", false))
	awaitItem := func(status workitems.Status, session protocol.SessionID) {
		t.Helper()
		w.Await("work item was not saved with state "+string(status), func() bool {
			items, err := store.List()
			return err == nil && len(items) == 1 && items[0].Title == title && items[0].Status == status && items[0].Session == session
		})
	}
	awaitItem(workitems.Todo, protocol.SessionID{})
	w.Await("work item was not rendered in the board", func() bool { return w.Tester.HasText(title) })
	_ = button("Sailry", true)
	if w.App.Page != assistant.PageID {
		t.Fatalf("board escaped the assistant workspace: %q", w.App.Page)
	}
	w.Click(button("Sailry", true))
	if got := w.Controller.Snapshot().Sessions; len(got) != 1 {
		t.Fatalf("selecting a recipient created a session: %+v", got)
	}
	w.Click(button("Start conversation", false))
	w.Await("the embedded native composer was not mounted", func() bool {
		composer, ok := w.Tester.AccessByRole(ui.RoleTextField, support.Label("composer"))
		return ok && !composer.Offscreen && composer.Bounds.W > 0
	})
	snapshot := w.Controller.Snapshot()
	if len(snapshot.Sessions) != 2 || len(snapshot.Turns) != 0 {
		t.Fatalf("starting the assistant sent a turn or duplicated a session: %d sessions, %d turns", len(snapshot.Sessions), len(snapshot.Turns))
	}
	_, bindings, err := store.Read()
	if err != nil || len(bindings) != 1 || !bindings[0].Ready || bindings[0].Session == ordinary.ID {
		t.Fatalf("the assistant did not retain its own real session: %+v, %v", bindings, err)
	}
	assistantSession := bindings[0].Session
	w.Click(button("Board", true))
	w.Click(button("Link to current conversation", false))
	awaitItem(workitems.Todo, assistantSession)
	w.Click(button("In progress", false))
	awaitItem(workitems.InProgress, assistantSession)
	w.Click(button("Open conversation", false))
	w.Click(button("#T-1", false))
	w.Await("work-item reference did not open the board", func() bool { return w.Tester.HasText(title) })
	w.Click(button("Done", false))
	awaitItem(workitems.Done, assistantSession)
	w.Click(button("Open conversation", false))
	w.App.RevealDetails()
	w.Await("waiting/following did not render in the Shell details column", func() bool {
		return w.Tester.HasText("Waiting for you") && w.Tester.HasText("Following")
	})
	for range 3 {
		w.App.Navigate(native.ConversationPage)
		w.Tester.Frame()
		w.App.Navigate(assistant.PageID)
		w.Await("native composer was not restored after reopening the workspace", func() bool {
			_, shown := w.Tester.AccessByRole(ui.RoleTextField, support.Label("composer"))
			return shown && len(w.Controller.Snapshot().Sessions) == 2
		})
	}
	w.Click(button("Release team", true))
	w.Click(button("Start conversation", false))
	w.Await("the selected team was not bound in the real Node", func() bool {
		for _, session := range w.Controller.Snapshot().Sessions {
			if session.Roles.Team != nil && session.Roles.Team.ID.String() == teamID {
				return true
			}
		}
		return false
	})
	w.Click(button("Release reviewer", true))
	w.Click(button("Start conversation", false))
	w.Await("the selected role was not captured in the real Node roster", func() bool {
		for _, session := range w.Controller.Snapshot().Sessions {
			if session.Roles.Team == nil && len(session.Roles.Profiles) == 1 && session.Roles.Profiles[0].ID.String() == roleID && session.Revision > 1 {
				return true
			}
		}
		return false
	})
	if snapshot := w.Controller.Snapshot(); len(snapshot.Sessions) != 4 || len(snapshot.Turns) != 0 {
		t.Fatalf("switching assistant recipients started work: %d sessions, %d turns", len(snapshot.Sessions), len(snapshot.Turns))
	}
}

func TestAssistantBoardDefaultsToAllProjectsAndFiltersCards(t *testing.T) {
	n := support.StartNode(t, codehost.Assembly())
	w := n.Connect(codedesktop.ForProfile(n.Profile))
	store, node := workitems.NewStore(n.Profile), n.Owner.ID()
	first := w.CreateProject("Atlas project", t.TempDir())
	second := w.CreateProject("Beacon project", t.TempDir())
	session := w.OpenProjectSession(second.ID)
	scope := workitems.Scope{Node: node, Project: second.ID, Target: "sailry"}
	if err := store.SaveBinding(workitems.Binding{Scope: scope}, workitems.Binding{Scope: scope, Session: session.ID, Ready: true}); err != nil {
		t.Fatal(err)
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
	atlas := seed(workitems.Draft{Title: "Review build", Node: node, Project: first.ID}, workitems.Todo)
	beacon := seed(workitems.Draft{Title: "Polish docs", Node: node, Project: second.ID, Session: session.ID}, workitems.InProgress)
	unassigned := seed(workitems.Draft{Title: "Close old issue", Node: node}, workitems.Done)
	foreign := seed(workitems.Draft{Title: "Other Node item", Node: protocol.NodeID{1}}, workitems.Todo)

	button := func(name string) ui.AccessInfo {
		t.Helper()
		var found ui.AccessInfo
		w.Await("no enabled button "+name, func() bool {
			entry, ok := w.Tester.AccessByRole(ui.RoleButton, name)
			found = entry
			return ok && !entry.Offscreen && !entry.Disabled && entry.Bounds.W > 0 && entry.Bounds.H > 0
		})
		return found
	}
	chooseProject := func(label string) {
		t.Helper()
		var filter ui.AccessInfo
		w.Await("board project filter was unavailable", func() bool {
			entry, ok := w.Tester.AccessByRole(ui.RoleMenuButton, "Project")
			filter = entry
			return ok && !entry.Disabled && !entry.Offscreen && entry.Bounds.W > 0
		})
		w.Click(filter)
		var option ui.AccessInfo
		w.Await("no board filter option "+label, func() bool {
			for _, entry := range w.Tester.AccessAll() {
				if entry.Name == label && (entry.Role == ui.RoleMenuItem || entry.Role == ui.RoleMenuItemCheckBox) && !entry.Offscreen && entry.Bounds.W > 0 {
					option = entry
					return true
				}
			}
			return false
		})
		w.Click(option)
	}
	showsCard := func(title string) bool {
		bounds, ok := w.Tester.Find(title)
		// Workspace details have their own visibility, separate from the ordinary
		// conversation panel. The same item can appear under Following.
		following, detailsVisible := w.Tester.Find("Following")
		return ok && bounds.Y >= native.HeaderHeight && bounds.X >= native.RailWidth+w.App.NavWidth &&
			(!detailsVisible || bounds.X < following.X)
	}
	awaitBoard := func(filter string, showAtlas, showBeacon, showUnassigned bool) {
		t.Helper()
		w.Await("board did not show the expected cards under "+filter, func() bool {
			bounds, choiceVisible := w.Tester.Find(filter)
			return w.App.Page == assistant.PageID && choiceVisible && bounds.Y < native.HeaderHeight &&
				w.Tester.HasText("To do") && w.Tester.HasText("In progress") && w.Tester.HasText("Done") &&
				showsCard(atlas.Title) == showAtlas && showsCard(beacon.Title) == showBeacon &&
				showsCard(unassigned.Title) == showUnassigned && !showsCard(foreign.Title)
		})
	}
	awaitConversation := func() {
		t.Helper()
		w.Await("linked project conversation did not mount", func() bool {
			composer, ok := w.Tester.AccessByRole(ui.RoleTextField, support.Label("composer"))
			return w.App.Page == assistant.PageID && ok && !composer.Offscreen && composer.Bounds.W > 0
		})
	}

	w.App.Navigate(assistant.PageID)
	awaitBoard("All projects", true, true, true)
	w.Click(button("In progress"))
	atlas.Status, atlas.Revision = workitems.InProgress, atlas.Revision+1
	w.Await("moving a card in the all-projects view did not preserve its project", func() bool {
		items, err := store.List()
		return err == nil && len(items) == 4 && items[0] == atlas && items[1] == beacon && items[2] == unassigned && items[3] == foreign
	})

	chooseProject("No project")
	awaitBoard("No project", false, false, true)
	chooseProject("All projects")
	awaitBoard("All projects", true, true, true)
	chooseProject(second.Name)
	awaitBoard(second.Name, false, true, false)
	w.Click(button("Sailry"))
	_ = button("Start conversation") // The board filter does not select the project's conversation.
	w.Click(button("Board"))
	awaitBoard(second.Name, false, true, false)
	w.Click(button("Open conversation"))
	awaitConversation()
	w.Click(button("Board"))
	awaitBoard(second.Name, false, true, false)
	chooseProject(first.Name)
	awaitBoard(first.Name, true, false, false)
	w.Click(button("Sailry"))
	awaitConversation() // The loaded session is still the Beacon conversation.
	w.Click(button("#T-2"))
	awaitBoard("All projects", true, true, true)
	var titleField ui.AccessInfo
	w.Await("new item field is unavailable in the all-projects board", func() bool {
		entry, ok := w.Tester.AccessByRole(ui.RoleTextField, "New work item")
		titleField = entry
		return ok && !entry.Offscreen && entry.Bounds.W > 0
	})
	w.Click(titleField)
	w.Tester.Type("Triage a new issue")
	w.Click(button("Add"))
	w.Await("creating in All projects assigned the conversation's project", func() bool {
		items, err := store.List()
		return err == nil && len(items) == 5 && items[4].Title == "Triage a new issue" &&
			items[4].Node == node && items[4].Project == (protocol.ProjectID{}) && items[4].Status == workitems.Todo
	})
	chooseProject(first.Name)
	awaitBoard(first.Name, true, false, false)
	w.App.RevealDetails()
	var activity ui.AccessInfo
	w.Await("filtering board cards removed a linked item from Following", func() bool {
		following, shown := w.Tester.Find("Following")
		for _, entry := range w.Tester.AccessAll() {
			if shown && entry.Role == ui.RoleButton && entry.Name == "Open conversation" && !entry.Disabled && !entry.Offscreen && entry.Bounds.X >= following.X {
				activity = entry
				return true
			}
		}
		return false
	})
	w.Click(activity)
	awaitConversation()
	if state := w.Controller.Snapshot(); len(state.Sessions) != 1 || len(state.Turns) != 0 {
		t.Fatalf("board navigation changed Node history: %d sessions, %d turns", len(state.Sessions), len(state.Turns))
	}
}
