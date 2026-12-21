package desktop

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestSSHSidebarSelectionGestures(t *testing.T) {
	s := newSSHSidebar()
	s.folderOpen("Closed").Set(false)
	alpha, beta, hidden, zulu := protocol.SshID{1}, protocol.SshID{2}, protocol.SshID{3}, protocol.SshID{5}
	var replica protocol.SshProfile
	err := json.Unmarshal([]byte(`{
		"id": "04000000-0000-0000-0000-000000000000", "name": "Replica", "folder": "Lab", "revision": 1,
		"host": "example.invalid", "port": 22, "username": "fixture", "authentication": "password",
		"source": {"node": [1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0], "revision": 1}
	}`), &replica)
	if err != nil || replica.Source == nil {
		t.Fatalf("decode replica fixture: %v", err)
	}
	profiles := []protocol.SshProfile{
		{ID: alpha, Name: "Alpha", Folder: "Lab"},
		{ID: beta, Name: "Beta", Folder: "Lab"},
		{ID: hidden, Name: "Hidden", Folder: "Closed"},
		replica,
		{ID: zulu, Name: "Zulu"},
	}
	connected := map[protocol.SshID]bool{alpha: true, beta: true}
	var opened, focused, removed []protocol.SshID
	cb := sshSidebarCallbacks{
		Open:           func(_ *ui.Context, id protocol.SshID) { opened = append(opened, id) },
		FocusConnected: func(_ *ui.Context, id protocol.SshID) { focused = append(focused, id) },
		Remove:         func(_ *ui.Context, id protocol.SshID) { removed = []protocol.SshID{id} },
		RemoveSelected: func(_ *ui.Context, ids []protocol.SshID) { removed = slices.Clone(ids) },
	}
	cat := i18n.New(Locales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Light)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.render(c, profiles, connected, alpha, false, true, cb) })
	}, 300, 480, ui.TesterOptions{})
	defer tester.Close()
	tester.SetLocale("en")
	tester.Frame()

	control := func(role ui.AccessRole, name string, occurrence int) ui.AccessInfo {
		t.Helper()
		for _, row := range tester.AccessAll() {
			if row.Role == role && row.Name == name && !row.Offscreen && row.Bounds.H > 0 {
				if occurrence == 0 {
					return row
				}
				occurrence--
			}
		}
		t.Fatalf("missing visible control %q", name)
		return ui.AccessInfo{}
	}
	button := func(name string, occurrence int) ui.AccessInfo {
		return control(ui.RoleButton, name, occurrence)
	}
	click := func(row ui.AccessInfo, mods ui.Modifiers) {
		b := row.Bounds
		tester.HoldModifiers(mods)
		tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tester.HoldModifiers(0)
		tester.Frame()
	}

	// Explicit selection is independent of the active connection (Current).
	if _, exists := tester.AccessByRole(ui.RoleButton, "Remove selected (0)"); exists {
		t.Fatal("sidebar header should not render a permanent Remove selected button")
	}
	if button("Alpha", 0).Selected {
		t.Fatal("an active connection was treated as explicitly selected")
	}
	click(button("Beta", 0), 0)
	if !button("Beta", 0).Selected || !slices.Equal(focused, []protocol.SshID{beta}) || len(opened) != 0 {
		t.Fatalf("plain Connected click should select and focus without opening: focused=%v opened=%v", focused, opened)
	}
	click(button("Alpha", 0), ui.Cmd)
	if !button("Alpha", 0).Selected || !button("Beta", 0).Selected {
		t.Fatal("platform modifier should add one row without clearing the selection")
	}
	click(button("Alpha", 0), ui.Cmd)
	if button("Alpha", 0).Selected || !button("Beta", 0).Selected {
		t.Fatal("the second platform-modified click should toggle the same row off")
	}
	click(button("Beta", 0), 0)
	click(button("Beta", 1), ui.Shift)
	tester.HoldModifiers(ui.Shift)
	b := button("Beta", 1).Bounds.Center()
	tester.PressButton(b, 0, 2)
	tester.ReleaseButton(b, 0)
	tester.HoldModifiers(0)
	if button("Alpha", 0).Selected || !button("Alpha", 1).Selected || !button("Beta", 1).Selected {
		t.Fatal("Shift should range between the two actual Beta rows, not their shared profile ID")
	}
	if !slices.Equal(focused, []protocol.SshID{beta, beta}) || len(opened) != 0 {
		t.Fatalf("rapid modified clicks should not focus or open: focused=%v opened=%v", focused, opened)
	}
	click(button("Zulu", 0), ui.Shift)
	if !button("Replica", 0).Selected {
		t.Fatal("range should include the visible replica row, even though it cannot be removed")
	}
	zuluBounds := button("Zulu", 0).Bounds
	tester.RightClickAt(ui.Point{X: zuluBounds.X + zuluBounds.W/2, Y: zuluBounds.Y + zuluBounds.H/2})
	if err := tester.ChooseMenuItem("Delete"); err != nil {
		t.Fatalf("choose Delete: %v", err)
	}
	if want := []protocol.SshID{beta, alpha, zulu}; !slices.Equal(removed, want) {
		t.Fatalf("selected profiles = %v, want visible, distinct local profiles %v", removed, want)
	}

	search := cat.In("en", "ssh_sidebar_search")
	click(button(search, 0), 0)
	click(control(ui.RoleTextField, search, 0), 0)
	tester.Type("Zulu")
	tester.Frame()
	zuluBounds = button("Zulu", 0).Bounds
	tester.RightClickAt(ui.Point{X: zuluBounds.X + zuluBounds.W/2, Y: zuluBounds.Y + zuluBounds.H/2})
	tester.Frame()
	if slices.Contains(tester.Menu(), "Remove selected (3)") {
		t.Fatalf("search hid selected profiles, but menu still offered batch removal: %v", tester.Menu())
	}
	if err := tester.ChooseMenuItem(cat.In("en", "ssh_sidebar_delete")); err != nil {
		t.Fatalf("choose single delete for visible match: %v", err)
	}
	if !slices.Equal(removed, []protocol.SshID{zulu}) {
		t.Fatalf("search hid selected profiles, but offered to remove %v", removed)
	}

	s.selection.Clear()
	tester.Advance(time.Second)
	tester.Frame()
	zuluRow := button("Zulu", 0)
	click(zuluRow, 0)
	if got := button("Zulu", 0).Bounds; got != zuluRow.Bounds {
		t.Fatalf("showing the enabled removal action moved the clicked row: %v -> %v", zuluRow.Bounds, got)
	}
	tester.ClickCount(zuluRow.Bounds.Center(), 2)
	if !slices.Equal(opened, []protocol.SshID{zulu}) {
		t.Fatalf("ordinary double-click opened %v, want only Zulu", opened)
	}
}

