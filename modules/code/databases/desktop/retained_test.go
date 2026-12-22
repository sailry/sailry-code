package desktop

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/desktop/view"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestDatabaseSidebarKeepsMatchingSearchResults(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	w.profileRows.Set([]protocol.DatabaseProfile{{ID: protocol.NewDatabaseID(), Name: "Alpha"}})
	w.sidebar.searchOpen.Set(true)
	w.sidebar.searchQuery.Set("a")
	cat := i18n.New(workspaceLocales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		w.sidebar.render(c)
	}, 320, 640)
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	tt.Frame()
	if !tt.HasText("Alpha") {
		t.Fatal("missing search result")
	}
	before := len(tt.Remakes())
	for _, query := range []string{"al", "alp", "ALPHA"} {
		w.sidebar.searchQuery.Set(query)
		tt.Frame()
	}
	for _, r := range tt.Remakes()[before:] {
		if r.Remade() && strings.Contains(r.At, "/databases/desktop/sidebar_view.go:") {
			t.Fatalf("same search results replaced: %+v", r)
		}
	}
	w.sidebar.searchQuery.Set("beta")
	tt.Frame()
	if tt.HasText("Alpha") || !tt.HasText(cat.In("en", "db_sidebar_search_empty")) {
		t.Fatal("stale search results")
	}
}

func CheckDatabaseSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	for kind, sites := range map[string][]string{
		"untracked read": tt.Untracked(), "owned write": tt.OwnedWrites(),
		"store write": tt.StoreWrites(), "static effect": tt.StaticEffects(),
		"disposed memo": tt.DisposedMemos(),
	} {
		if len(sites) > 0 {
			t.Errorf("%s (%d), first at %s", kind, len(sites), sites[0])
		}
	}
}

func TestDatabaseConfirmationUsesCurrentLocaleAndOriginalTarget(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	cat := i18n.New(workspaceLocales)
	visible := ui.NewSignal(true)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Show(visible, func() { w.renderConfirmDialog(c) })
	}, 800, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	target := protocol.DatabaseProfile{ID: protocol.DatabaseID{1}, Name: "Fixture"}
	w.confirmRemoveProfile(target)
	tt.Frame()
	if !tt.HasText(cat.In("en", "db_remove_confirm", "name", target.Name)) {
		t.Fatal(tt.Texts())
	}
	visible.Set(false)
	tt.Frame()
	target.Name = "Later selection"
	tt.SetLocale("zh-CN")
	visible.Set(true)
	tt.Frame()
	if !tt.HasText(cat.In("zh-CN", "db_remove_confirm", "name", "Fixture")) || !tt.HasText(cat.In("zh-CN", "db_delete")) {
		t.Fatal(tt.Texts())
	}
	if err := tt.Click(cat.In("zh-CN", "db_cancel")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if w.confirmation != nil || w.confirmOpen {
		t.Fatal("cancel did not dismiss confirmation")
	}
}

func TestDatabaseWorkspaceEntryDoesNotRepublish(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	// Even an equal-value Set is a write. Count comparisons so an initial
	// publish cannot go unnoticed just because the landing page stays empty.
	writes := 0
	w.operation = ui.NewSignalFunc(operationState{}, func(a, b operationState) bool {
		writes++
		return a == b
	})
	cat := i18n.New(workspaceLocales)
	visible := ui.NewSignal(false)
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Show(visible, func() { w.render(c) })
	}, 800, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	visible.Set(true)
	tt.Frame()
	if !tt.HasText("Open a database connection") || writes != 0 {
		t.Fatalf("expected a read-only landing page, writes=%d, texts=%q", writes, tt.Texts())
	}
	visible.Set(false)
	tt.Frame()
	w.pending = &pendingOp{commandKind: "query_database", unknown: true}
	w.changed(changePending)
	published := writes
	visible.Set(true)
	tt.Frame()
	if !tt.HasText(cat.In("en", "db_check_result")) || published == 0 || writes != published {
		t.Fatalf("unexpected pending writes: before re-entry=%d, after=%d, texts=%q", published, writes, tt.Texts())
	}
}

