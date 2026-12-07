package desktop_test

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	support "github.com/sailry/sailry-code/internal/testsupport/desktop"
	databases "github.com/sailry/sailry-code/modules/code/databases/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	nativeprotocol "github.com/sailry/sailry-harness/sdk/native/protocol"
	"github.com/sailry/sailry-harness/sdk/sdktest/protocol"
)

const sidebarFixtureNote = "Saved sidebar fixture"

func saveSidebarFixture(w *databaseWindow, name, folder, path string) protocol.DatabaseProfile {
	w.T.Helper()
	return saveSidebarProfile(w, protocol.DatabaseProfile{
		Name: name, Folder: folder,
		Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: path}},
	})
}

func saveSidebarProfile(w *databaseWindow, p protocol.DatabaseProfile) protocol.DatabaseProfile {
	w.T.Helper()
	if p.ID == (protocol.DatabaseID{}) {
		p.ID = protocol.NewDatabaseID()
	}
	p.Notes, p.ReadOnly = sidebarFixtureNote, true
	return support.Result[protocol.DatabaseProfile](w.T, w.Do(protocol.Command{Kind: "save_database", Data: protocol.CommandSaveDatabasePayload{
		Profile: p, ExpectedRevision: p.Revision,
	}}))
}

func sidebarFixtureRows(w *databaseWindow, name string) []ui.AccessInfo {
	var rows []ui.AccessInfo
	for _, a := range w.Tester.AccessAll() {
		if a.Role == ui.RoleButton && a.Name == name && a.Description == sidebarFixtureNote && visible(a) {
			rows = append(rows, a)
		}
	}
	slices.SortFunc(rows, func(a, b ui.AccessInfo) int { return cmp.Compare(a.Bounds.Y, b.Bounds.Y) })
	return rows
}

func clickSidebarFixture(w *databaseWindow, name string, occurrence int, mods ui.Modifiers) {
	w.T.Helper()
	var bounds ui.Rect
	w.Await("missing sidebar row for "+name, func() bool {
		rows := sidebarFixtureRows(w, name)
		if len(rows) <= occurrence {
			return false
		}
		bounds = rows[occurrence].Bounds
		return true
	})
	w.Tester.ClickAtWith(mods, bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
}

func assertSidebarSelection(w *databaseWindow, count int, names ...string) {
	w.T.Helper()
	w.Await(fmt.Sprintf("sidebar did not select %v (%d removable)", names, count), func() bool {
		var selected []string
		for _, a := range w.Tester.AccessAll() {
			if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, "Remove selected") && visible(a) {
				return false
			}
			if a.Role == ui.RoleButton && a.Description == sidebarFixtureNote && (a.Selected || a.Checked) && visible(a) {
				selected = append(selected, a.Name)
			}
		}
		return slices.Equal(selected, names)
	})
}

func TestCodeDatabaseSidebarSelectionGestures(t *testing.T) {
	_, path := sqliteFixture(t)
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))
	first := saveSidebarFixture(w, "Alpha sidebar", "A folder", path)
	middle := saveSidebarFixture(w, "Beta sidebar", "B folder", path)
	last := saveSidebarFixture(w, "Gamma sidebar", "C folder", path)
	w.clickRail("Databases")
	assertSidebarSelection(w, 0)

	clickSidebarFixture(w, first.Name, 0, 0)
	assertSidebarSelection(w, 1, first.Name)
	clickSidebarFixture(w, last.Name, 0, ui.Cmd)
	assertSidebarSelection(w, 2, first.Name, last.Name)
	clickSidebarFixture(w, last.Name, 0, ui.Cmd)
	assertSidebarSelection(w, 1, first.Name)

	clickSidebarFixture(w, first.Name, 0, 0)
	w.Click(w.control(ui.RoleDisclosure, middle.Folder))
	w.Await("middle folder did not collapse", func() bool { return len(sidebarFixtureRows(w, middle.Name)) == 0 })
	clickSidebarFixture(w, last.Name, 0, ui.Shift)
	clickSidebarFixture(w, last.Name, 0, ui.Shift)
	assertSidebarSelection(w, 2, first.Name, last.Name)

	w.Tester.Advance(time.Second)
	clickSidebarFixture(w, last.Name, 0, ui.Cmd)
	clickSidebarFixture(w, last.Name, 0, ui.Cmd)
	assertSidebarSelection(w, 2, first.Name, last.Name)
	if !w.Tester.HasText("No active connections") || len(w.operations) != 0 {
		t.Fatal("modifier gestures opened a database connection")
	}

	w.Tester.Advance(time.Second)
	w.doubleClickByName(last.Name)
	w.Await("ordinary double-click did not open the selected profile", func() bool {
		return !w.Tester.HasText("No active connections") && len(sidebarFixtureRows(w, last.Name)) == 2
	})
}