func TestSSHSearchRangeOmitsCollapsedFolders(t *testing.T) {
	s := newSSHSidebar()
	s.searchQuery.Set("match")
	profiles := []protocol.SshProfile{
		{ID: protocol.SshID{1}, Name: "match1", Folder: "First"},
		{ID: protocol.SshID{2}, Name: "match2", Folder: "Middle"},
		{ID: protocol.SshID{5}, Name: "match5"},
	}
	var targets []protocol.SshID
	cb := sshSidebarCallbacks{RemoveSelected: func(_ *ui.Context, ids []protocol.SshID) { targets = ids }}
	tt := ui.NewTester(func() {
		c := ui.Current()
		i18n.Bind(c, i18n.New(Locales))
		theme.Apply(c, "", theme.Light)
		s.render(c, profiles, nil, protocol.SshID{}, false, true, cb)
	}, 320, 620)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	row := func(label string) ui.Point {
		t.Helper()
		for _, a := range tt.AccessAll() {
			if a.Name == label && !a.Offscreen {
				return a.Bounds.Center()
			}
		}
		t.Fatalf("missing %s: %v", label, tt.Texts())
		return ui.Point{}
	}
	tt.ClickAt(row("Middle"))
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if tt.HasText("match2") {
		t.Fatal("middle folder did not collapse")
	}
	tt.ClickAt(row("match1"))
	tt.Frame()
	tt.HoldModifiers(ui.Shift)
	tt.ClickAt(row("match5"))
	tt.HoldModifiers(0)
	tt.Frame()
	tt.RightClickAt(row("match5"))
	if err := tt.ChooseMenuItem("Delete"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(targets, []protocol.SshID{{1}, {5}}) {
		t.Fatalf("unexpected deletion targets: %v", targets)
	}
}

func TestSSHSidebarContextMenuFollowsMultiSelection(t *testing.T) {
	s := newSSHSidebar()
	alpha, beta, gamma := protocol.SshID{1}, protocol.SshID{2}, protocol.SshID{3}
	var replica protocol.SshProfile
	if err := json.Unmarshal([]byte(`{
		"id": "04000000-0000-0000-0000-000000000000", "name": "Replica", "folder": "Lab", "revision": 1,
		"host": "example.invalid", "port": 22, "username": "fixture", "authentication": "password",
		"source": {"node": [1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0], "revision": 1}
	}`), &replica); err != nil {
		t.Fatal(err)
	}
	profiles := []protocol.SshProfile{
		{ID: alpha, Name: "Alpha", Folder: "Lab"},
		{ID: beta, Name: "Beta", Folder: "Lab"},
		replica,
		{ID: gamma, Name: "Gamma"},
	}
	var removedSingle []protocol.SshID
	var removedBatch, movedBatch []protocol.SshID
	var movedFolder string
	cb := sshSidebarCallbacks{
		Remove: func(_ *ui.Context, id protocol.SshID) { removedSingle = append(removedSingle, id) },
		RemoveSelected: func(_ *ui.Context, ids []protocol.SshID) {
			removedBatch = slices.Clone(ids)
		},
		MoveSelected: func(_ *ui.Context, ids []protocol.SshID, folder string) {
			movedBatch = slices.Clone(ids)
			movedFolder = folder
		},
	}
	cat := i18n.New(Locales)
	tester := ui.NewTesterWith(func() {
		c := ui.Current()
		i18n.Bind(c, cat)
		theme.Apply(c, "", theme.Dark)
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { s.render(c, profiles, nil, protocol.SshID{}, false, true, cb) })
	}, 320, 480, ui.TesterOptions{})
	defer tester.Close()
	tester.SetLocale("en")
	tester.Frame()

	button := func(name string) ui.AccessInfo {
		t.Helper()
		for _, row := range tester.AccessAll() {
			if row.Role == ui.RoleButton && row.Name == name && !row.Offscreen && row.Bounds.H > 0 {
				return row
			}
		}
		t.Fatalf("missing visible button %q", name)
		return ui.AccessInfo{}
	}
	click := func(name string, mods ui.Modifiers) {
		b := button(name).Bounds
		tester.HoldModifiers(mods)
		tester.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tester.HoldModifiers(0)
		tester.Frame()
	}
	rightClick := func(name string) {
		b := button(name).Bounds
		tester.RightClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
		tester.Frame()
	}

	defer func() {
		if len(tester.Untracked())+len(tester.OwnedWrites())+len(tester.StoreWrites())+len(tester.StaticEffects()) != 0 {
			t.Errorf("untracked=%v owned=%v store=%v static=%v", tester.Untracked(), tester.OwnedWrites(), tester.StoreWrites(), tester.StaticEffects())
		}
	}()
	// Select Alpha, Beta, and Replica, then right-click Beta.
	click("Alpha", 0)
	click("Replica", ui.Shift)
	rightClick("Beta")
	menu := tester.Menu()
	if !slices.Contains(menu, "Delete") || !slices.Contains(menu, "Move to folder") {
		t.Fatalf("right-clicking a multi-selected SSH row did not show the batch context menu: %q", menu)
	}
	if slices.Contains(menu, "Run command") || slices.Contains(menu, "Transfer files") {
		t.Fatalf("multi-select context menu unexpectedly showed single-item SSH actions: %q", menu)
	}
	if err := tester.ChooseMenuItem("Delete"); err != nil {
		t.Fatalf("choose Delete: %v", err)
	}
	tester.Frame()
	if want := []protocol.SshID{alpha, beta}; !slices.Equal(removedBatch, want) {
		t.Fatalf("batch remove = %v, want %v", removedBatch, want)
	}
	if len(removedSingle) != 0 {
		t.Fatalf("single remove unexpectedly fired: %v", removedSingle)
	}
	if !button("Alpha").Selected || !button("Beta").Selected || !button("Replica").Selected {
		t.Fatal("right-clicking a selected row cleared the multi-selection")
	}

	// Batch move via submenu on multi-selected row.
	rightClick("Beta")
	if err := tester.ChooseMenuItem("Move to folder", "Ungrouped"); err != nil {
		t.Fatalf("choose Move to folder -> Ungrouped: %v", err)
	}
	tester.Frame()
	if want := []protocol.SshID{alpha, beta}; !slices.Equal(movedBatch, want) || movedFolder != "" {
		t.Fatalf("batch move = (%v, %q), want (%v, %q)", movedBatch, movedFolder, want, "")
	}

	// Right-clicking an unselected row (Gamma) replaces selection with Gamma and shows single-item menu.
	rightClick("Gamma")
	if !button("Gamma").Selected || button("Alpha").Selected || button("Beta").Selected {
		t.Fatal("right-clicking an unselected row did not replace selection with that row")
	}
	menu = tester.Menu()
	if !slices.Contains(menu, "Edit") || !slices.Contains(menu, "Delete") {
		t.Fatalf("right-clicking an unselected row did not show single-item menu: %q", menu)
	}
	if err := tester.ChooseMenuItem("Delete"); err != nil {
		t.Fatalf("choose Delete: %v", err)
	}
	tester.Frame()
	if want := []protocol.SshID{gamma}; !slices.Equal(removedSingle, want) {
		t.Fatalf("single remove = %v, want %v", removedSingle, want)
	}
}
