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