func TestCatalogScrollToLastDatabase(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	w.catalog = newDBCatalog(protocol.DatabaseProfile{})
	for i := range 30 {
		w.catalog.names = append(w.catalog.names, fmt.Sprintf("schema%d", i))
	}
	w.catalog.tables["schema29"] = []protocol.DatabaseTable{{Name: "tail"}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, i18n.New(workspaceLocales))
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(s.Width(300), s.Height(200)).Children(func() { w.renderCatalog(c) })
	}, 300, 260)
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.Frame()
	img := tt.Image()
	for y := 205; y < 250; y++ {
		for x := 10; x < 150; x++ {
			if img.RGBAAt(x, y) != img.RGBAAt(0, y) {
				t.Fatalf("catalog painted outside the viewport at %d,%d", x, y)
			}
		}
	}
	tt.Scroll(ui.Point{X: 120, Y: 100}, 0, 1000)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	last, ok := tt.AccessByRole(ui.RoleTreeItem, "schema29")
	b := last.Bounds
	if !ok || b.Y < 0 || b.H != 28 || b.Y+b.H > 200 {
		t.Fatalf("last database is not visible: %v", b)
	}
	tt.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	if !w.catalog.isExpanded("schema29") {
		t.Fatal("click did not expand the last database")
	}
}

func TestCatalogRefreshKeepsSelectedObject(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	cat := newDBCatalog(protocol.DatabaseProfile{})
	w.catalog = cat
	cat.names = []string{"shop"}
	cat.setExpanded("shop", true)
	users := protocol.DatabaseTable{Schema: "public", Name: "users"}
	orders := protocol.DatabaseTable{Schema: "public", Name: "orders"}
	cat.tables["shop"] = []protocol.DatabaseTable{orders, users}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, i18n.New(workspaceLocales))
		theme.Apply(c, "", theme.Light)
		w.renderCatalog(c)
	}, 360, 380)
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.Frame()
	row, ok := tt.AccessByRole(ui.RoleTreeItem, "public.users")
	if !ok {
		t.Fatalf("missing table: %v", tt.Texts())
	}
	tt.ClickAt(row.Bounds.Center())
	tt.Frame()
	check := func(name string, selected bool) {
		t.Helper()
		row, ok := tt.AccessByRole(ui.RoleTreeItem, name)
		if !ok || row.Selected != selected {
			t.Fatalf("%s: selected=%t, want %t; %v", name, row.Selected, selected, tt.Texts())
		}
	}
	check("public.users", true)
	cat.applyCatalog(protocol.DatabaseCatalog{Kind: "databases", Data: []string{"new", "shop"}}, false)
	refresh := func(tables ...protocol.DatabaseTable) {
		cat.applyCatalog(protocol.DatabaseCatalog{Kind: "tables", Data: protocol.DatabaseCatalogTablesPayload{Database: "shop", Tables: tables}}, false)
		w.changed(changeCatalog)
		tt.Frame()
	}
	refresh(protocol.DatabaseTable{Schema: "other", Name: "users"}, orders, users)
	check("public.users", true)
	check("public.orders", false)
	check("other.users", false)
	refresh(orders)
	refresh(orders, users)
	check("public.users", false)
	check("public.orders", false)
}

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
	var c *ui.Context
	tt := ui.NewTesterWith(func() {
		c = ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Show(ready, func() {
			mounts++
			ui.Row().Style(s.Size(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(300), s.Height(s.Fill)).Children(func() { w.sidebar.render(c) })
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() { w.render(c) })
			})
		})
	}, 1200, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, ReduceTransparency: true}})
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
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
	p.Name = "Testing refreshed"
	w.profiles = []protocol.DatabaseProfile{p}
	w.changed(changeProfiles | changeConnection)
	tt.Frame()
	if !tt.Focused("Search databases") || !tt.HasText("No matching databases") || w.tabName.Peek() != p.Name {
		t.Fatalf("filter replaced its own field: %q", tt.Texts())
	}
	click("Search databases")
	click("New query")
	click("Code editor")
	tt.Type("SELECT")
	for _, mode := range []theme.Mode{theme.Dark, theme.Light} {
		theme.Apply(c, "", mode)
		tt.Frame()
		if !tt.Focused("Code editor") || w.sqlDraft != "SELECT" {
			t.Fatalf("theme %v replaced SQL input: %q", mode, w.sqlDraft)
		}
	}
	tt.Type(" 1")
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
	w.resultsTable.selected.Set("1:0")
	w.resultsTable.selection.Replace("1:0")
	w.historyTable.selected.Set("1")
	w.historyTable.selection.Replace("1")
	ready.Set(false)
	tt.Frame()
	w.result = &protocol.DatabaseResultSet{Columns: []string{"col"}, Rows: [][]protocol.DatabaseValue{{{Kind: "text", Data: "background row"}}}}
	w.epoch++
	w.logs = append(w.logs, &queryLogEntry{id: "2", sql: "SELECT 2"})
	w.changed(changeResults | changeHistory)
	if w.resultsTable.selected.Peek() != "" || len(w.resultsTable.selection.PeekKeys()) != 0 {
		t.Fatal("new result inherited the previous query selection")
	}
	ready.Set(true)
	tt.Frame()
	if !tt.HasText("background row") || !tt.HasText("SELECT 2") || !tt.HasText("1.25s") || w.historyTable.selected.Peek() != "1" || !w.historyTable.selection.PeekHas("1") {
		t.Fatalf("re-entry lost a background update or history selection: %q", tt.Texts())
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
	if !tt.HasText("Open a database connection") || tt.HasText("background row") || w.slots().Details != nil {
		t.Fatal("closing the tab left a stale connection mounted")
	}
	if mounts != 2 || w.editor != nil {
		t.Fatalf("mounts=%d, editor still open=%v", mounts, w.editor != nil)
	}
}

