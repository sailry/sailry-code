//go:build mygo1

package desktop_test

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

func TestCodeDatabaseEmptySidebar(t *testing.T) {
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))
	w.clickRail("Databases")
	w.Await("expected only the empty database list hint", func() bool {
		return w.Tester.HasText("No saved databases") && !w.Tester.HasText("No active connections")
	})
}

func TestCodeDatabaseConnectedGroupNotesAndSearch(t *testing.T) {
	_, firstPath := sqliteFixture(t)
	_, secondPath := sqliteFixture(t)
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))

	first := support.Result[protocol.DatabaseProfile](t, w.Do(protocol.Command{
		Kind: "save_database",
		Data: protocol.CommandSaveDatabasePayload{
			Profile: protocol.DatabaseProfile{
				ID:         protocol.NewDatabaseID(),
				Name:       "Alpha DB",
				Notes:      "Production East Primary",
				Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: firstPath}},
				ReadOnly:   true,
			},
		},
	}))
	second := support.Result[protocol.DatabaseProfile](t, w.Do(protocol.Command{
		Kind: "save_database",
		Data: protocol.CommandSaveDatabasePayload{
			Profile: protocol.DatabaseProfile{
				ID:         protocol.NewDatabaseID(),
				Name:       "Beta DB",
				Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: secondPath}},
				ReadOnly:   true,
			},
		},
	}))

	w.clickRail("Databases")
	w.Await("connected group empty state and database notes did not render", func() bool {
		return w.Tester.HasText("Connected") &&
			w.Tester.HasText("No active connections") &&
			w.Tester.HasText("Production East Primary")
	})

	alphaRow := w.control(ui.RoleButton, first.Name)
	betaRow := w.control(ui.RoleButton, second.Name)
	if alphaRow.Bounds.H != betaRow.Bounds.H || alphaRow.Bounds.H > 32 {
		t.Fatalf("database row with notes should stay single-line: alpha.H=%.1f beta.H=%.1f", alphaRow.Bounds.H, betaRow.Bounds.H)
	}

	// Open Alpha DB and verify it appears under Connected group.
	w.doubleClickByName(first.Name)
	w.Await("connected database did not replace empty connected hint", func() bool {
		return !w.Tester.HasText("No active connections") &&
			w.Tester.HasText(first.Name)
	})

	// Disconnect via context menu on the sidebar row and verify Connected empty state returns.
	var sidebarRow ui.AccessInfo
	w.Await("connected database sidebar row did not render", func() bool {
		for _, item := range w.Tester.AccessAll() {
			if item.Role == ui.RoleButton && item.Name == first.Name && item.Description == "Production East Primary" && visible(item) {
				sidebarRow = item
				return true
			}
		}
		return false
	})
	row := sidebarRow.Bounds
	w.Tester.RightClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	w.Await("connected database context menu did not offer Disconnect", func() bool {
		return slices.Contains(w.Tester.Menu(), "Disconnect")
	})
	if err := w.Tester.ChooseMenuItem("Disconnect"); err != nil {
		t.Fatal(err)
	}
	w.Await("disconnecting database did not restore empty connected hint", func() bool {
		return w.Tester.HasText("No active connections")
	})

	// Toggle search bar and filter by note text.
	w.Click(w.control(ui.RoleButton, "Search databases"))
	w.Await("search input did not open", func() bool {
		return w.has(ui.RoleTextField, "Search databases")
	})
	w.Click(w.control(ui.RoleTextField, "Search databases"))
	w.Tester.Type("East Primary")
	w.Await("search did not filter databases by notes", func() bool {
		return w.Tester.HasText(first.Name) && !w.Tester.HasText(second.Name)
	})
	w.Tester.Type(" unmatched")
	w.Await("a search miss should only show the search hint", func() bool {
		return w.Tester.HasText("No matching databases") && !w.Tester.HasText("No active connections")
	})

	// Collapse search and verify all databases reappear.
	w.Click(w.control(ui.RoleButton, "Search databases"))
	w.Await("collapsing search did not restore all databases", func() bool {
		return !w.has(ui.RoleTextField, "Search databases") &&
			w.Tester.HasText(second.Name)
	})
}
