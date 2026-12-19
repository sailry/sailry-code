//go:build mygo1

package desktop

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDatabaseRetainedWorkspace(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	p := protocol.DatabaseProfile{ID: protocol.NewDatabaseID(), Name: "Testing", ReadOnly: true, Connection: protocol.DatabaseConnection{Kind: "sqlite", Data: protocol.DatabaseConnectionSqlitePayload{Path: "/tmp/db.sqlite"}}}
	w.profiles = []protocol.DatabaseProfile{p}
	w.opened = p.ID
	w.catalog = newDBCatalog(p)
	w.catalog.names = []string{"main"}
	w.catalog.tables["main"] = []protocol.DatabaseTable{{Schema: "main", Name: "retained_table"}}
	w.catalog.setExpanded("main", true)
	w.changed(changeProfiles | changeConnection)
	cat := i18n.New(workspaceLocales)
	mounts := 0
	ready := ui.NewSignal(false)
	tt := ui.NewTesterWith(func() {
		ui.Show(ready, func() {
			c := ui.Current()
			mounts++
			i18n.Bind(c, cat)
			theme.Apply(c, "", theme.Light)
			ui.Row().Style(s.Size(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(300), s.Height(s.Fill)).Children(func() { w.sidebar.render(c) })
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() { w.render(c) })
			})
		})
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	tt.SetLocale("en")
	ready.Set(true)
	tt.Frame()
	click := func(name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatalf("click %s: %v, texts: %q", name, err, tt.Texts())
		}
		tt.Advance(time.Second)
	}
	if _, ok := tt.AccessByRole(ui.RoleTreeItem, "retained_table"); !ok {
		t.Fatalf("missing retained table: %q", tt.Texts())
	}
	click("main")
	if w.catalog.isExpanded("main") || tt.HasText("retained_table") {
		t.Fatal("catalog did not collapse")
	}
	click("main")
	if !w.catalog.isExpanded("main") || !tt.HasText("retained_table") {
		t.Fatal("catalog did not expand")
	}
	click("Search databases")
	input, ok := tt.AccessByRole(ui.RoleTextField, "Search databases")
	if !ok {
		t.Fatal("search did not open")
	}
	tt.ClickAt(ui.Point{X: input.Bounds.X + 12, Y: input.Bounds.Y + input.Bounds.H/2})
	tt.Type("Test")
	tt.Type(" missing")
	if !tt.Focused("Search databases") || !tt.HasText("No matching databases") {
		t.Fatalf("filter replaced its own field: %q", tt.Texts())
	}
	click("Search databases")
	click("New query")
	click("Code editor")
	tt.Type("SELECT 1")
	if w.sqlDraft != "SELECT 1" {
		t.Fatalf("SQL draft = %q", w.sqlDraft)
	}
	w.logs = []*queryLogEntry{{id: "1", sql: "SELECT 0"}}
	w.result = &protocol.DatabaseResultSet{Columns: []string{"col"}, Rows: [][]protocol.DatabaseValue{{{Kind: "text", Data: "updated row"}}}}
	w.epoch++
	w.changed(changeResults | changeHistory)
	tt.Frame()
	if !tt.Focused("Code editor") || w.sqlDraft != "SELECT 1" {
		t.Fatal("applying data replaced SQL input")
	}
	click("Cancel")
	click("History")
	if !tt.HasText("updated row") || !tt.HasText("SELECT 0") {
		t.Fatalf("missing result or history: %q", tt.Texts())
	}
	w.logs[0].hasElapsed = true
	w.logs[0].elapsedSec = 1.25
	w.changed(changeHistory)
	tt.Frame()
	if !tt.HasText("1.25s") {
		t.Fatal("completion did not update the retained history cell")
	}
	click("Connect database")
	click("Name")
	tt.Type("new draft")
	click("MySQL")
	if password, ok := tt.AccessByRole(ui.RoleTextField, "Password"); !ok || !password.Password {
		t.Fatalf("password not protected: %+v", password)
	}
	click("SQLite")
	click("Global sharing")
	if ed := w.editor; ed == nil || ed.name != "new draft" || ed.engine != "sqlite" || ed.sharingScope != "global" {
		t.Fatal("field change lost editor state")
	}
	click("Cancel")
	w.closeOpenedTab()
	tt.Frame()
	if !tt.HasText("Open a database connection") || tt.HasText("updated row") || w.slots().Details != nil {
		t.Fatal("closing the tab left a stale connection mounted")
	}
	if mounts != 1 || w.editor != nil {
		t.Fatalf("mounts=%d, editor still open=%v", mounts, w.editor != nil)
	}
}