func TestDatabaseHeaderFollowsCurrentWorkspace(t *testing.T) {
	w := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer w.close()
	other := newWorkspace(t.Context(), func() bool { return true }, view.Services{})
	defer other.close()
	w.profiles = []protocol.DatabaseProfile{{ID: protocol.DatabaseID{1}, Name: "First DB"}, {ID: protocol.DatabaseID{2}, Name: "Next DB"}}
	w.connected, w.opened = true, w.profiles[0].ID
	w.publish(changeConnection | changePending)
	slots := w.slots()
	if slots.HeaderKey == "" || slots.HeaderKey == other.slots().HeaderKey {
		t.Fatal("missing per-workspace header identity")
	}
	cat := i18n.New(workspaceLocales)
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Dynamic(func() {
			ui.Row().Children(func() { slots.Title(c); slots.Tabs(c); slots.Header(c) })
		})
	}, 800, 100)
	defer tt.Close()
	defer CheckDatabaseSignals(t, tt)
	tt.SetLocale("en")
	check := func(label string, locked bool) {
		t.Helper()
		tt.Frame()
		button, ok := tt.AccessByRole(ui.RoleButton, cat.In("en", "db_refresh"))
		if !ok || button.Disabled != locked || !tt.HasText(label) || slots.HeaderKey != w.slots().HeaderKey {
			t.Fatalf("stale database header: found=%t disabled=%t want=%t texts=%v", ok, button.Disabled, locked, tt.Texts())
		}
	}
	check("First DB", false)
	w.connected, w.opened = false, w.profiles[1].ID
	w.publish(changeConnection | changePending)
	check("Next DB", true)
	tt.SetLocale("zh-CN")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, cat.In("zh-CN", "db_refresh")); !ok {
		t.Fatalf("stale localized header: %v", tt.Texts())
	}
}