func TestCodeDatabaseSidebarRemovesVisibleLocalProfiles(t *testing.T) {
	db, path := sqliteFixture(t)
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))
	first := saveSidebarFixture(w, "Alpha sidebar", "A folder", path)
	hidden := saveSidebarFixture(w, "Hidden sidebar", "B folder", path)
	remoteNode := nativeprotocol.NodeID{99}
	referencedPath := filepath.Join(t.TempDir(), "not-on-this-node.db")
	last := saveSidebarProfile(w, protocol.DatabaseProfile{
		Name: "Gamma sidebar", Folder: "C folder",
		Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: referencedPath}},
		Location:   &nativeprotocol.HostPath{Node: remoteNode, Path: referencedPath},
	})
	// ConfigurationOrigin is not directly exported by the SDK. Decode the same
	// wire shape as a saved read-only replica, with no SQLite file location.
	body, err := json.Marshal(map[string]any{
		"id": protocol.NewDatabaseID(), "revision": 0, "name": "Mirrored sidebar", "folder": "D folder", "read_only": true,
		"source": map[string]any{"node": remoteNode, "revision": 7},
		"connection": protocol.DatabaseConnection{Kind: "network", Data: protocol.DatabaseConnectionNetworkPayload{
			Engine: "postgres", Host: "fixture.invalid", Port: 5432, Database: "fixture", Username: "fixture-user", Tls: "disable",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var mirrored protocol.DatabaseProfile
	if err := json.Unmarshal(body, &mirrored); err != nil {
		t.Fatal(err)
	}
	mirrored = saveSidebarProfile(w, mirrored)
	if mirrored.Source == nil || mirrored.Location != nil || last.Location == nil || last.Location.Node != remoteNode || last.Source != nil {
		t.Fatal("fixture did not preserve the distinction between a replica and a local profile targeting another Node")
	}
	w.clickRail("Databases")
	w.doubleClickByName(first.Name)
	w.Await("only the isolated opened profile should browse", func() bool {
		select {
		case op := <-w.operations:
			if op.name != first.Name || op.kind != "catalog" || op.err != nil {
				t.Fatalf("unexpected database operation: %+v", op)
			}
			return true
		default:
			return false
		}
	})

	// Select both visible occurrences of Alpha using their actual row positions.
	clickSidebarFixture(w, first.Name, 0, 0)
	clickSidebarFixture(w, first.Name, 1, ui.Shift)
	assertSidebarSelection(w, 1, first.Name, first.Name)
	clickSidebarFixture(w, hidden.Name, 0, ui.Cmd)
	clickSidebarFixture(w, last.Name, 0, ui.Cmd)
	clickSidebarFixture(w, mirrored.Name, 0, ui.Cmd)
	assertSidebarSelection(w, 3, first.Name, first.Name, hidden.Name, last.Name, mirrored.Name)
	w.Click(w.control(ui.RoleDisclosure, hidden.Folder))
	assertSidebarSelection(w, 2, first.Name, first.Name, last.Name, mirrored.Name)

	w.Click(w.control(ui.RoleButton, "Search databases"))
	w.Click(w.control(ui.RoleTextField, "Search databases"))
	w.Tester.Type(first.Name)
	assertSidebarSelection(w, 1, first.Name, first.Name)
	w.Click(w.control(ui.RoleButton, "Search databases"))
	assertSidebarSelection(w, 2, first.Name, first.Name, last.Name, mirrored.Name)

	openConfirmation := func() {
		rows := sidebarFixtureRows(w, last.Name)
		if len(rows) == 0 {
			t.Fatalf("missing visible sidebar row for %s", last.Name)
		}
		b := rows[0].Bounds
		w.Tester.RightClickAt(b.X+b.W/2, b.Y+b.H/2)
		if err := w.Tester.ChooseMenuItem("Remove selected (2)"); err != nil {
			t.Fatalf("choose Remove selected (2): %v", err)
		}
		w.Await("confirmation did not show only the two saved local profiles", func() bool {
			dialog, ok := w.Tester.AccessByRole(ui.RoleDialog, "")
			if !ok || !w.Tester.HasText("Selected connections: 2. This only removes saved settings on this device.") || !w.Tester.HasText(referencedPath) {
				return false
			}
			var names []string
			for _, a := range w.Tester.AccessAll() {
				b, d := a.Bounds, dialog.Bounds
				if a.Role == ui.RoleText && visible(a) && b.X >= d.X && b.X+b.W <= d.X+d.W && b.Y >= d.Y && b.Y+b.H <= d.Y+d.H &&
					slices.Contains([]string{first.Name, hidden.Name, last.Name, mirrored.Name}, a.Name) {
					names = append(names, a.Name)
				}
			}
			return slices.Equal(names, []string{first.Name, last.Name})
		})
	}
	before := w.profiles()
	openConfirmation()
	w.Click(w.control(ui.RoleButton, "Cancel"))
	assertSidebarSelection(w, 2, first.Name, first.Name, last.Name, mirrored.Name)
	if kept := w.profiles(); !slices.EqualFunc(kept, before, func(a, b protocol.DatabaseProfile) bool {
		return a.ID == b.ID && a.Revision == b.Revision
	}) {
		t.Fatalf("cancel changed saved profiles: %+v", kept)
	}

	openConfirmation()
	w.Click(w.control(ui.RoleButton, "Remove saved connections"))
	w.Await("removed profiles did not disappear from the sidebar", func() bool {
		return w.Tester.HasText("No active connections") && len(sidebarFixtureRows(w, first.Name)) == 0 && len(sidebarFixtureRows(w, last.Name)) == 0
	})
	assertSidebarSelection(w, 0, mirrored.Name)
	kept := w.profiles()
	if len(kept) != 2 || !slices.ContainsFunc(kept, func(p protocol.DatabaseProfile) bool {
		return p.ID == mirrored.ID && p.Revision == mirrored.Revision && p.Source != nil
	}) ||
		!slices.ContainsFunc(kept, func(p protocol.DatabaseProfile) bool { return p.ID == hidden.ID && p.Revision == hidden.Revision }) {
		t.Fatalf("removed profiles outside the confirmation: %+v", kept)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fixture database file was not preserved: %v", err)
	}
	var value string
	if err := db.QueryRow("SELECT label FROM fixture_rows").Scan(&value); err != nil || value != "sqlite-actual-row" {
		t.Fatalf("fixture data changed after removing saved connections: %q (%v)", value, err)
	}
	if len(w.operations) != 0 {
		t.Fatal("removing saved configurations triggered a database operation")
	}
}

func TestCodeDatabaseSidebarRemovalSnapshot(t *testing.T) {
	_, path := sqliteFixture(t)
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))
	profiles := make(map[string]protocol.DatabaseProfile)
	for i := range 8 {
		name := fmt.Sprintf("Sidebar batch %02d", i)
		profiles[name] = saveSidebarFixture(w, name, "", path)
	}
	w.clickRail("Databases")
	var names []string
	w.Await("batch fixture did not finish loading", func() bool {
		names = names[:0]
		for _, a := range w.Tester.AccessAll() {
			if a.Role == ui.RoleButton && a.Description == sidebarFixtureNote && visible(a) {
				names = append(names, a.Name)
			}
		}
		return len(names) == len(profiles)
	})
	clickSidebarFixture(w, names[0], 0, 0)
	clickSidebarFixture(w, names[len(names)-1], 0, ui.Shift)
	assertSidebarSelection(w, len(names), names...)
	rows := sidebarFixtureRows(w, names[0])
	if len(rows) == 0 {
		t.Fatalf("missing visible sidebar row for %s", names[0])
	}
	b := rows[0].Bounds
	w.Tester.RightClickAt(b.X+b.W/2, b.Y+b.H/2)
	if err := w.Tester.ChooseMenuItem("Remove selected (8)"); err != nil {
		t.Fatalf("choose Remove selected (8): %v", err)
	}

	modalText := func(name string) (ui.AccessInfo, bool) {
		dialog, ok := w.Tester.AccessByRole(ui.RoleDialog, "")
		if !ok {
			return ui.AccessInfo{}, false
		}
		for _, item := range w.Tester.AccessAll() {
			b, d := item.Bounds, dialog.Bounds
			if item.Role == ui.RoleText && item.Name == name && visible(item) && b.X >= d.X && b.X+b.W <= d.X+d.W && b.Y >= d.Y && b.Y+b.H <= d.Y+d.H {
				return item, true
			}
		}
		return ui.AccessInfo{}, false
	}
	var top ui.AccessInfo
	w.Await("first removal target did not render", func() bool {
		var ok bool
		top, ok = modalText(names[0])
		return ok
	})
	if _, ok := modalText(names[len(names)-1]); ok {
		t.Fatal("long confirmation did not clip its scrollable target list")
	}
	w.Tester.Scroll(top.Bounds.X+top.Bounds.W/2, top.Bounds.Y+top.Bounds.H/2, 0, 360)
	w.Await("last removal target did not scroll into view", func() bool {
		_, ok := modalText(names[len(names)-1])
		return ok
	})

	changed := profiles[names[1]]
	changed.Name = "Renamed since opening confirmation"
	changed = saveSidebarProfile(w, changed)
	w.Click(w.control(ui.RoleButton, "Remove saved connections"))
	w.Await("a conflicting revision was not reported and reloaded", func() bool {
		return w.Tester.HasText("Connection changed, open it again") && len(sidebarFixtureRows(w, names[0])) == 0
	})
	kept := w.profiles()
	if len(kept) != len(names)-1 || !slices.ContainsFunc(kept, func(p protocol.DatabaseProfile) bool {
		return p.ID == changed.ID && p.Revision == changed.Revision && p.Name == changed.Name
	}) {
		t.Fatalf("the batch did not stop at the revision conflict: %+v", kept)
	}
}

func TestCodeDatabaseSidebarContextMenuFollowsMultiSelection(t *testing.T) {
	_, path := sqliteFixture(t)
	w := openRecordedWorkspace(t, native.Assemble(databases.Register))
	first := saveSidebarFixture(w, "Alpha ctx", "A folder", path)
	second := saveSidebarFixture(w, "Beta ctx", "B folder", path)
	third := saveSidebarFixture(w, "Gamma ctx", "", path)
	w.clickRail("Databases")

	clickSidebarFixture(w, first.Name, 0, 0)
	clickSidebarFixture(w, second.Name, 0, ui.Cmd)
	assertSidebarSelection(w, 2, first.Name, second.Name)

	// Right-click a selected row: should keep both selected and offer batch removal.
	secondRow := sidebarFixtureRows(w, second.Name)[0].Bounds
	w.Tester.RightClickAt(secondRow.X+secondRow.W/2, secondRow.Y+secondRow.H/2)
	w.Await("batch context menu did not open for multi-selected databases", func() bool {
		menu := w.Tester.Menu()
		return slices.Contains(menu, "Remove selected (2)") && slices.Contains(menu, "Move to folder") && !slices.Contains(menu, "Test connection")
	})
	if err := w.Tester.ChooseMenuItem("Remove selected (2)"); err != nil {
		t.Fatalf("choose Remove selected (2): %v", err)
	}
	w.Await("batch confirmation dialog did not open from context menu", func() bool {
		return w.Tester.HasText("Selected connections: 2. This only removes saved settings on this device.")
	})
	w.Click(w.control(ui.RoleButton, "Cancel"))
	assertSidebarSelection(w, 2, first.Name, second.Name)

	// Batch move via submenu on multi-selected row.
	secondRow = sidebarFixtureRows(w, second.Name)[0].Bounds
	w.Tester.RightClickAt(secondRow.X+secondRow.W/2, secondRow.Y+secondRow.H/2)
	w.Await("batch context menu did not reopen for move", func() bool {
		return slices.Contains(w.Tester.Menu(), "Move to folder")
	})
	if err := w.Tester.ChooseMenuItem("Move to folder", "B folder"); err != nil {
		t.Fatalf("choose Move to folder -> B folder: %v", err)
	}
	w.Await("batch move did not update first profile folder", func() bool {
		for _, p := range w.profiles() {
			if p.ID == first.ID {
				return p.Folder == "B folder"
			}
		}
		return false
	})

	// Right-click an unselected row: replaces selection with only that row and opens single-item menu.
	thirdRow := sidebarFixtureRows(w, third.Name)[0].Bounds
	w.Tester.RightClickAt(thirdRow.X+thirdRow.W/2, thirdRow.Y+thirdRow.H/2)
	w.Await("single-item context menu did not open for unselected database", func() bool {
		menu := w.Tester.Menu()
		return slices.Contains(menu, "Test connection") && slices.Contains(menu, "Delete")
	})
	assertSidebarSelection(w, 1, third.Name)
}
