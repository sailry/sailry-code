package desktop

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	files "github.com/sailry/sailry-code/modules/code/files/desktop"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	fixtures "github.com/sailry/sailry-harness/sdk/desktop/testing"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
	"github.com/sailry/sailry-harness/sdk/native/protocol"
)

func TestComposerBranchMenuTracksLateRefs(t *testing.T) {
	pr := viewOf(fixtures.PreviewProject(false))
	repo := &pr.Data.Repo
	repo.Branch = "main"
	repo.Branches = []native.WorkspaceBranch{{Name: "main"}}
	selected := ""
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Box().Style(style.PaddingTop(320)).Children(func() {
			pr.checkoutControl(c, false, native.GitComposerContext{
				Enabled: true, Draft: true,
				SelectCheckout: func(name string) bool { selected = name; return true },
			})
		})
	}, 520, 450)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()
	if err := tt.Click("main"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	repo.Branches = append(repo.Branches, native.WorkspaceBranch{Name: "topic"})
	pr.changed(gitRefs)
	tt.Frame()
	if reads := tt.Untracked(); len(reads) != 0 {
		t.Errorf("branch menu read outside binding: %v", reads)
	}
	item, ok := tt.AccessByRole(ui.RoleMenuItem, "topic")
	if !ok {
		t.Fatalf("late branch missing in open menu: %v", tt.Texts())
	}
	tt.Press(item.Bounds.Center(), 0)
	for i := range 3 {
		repo.Branches = slices.Clone(repo.Branches)
		if i > 0 {
			repo.Branches[0].Tracking = "origin/main"
		}
		pr.changed(gitRefs)
		tt.Frame()
	}
	tt.Release(item.Bounds.Center())
	tt.Frame()
	if selected != "topic" {
		t.Fatalf("unchanged refs lost the pending click: %q", selected)
	}
	if diagnostics := tt.DisposedMemos(); len(diagnostics) != 0 {
		t.Fatalf("menu used a disposed branch list: %v", diagnostics)
	}
}

func TestOpenBranchPickerReceivesBranchList(t *testing.T) {
	for _, key := range []string{"git_manage_branches", "git_checkout"} {
		t.Run(key, func(t *testing.T) { testBranchPickerRefresh(t, key) })
	}
}

func testBranchPickerRefresh(t *testing.T, key string) {
	pr := viewOf(fixtures.PreviewProject(false))
	pr.Data.Repo.Branches = nil
	window := ui.NewTester(func() {
		c := ui.Current()
		menus := pr.menus(c)
		items := menus.management()
		if key == "git_checkout" {
			items = menus.checkout()
		}
		menus.choose(key, items, key).run(c)
		pr.view.picker.query = "topic"
		pr.projectBranches(c, protocol.GitBranches{Entries: []protocol.GitBranch{{Name: "topic"}}})
	}, 400, 300)
	defer window.Close()
	window.Frame()
	picker := pr.view.picker
	if !picker.open || picker.query != "topic" || !slices.ContainsFunc(picker.items, func(a action) bool { return a.label == "topic" }) {
		t.Fatal("the open branch picker lost its query or omitted the newly loaded branch")
	}
}

// pageTester hosts the shared workspace controls in two test columns.
func pageTester(t *testing.T, k native.PanelKind) (*repository, *ui.Tester) {
	t.Helper()
	pr := viewOf(fixtures.PreviewProject(false))
	// Opaque surfaces: the frost of menus and popovers costs most of a
	// headless frame and none of the assertions.
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		pageView(c, k, pr)
	}, 1100, 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceTransparency: true}})
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	return pr, tt
}

// pageView isolates the shared workspace controls from the shell's own layout.
func pageView(c *ui.Context, k native.PanelKind, pr *repository) func(float32) {
	initial := pr.view.side
	if k == Files {
		initial = sideWidth
	}
	width := ui.NewSignal(initial)
	box := ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Align(style.Stretch))
	if k == Changes {
		pr.GitKeys(c, box)
	}
	box.Children(func() {
		ui.Column().Key("document").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			document := ui.Column().Key(k).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
			size := document.Size()
			document.Children(func() {
				if k == Files {
					pr.Files.Show(pr.Files.File())
				} else {
					pr.Git.Show(pr.Git.Change())
				}
				pr.ActionDialog(c)
				if k == Files {
					ui.Dynamic(func() { pr.bindings().selection.Get(); pr.FileEditor(c, pr.Files.File(), true) })
					return
				}
				narrow := ui.NewMemo(func() bool { return native.NarrowDiff(size.Get().Width) })
				pr.document(c, pr.Git.Change, narrow.Get)
				pr.GitDialogs(c)
			})
		})
		ui.Column().Key("details").Style(style.Width(width.Get), style.Shrink(0), style.MinHeight(0)).Children(func() {
			ui.Column().Key(k).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
				if k == Files {
					files.Page().RenderDetails(c, native.NewPreview(native.Assemble(files.Register)), pr.Project)
					return
				}
				pr.GitRepository(c, true, false, pr.Git.Show, func(string) {})
			})
		})
	})
	// Graph labels use the same width as the retained details column.
	return func(next float32) {
		pr.view.side = next
		width.Set(next)
	}
}

// shot writes the last frame to $SAILRY_SNAPSHOTS/name.png, when set.
func shot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("SAILRY_SNAPSHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func en(key string, args ...any) string { return i18n.In("en", key, args...) }

// clickRole clicks the element of role named name.
func clickRole(t *testing.T, tt *ui.Tester, r ui.AccessRole, name string, mods ui.Modifiers) {
	t.Helper()
	e, ok := tt.AccessByRole(r, name)
	if !ok {
		t.Fatalf("no %v %q: %q", r, name, tt.Texts())
	}
	b := e.Bounds
	tt.Press(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}, mods)
	tt.Release(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// rightClickRow right-clicks the tree row named name.
func rightClickRow(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	e, ok := tt.AccessByRole(ui.RoleTreeItem, name)
	if !ok {
		t.Fatalf("no row %q: %q", name, tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: e.Bounds.X + e.Bounds.W/2, Y: e.Bounds.Y + e.Bounds.H/2})
}

// clickMenu clicks the menu item named name.
func clickMenu(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	for _, r := range []ui.AccessRole{ui.RoleMenuItem, ui.RoleMenuItemCheckBox} {
		if _, ok := tt.AccessByRole(r, name); ok {
			clickRole(t, tt, r, name, 0)
			return
		}
	}
	t.Fatalf("no menu item %q: %q", name, tt.Texts())
}

// An add-only file keeps its counts in the same columns as a mixed change.
func TestGitPanelChangeColumns(t *testing.T) {
	split, share := false, float32(0)
	panel, pr, tt := viewTester(t, 360, &split, &share)
	pr.Data.Changes = []native.WorkspaceChange{
		{Path: "a.go", Unstaged: "M", Added: 105, Removed: 37},
		{Path: "b.go", Unstaged: "M", Added: 8},
		{Path: "c.go", Unstaged: "M", Removed: 6},
	}
	panel.Show(native.PanelTab{Kind: Changes})
	tt.Frame()
	tt.Frame()
	for _, name := range []string{en("git_tracked"), "a.go", "b.go", "c.go"} {
		row, ok := tt.AccessByRole(ui.RoleTreeItem, name)
		if !ok || row.Bounds.X != 0 || row.Bounds.W != 360 {
			t.Fatalf("row %q has a second viewport inset: %+v (found %v)", name, row.Bounds, ok)
		}
	}
	end := func(text string) float32 {
		t.Helper()
		b, ok := tt.Find(text)
		if !ok {
			t.Fatalf("no %q in %q", text, tt.Texts())
		}
		return b.X + b.W
	}
	if end("+8") != end("−37") || end("−37") != end("−6") || end("+105") >= end("−37") {
		t.Fatal("one-sided changes must end at the right edge of the counts")
	}
}

// The Git page's changes, menus, history and whole diff; each case on its own page.
func TestGitPage(t *testing.T) {
	t.Run("InitializeSpacing", func(t *testing.T) {
		pr := viewOf(fixtures.PreviewProject(false))
		var sent GitAction
		pr.Actions = &Actions{Git: func(_ *ui.Context, action GitAction) { sent = action }}
		pr.SetGitState(GitState{Known: true, Kind: "directory"})
		pr.GitReviewChanged()
		tt := ui.NewTester(func() {
			c := ui.Current()
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				ui.Column().Key(Changes).Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
					pr.GitRepository(c, true, false, pr.Git.Show, nil)
				})
			})
		}, 320, 640)
		t.Cleanup(tt.Close)
		tt.SetLocale("en")
		tt.Frame()
		label, foundLabel := tt.Find(en("git_directory_title"))
		button, foundButton := tt.AccessByRole(ui.RoleButton, en("git_initialize"))
		if !foundLabel || !foundButton {
			t.Fatalf("the initialization state is incomplete: %q", tt.Texts())
		}
		if gap := button.Bounds.Y - label.Y - label.H; gap < 0 || gap > 24 {
			t.Fatalf("the button is %g DIP below the title, want it within 24 DIP", gap)
		}
		clickRole(t, tt, ui.RoleButton, en("git_initialize"), 0)
		if sent.Kind != "git_initialize" {
			t.Fatalf("initialization sent %q", sent.Kind)
		}
	})
	// The changes start grouped tracked and untracked, as folders; the ⋯
	// menu's View options regroup them by staging and list them flat.
	t.Run("GroupedSections", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		for _, s := range []string{"Tracked", "Untracked", "docs", "example.md"} {
			if _, ok := tt.AccessByRole(ui.RoleTreeItem, s); !ok {
				t.Fatalf("no row %q: %q", s, tt.Texts())
			}
		}
		shot(t, tt, "git-grouped")
		clickRole(t, tt, ui.RoleMenuButton, en("git_actions"), 0)
		for _, s := range []string{en("git_view_options"), en("git_stash_menu"), en("git_tags"), en("git_output")} {
			if !tt.HasText(s) {
				t.Fatalf("the actions menu has no %q: %q", s, tt.Texts())
			}
		}
		clickMenu(t, tt, en("git_view_options"))
		if !tt.HasText(en("git_group_staged")) {
			t.Fatalf("View options does not open: %q", tt.Texts())
		}
		shot(t, tt, "git-actions-menu")
		clickMenu(t, tt, en("git_group_staged"))
		if pr.view.nav.grouping != "staged" {
			t.Fatalf("grouping %q", pr.view.nav.grouping)
		}
		for _, s := range []string{"Staged", "Unstaged"} {
			if _, ok := tt.AccessByRole(ui.RoleTreeItem, s); !ok {
				t.Fatalf("no group %q: %q", s, tt.Texts())
			}
		}
		// Collapsing a group hides its rows.
		clickRole(t, tt, ui.RoleTreeItem, "Staged", 0)
		if _, ok := tt.AccessByRole(ui.RoleTreeItem, "legacy.go"); ok {
			t.Fatal("the closed group still lists its changes")
		}
		// A change opens its diff, selected in its group.
		clickRole(t, tt, ui.RoleTreeItem, "README.md", 0)
		if pr.Git.Change() != "README.md" || pr.Git.Scope() != "unstaged" {
			t.Fatalf("shown %q in %q", pr.Git.Change(), pr.Git.Scope())
		}
		if row, ok := tt.AccessByRole(ui.RoleTreeItem, "README.md"); !ok || !row.Selected {
			t.Fatal("the change shown is not selected")
		}
	})
	// A change's right-click menu is the system's, acting on every change of
	// a folder; discarding asks first, naming them.
	t.Run("ChangeMenu", func(t *testing.T) {
		_, tt := pageTester(t, Changes)
		rightClickRow(t, tt, "docs")
		items := tt.Menu()
		if slices.Contains(items, en("git_open_source")) || !slices.Contains(items, en("git_discard_changes")) {
			t.Fatalf("a folder's menu %q", items)
		}
		if err := tt.ChooseMenuItem(en("git_discard_changes")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		if !tt.HasText(en("git_discard_confirm") + "\ndocs/example.md") {
			t.Fatalf("no confirmation naming the change: %q", tt.Texts())
		}
	})
	// HEAD cannot restore a new file: discarding one discards as Discard all
	// does and says the file moves to Trash; a change HEAD holds is restored.
	t.Run("DiscardNewFile", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		var sent GitAction
		pr.Actions = &Actions{Git: func(_ *ui.Context, a GitAction) { sent = a }}
		pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
		pr.GitReviewChanged()
		tt.Frame()
		for _, o := range []struct{ row, path, kind, message string }{
			{"floating.go", "internal/kit/floating.go", "git_discard_all", "git_discard_all_confirm"},
			{"README.md", "README.md", "git_discard_changes", "git_discard_confirm"},
		} {
			rightClickRow(t, tt, o.row)
			if err := tt.ChooseMenuItem(en("git_discard_changes")); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
			if cf := pr.view.confirm; !cf.open || cf.message != en(o.message) || cf.target != o.path {
				t.Fatalf("%s: confirmation %+v", o.row, cf)
			}
			clickRole(t, tt, ui.RoleButton, en("git_discard_changes"), 0)
			if sent.Kind != o.kind || !slices.Equal(sent.Paths, []string{o.path}) {
				t.Fatalf("%s: sent %+v", o.row, sent)
			}
		}
		// Undo in the whole diff discards as Discard all does, for any change.
		clickRole(t, tt, ui.RoleButton, en("git_diff"), 0)
		// Undo sits inside the heading button, which is one accessible element.
		undo, ok := tt.Find(en("turn_changes_undo"))
		if !ok {
			t.Fatalf("no Undo: %q", tt.Texts())
		}
		tt.ClickAt(ui.Point{X: undo.X + undo.W/2, Y: undo.Y + undo.H/2})
		tt.Frame()
		if cf := pr.view.confirm; !cf.open || cf.message != en("git_discard_all_confirm") {
			t.Fatalf("Undo's confirmation %+v", cf)
		}
		clickRole(t, tt, ui.RoleButton, en("turn_changes_undo"), 0)
		if sent.Kind != "git_discard_all" || len(sent.Paths) != 1 {
			t.Fatalf("Undo sent %+v", sent)
		}
	})
	// Staging a conflicted file from its own row records its resolution;
	// Stage all, a folder and a group leave the conflict.
	t.Run("StageResolvesConflict", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		var sent GitAction
		pr.Actions = &Actions{Git: func(_ *ui.Context, a GitAction) { sent = a }}
		pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true, Conflicts: map[string]bool{"README.md": true}})
		pr.GitReviewChanged()
		tt.Frame()
		if paths := pr.stagePaths(pr.Data.Changes, false); slices.Contains(paths, "README.md") || len(paths) == 0 {
			t.Fatalf("Stage all sends %q", paths)
		}
		rightClickRow(t, tt, "README.md")
		if err := tt.ChooseMenuItem(en("git_stage")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if sent.Kind != "git_stage" || !slices.Equal(sent.Paths, []string{"README.md"}) {
			t.Fatalf("sent %+v", sent)
		}
	})
	// Commit's menu commits, amends or commits and pushes; Amend fills the
	// message with the last commit's and shows that it amends.
	t.Run("CommitSplitMenu", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		if b, ok := tt.AccessByRole(ui.RoleButton, en("git_commit")); !ok || !b.Disabled {
			t.Fatal("Commit is enabled without a message")
		}
		more, ok := tt.AccessByRole(ui.RoleMenuButton, en("more"))
		for _, a := range tt.AccessAll() {
			// The commit box's caret is the lower of the two.
			if a.Role == ui.RoleMenuButton && a.Name == en("more") && a.Bounds.Y > more.Bounds.Y {
				more = a
			}
		}
		if !ok {
			t.Fatalf("no commit menu: %q", tt.Texts())
		}
		tt.ClickAt(ui.Point{X: more.Bounds.X + more.Bounds.W/2, Y: more.Bounds.Y + more.Bounds.H/2})
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
		for _, s := range []string{en("git_commit_amend"), en("git_commit_push"), en("git_commit_sync")} {
			if !tt.HasText(s) {
				t.Fatalf("the commit menu has no %q: %q", s, tt.Texts())
			}
		}
		shot(t, tt, "git-commit-menu")
		clickMenu(t, tt, en("git_commit_amend"))
		if !pr.view.amend || pr.view.commit != pr.Data.Repo.Commits[0].Message || !tt.HasText(en("git_amend")) {
			t.Fatalf("amend %v, message %q", pr.view.amend, pr.view.commit)
		}
		// Committing would write the repository.
		clickRole(t, tt, ui.RoleButton, en("git_commit"), 0)
		if !tt.HasText(en("preview_notice")) {
			t.Fatalf("committing does not tell the preview: %q", tt.Texts())
		}
	})
	// The history is a graph: each commit's subject and short ID, the names
	// at it, and a row over it that says the rest and takes the click.
	t.Run("History", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		if err := tt.Click(en("git_view_history")); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		for _, s := range []string{"Port the Git panel's grouped changes", "9f2c41a", "Merge branch 'split-view'"} {
			if !tt.HasText(s) {
				t.Fatalf("the history has no %q: %q", s, tt.Texts())
			}
		}
		if _, ok := tt.AccessByRole(ui.RoleList, en("git_view_history")); !ok {
			t.Fatalf("the history is not the graph: %q", tt.Texts())
		}
		// At the list's first width the author, the age and the names are
		// left to the tooltip, which also describes the row.
		if row, _ := tt.AccessByRole(ui.RoleListItem, "Port the Git panel's grouped changes"); row.Description != "Port the Git panel's grouped changes\n9f2c41ab · Ada Chen · 40 min ago · main" {
			t.Fatalf("the row's tooltip %q", row.Description)
		}
		shot(t, tt, "git-history")
		// A click chooses the commit and reads its changes.
		var read string
		var sent GitAction
		pr.Actions = &Actions{ReadCommit: func(id string) { read = id }, Git: func(_ *ui.Context, a GitAction) { sent = a }}
		pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
		pr.GitReviewChanged()
		tt.Frame()
		merge := pr.Data.Repo.Commits[1]
		mergeRow := func() ui.AccessInfo {
			row, _ := tt.AccessByRole(ui.RoleListItem, "Merge branch 'split-view'")
			return row
		}
		clickRole(t, tt, ui.RoleListItem, "Merge branch 'split-view'", 0)
		if row := mergeRow(); pr.view.commitID != merge.ID || read != merge.ID || !row.Selected {
			t.Fatalf("chosen %q, read %q, selected %v", pr.view.commitID, read, row.Selected)
		}
		// The right-click menu is the system's and acts at the commit.
		menu := func(item string) {
			t.Helper()
			row := mergeRow()
			tt.RightClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
			if err := tt.ChooseMenuItem(en(item)); err != nil {
				t.Fatalf("%v: %q", err, tt.Menu())
			}
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()
		}
		menu("git_copy_commit_id")
		if got := tt.Clipboard(); got != merge.ID {
			t.Fatalf("copied %q", got)
		}
		menu("git_cherry_pick")
		if cf := pr.view.confirm; !cf.open || cf.message != en("git_cherry_pick_confirm") || cf.target != "e5a31c7f Merge branch 'split-view'" {
			t.Fatalf("the confirmation %+v", cf)
		}
		clickRole(t, tt, ui.RoleButton, en("git_cherry_pick"), 0)
		if sent.Kind != "git_cherry_pick" || sent.Target != merge.ID {
			t.Fatalf("sent %+v", sent)
		}
		// The list grows at its end while the repository has more commits.
		more := 0
		pr.Actions.GitHistory = func() { more++ }
		pr.setHistoryFixture(GitHistoryState{Next: true})
		tt.Frame()
		clickRole(t, tt, ui.RoleButton, en("files_load_more"), 0)
		pr.setHistoryFixture(GitHistoryState{Next: true, Loading: true})
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, en("files_load_more")); more != 1 || ok {
			t.Fatalf("Load more read %d times, shown while reading %v", more, ok)
		}
		pr.setHistoryFixture(GitHistoryState{})
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, en("files_load_more")); ok {
			t.Fatal("Load more shows with nothing more to read")
		}
		// A Node that sends no parents has the plain list, with the same rows.
		pr.Data.Repo.Commits[2].Parents = nil
		pr.changed(gitLog)
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleList, en("git_view_history")); ok || !tt.HasText("Ada Chen") || !tt.HasText("9f2c41ab") {
			t.Fatalf("no plain list without parents: %q", tt.Texts())
		}
	})
	// A row takes its click in the frame the history first shows: the
	// graph's arrival moves the graph's own rows, not the ones over them.
	t.Run("HistoryClickAtOnce", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		pr.view.view = 1
		pr.changed(gitNavigation)
		tt.Frame()
		row, ok := tt.AccessByRole(ui.RoleListItem, "Merge branch 'split-view'")
		if !ok {
			t.Fatalf("no row in the first frame: %q", tt.Texts())
		}
		tt.ClickAt(ui.Point{X: row.Bounds.X + row.Bounds.W/2, Y: row.Bounds.Y + row.Bounds.H/2})
		tt.Frame()
		if pr.view.commitID != pr.Data.Repo.Commits[1].ID {
			t.Fatalf("the click chose %q", pr.view.commitID)
		}
	})
	// Lanes keep every line the graph draws ending at a dot; the names at
	// a commit are ordered and cut to the room.
	t.Run("HistoryLanes", func(t *testing.T) {
		commit := func(id string, parents ...string) native.WorkspaceCommit {
			return native.WorkspaceCommit{ID: id, Parents: append([]string{}, parents...)}
		}
		for _, o := range []struct {
			name    string
			commits []native.WorkspaceCommit
			want    []int
		}{
			{"line", []native.WorkspaceCommit{commit("c", "b"), commit("b", "a"), commit("a")}, []int{0, 0, 0}},
			{"merge", []native.WorkspaceCommit{commit("m", "a", "b"), commit("a", "r"), commit("b", "r"), commit("r")}, []int{0, 0, 1, 0}},
			{"two heads", []native.WorkspaceCommit{commit("x", "r"), commit("y", "r"), commit("r")}, []int{0, 1, 0}},
			{"parent beyond the page", []native.WorkspaceCommit{commit("m", "a", "gone"), commit("a", "far"), commit("z", "far")}, []int{0, 0, 1}},
			{"lines that leave the list keep their lanes", []native.WorkspaceCommit{commit("x", "far"), commit("y", "far"), commit("z")}, []int{0, 1, 2}},
			{"a freed lane is taken again", []native.WorkspaceCommit{commit("m", "a", "b"), commit("b", "a"), commit("a", "r"), commit("n", "r", "q"), commit("q", "r"), commit("r")}, []int{0, 1, 0, 1, 1, 0}},
		} {
			if got, ok := graphLanes(o.commits); !ok || !slices.Equal(got, o.want) {
				t.Errorf("%s: lanes %v (%v), want %v", o.name, got, ok, o.want)
			}
		}
		if _, ok := graphLanes([]native.WorkspaceCommit{commit("b", "a"), {ID: "a"}}); ok {
			t.Error("lanes for a commit whose parents are not known")
		}
		refs := []string{"remotes/origin/main", "tags/v1", "heads/topic", "HEAD", "heads/main", "heads/main"}
		if got := refLabels(refs, "main"); !slices.Equal(got, []string{"main", "v1", "topic", "origin/main"}) {
			t.Errorf("names %q", got)
		}
		if got := refLabels([]string{"HEAD", "tags/v1"}, ""); !slices.Equal(got, []string{"HEAD", "v1"}) {
			t.Errorf("detached names %q", got)
		}
		labels := []string{"feature/rate-limit", "v2", "origin/feature/rate-limit"}
		for _, o := range []struct {
			room float32
			most int
			want []string
		}{{400, 3, labels}, {180, 3, []string{"feature/rate-limit", "v2"}}, {210, 3, []string{"feature/rate-limit", "v2", "+1"}},
			{100, 3, []string{"feature/rat…"}}, {50, 3, nil}, {400, 1, []string{"feature/rate-limit", "+2"}}, {140, 1, []string{"feature/rate-limit"}}} {
			if got := fitRefs(labels, o.room, o.most); !slices.Equal(got, o.want) {
				t.Errorf("room %v, at most %d: names %q, want %q", o.room, o.most, got, o.want)
			}
		}
	})
	// The button at the end of a diff's footer chooses unified or side by
	// side for every diff of the window; no row heads a diff.
	// The list beside its document or above it, by the host's width.
	// The review's frames, written only when $SAILRY_SNAPSHOTS names a
	// folder: the demo repository's history as a graph, at the list's first
	// width and widened, and a change's diff unified and split, at 2x in
	// both appearances.
	t.Run("Snapshots", func(t *testing.T) {
		if os.Getenv("SAILRY_SNAPSHOTS") == "" {
			t.Skip("SAILRY_SNAPSHOTS is not set")
		}
		for _, mode := range []theme.Mode{theme.Light, theme.Dark} {
			name := map[theme.Mode]string{theme.Light: "light", theme.Dark: "dark"}[mode]
			pr := viewOf(fixtures.PreviewProject(true))
			split := false
			var setSide func(float32)
			tt := ui.NewTesterWith(func() {
				c := ui.Current()
				theme.Apply(c, "", mode)
				fixtures.BindWorkspaceLayout(c, &split, nil)
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(func() style.Color { return theme.Of(c).Background })).Children(func() { setSide = pageView(c, Changes, pr) })
			}, 1180, 760, ui.TesterOptions{Dark: mode == theme.Dark, Preferences: ui.Preferences{ReduceTransparency: true}})
			t.Cleanup(tt.Close)
			tt.SetLocale("en")
			tt.SetScale(2)
			rest := func() {
				tt.Frame()
				tt.Advance(2 * time.Second)
				tt.Frame()
			}
			pr.view.view, pr.view.commitID = 1, pr.Data.Repo.Commits[1].ID
			pr.changed(gitNavigation | gitCommitSelection)
			rest()
			shot(t, tt, "git-history-graph-"+name)
			history := func() ui.Rect {
				t.Helper()
				list, ok := tt.AccessByRole(ui.RoleList, en("git_view_history"))
				if !ok {
					t.Fatalf("missing history graph: %q", tt.Texts())
				}
				return list.Bounds
			}
			before := history()
			setSide(sideMax)
			rest()
			if wide := history(); wide.W-before.W != sideMax-sideWidth {
				t.Fatalf("history did not widen from %v to %v", before, wide)
			}
			shot(t, tt, "git-history-graph-wide-"+name)
			// A history longer than one read of the Node (100 commits): a
			// branch merged above the hundredth commit and forked below it,
			// so its lane runs across where the second read begins.
			demo := pr.Data.Repo.Commits
			pr.Data.Repo.Commits = longHistory()
			pr.view.commitID = ""
			pr.changed(gitCommitSelection | gitLog)
			rest()
			list := history()
			tt.Scroll(ui.Point{X: list.X + 40, Y: list.Y + 200}, 0, 92*36)
			tt.MoveTo(ui.Point{X: 8, Y: 400})
			rest()
			if row, ok := tt.AccessByRole(ui.RoleListItem, "Merge branch 'feature/export'"); !ok || row.Bounds.H <= 0 || row.Bounds.Y < list.Y || row.Bounds.Y >= 760 {
				t.Fatalf("continued history did not reveal the merge: %v", row.Bounds)
			}
			shot(t, tt, "git-history-graph-continued-"+name)
			pr.Data.Repo.Commits = demo
			setSide(sideWidth)
			pr.view.view = 0
			pr.changed(gitNavigation | gitLog)
			pr.showChange("internal/booking/reserve.go", "all")
			rest()
			shot(t, tt, "git-diff-unified-"+name)
			splitSnapshotDiff(t, tt, &split)
			rest()
			shot(t, tt, "git-diff-split-"+name)
			pr.showChange(allChanges, "all")
			rest()
			if n := dividers(tt); !split || n < 2 {
				t.Fatalf("all changes did not retain the split layout: split=%v dividers=%d", split, n)
			}
			shot(t, tt, "git-diff-split-all-"+name)
		}
	})
	// Ctrl+G then Down pulls, which the preview only tells. The key after
	// Ctrl+G completes the chord or drops it: a Down the list took, or one
	// pressed after another key, does not pull later.
	t.Run("Chord", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		press := func(mods ui.Modifiers, key ui.Key) {
			tt.Key(mods, key)
			tt.Frame()
		}
		pulled := func() bool { return tt.HasText(en("preview_notice")) }
		clickRole(t, tt, ui.RoleTreeItem, "docs", 0)
		press(ui.Ctrl, ui.KeyG)
		if !pr.view.chord {
			t.Fatal("Ctrl+G does not start the chord")
		}
		press(0, ui.KeyDown) // the list's own
		clickRole(t, tt, ui.RoleButton, en("git_expand_commit"), 0)
		press(0, ui.KeyDown)
		if pr.view.chord || pulled() {
			t.Fatalf("chord %v after the list took its key, pulled %v", pr.view.chord, pulled())
		}
		press(ui.Ctrl, ui.KeyG)
		press(0, ui.KeyUp)
		press(0, ui.KeyDown)
		if pr.view.chord || pulled() {
			t.Fatalf("chord %v after another key, pulled %v", pr.view.chord, pulled())
		}
		press(ui.Ctrl, ui.KeyG)
		press(0, ui.KeyDown)
		if pr.view.chord || !pulled() {
			t.Fatalf("chord %v, Ctrl+G Down does not pull: %q", pr.view.chord, tt.Texts())
		}
	})
	// Dropping a stash names it by its message and drops it by its ID.
	t.Run("StashDrop", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		var dropped GitAction
		pr.Actions = &Actions{Git: func(_ *ui.Context, a GitAction) { dropped = a }}
		pr.SetGitState(GitState{Known: true, Kind: "repository", Head: true})
		pr.GitReviewChanged()
		pr.setTargetsFixture([]string{"c0ffee"}, nil)
		tt.Frame()
		clickRole(t, tt, ui.RoleMenuButton, en("git_actions"), 0)
		clickMenu(t, tt, en("git_stash_menu"))
		clickMenu(t, tt, en("git_stash_drop"))
		message := pr.Data.Repo.Stashes[0]
		if err := tt.Click(message); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !pr.view.confirm.open || pr.view.confirm.target != message {
			t.Fatalf("the confirmation names %q, not the stash %q: %q", pr.view.confirm.target, message, tt.Texts())
		}
		clickRole(t, tt, ui.RoleButton, en("git_stash_drop"), 0)
		if dropped.Kind != "git_stash_drop" || dropped.Target != "c0ffee" {
			t.Fatalf("dropped %+v", dropped)
		}
	})
	// Diff opens every change's diff in one item.
	t.Run("AllChanges", func(t *testing.T) {
		pr, tt := pageTester(t, Changes)
		clickRole(t, tt, ui.RoleButton, en("git_diff"), 0)
		if pr.Git.Change() != allChanges || !tt.HasText(en("git_all_changes")) || !tt.HasText("legacy.go") {
			t.Fatalf("shown %q: %q", pr.Git.Change(), tt.Texts())
		}
		shot(t, tt, "git-all-changes")
	})
}

// The file tree's selection and keys; each case on its own page.
func longHistory() []native.WorkspaceCommit {
	id := func(kind string, n int) string {
		sum := sha1.Sum(fmt.Append(nil, kind, n))
		return hex.EncodeToString(sum[:8])
	}
	var out []native.WorkspaceCommit
	add := func(hash, message string, refs []string, parents ...string) {
		out = append(out, native.WorkspaceCommit{ID: hash, Message: message, Author: "Maya Lindqvist", Refs: refs,
			Time: native.PreviewTime.Add(-time.Duration(len(out)+1) * 3 * time.Hour), Parents: parents})
	}
	for n := 0; len(out) < 130; n++ {
		switch {
		case n == 95:
			add(id("a", n), "Merge branch 'feature/export'", nil, id("a", n+1), id("b", 0))
			for k := 0; k < 6; k++ {
				add(id("a", n+1+k), fmt.Sprintf("Tune query %d of the report", k+1), nil, id("a", n+2+k))
				parent := id("b", k+1)
				if k == 5 {
					parent = id("a", n+7)
				}
				var refs []string
				if k == 0 {
					refs = []string{"heads/feature/export"}
				}
				add(id("b", k), fmt.Sprintf("Export step %d", 6-k), refs, parent)
			}
			n += 6
		default:
			add(id("a", n), fmt.Sprintf("Change %d of the service", 130-n), nil, id("a", n+1))
		}
	}
	return out
}

const Changes = native.Changes
const Files = native.Files
const sideWidth = native.WorkspaceSideWidth
const sideMax = 480

type GitAction = native.GitAction
type GitState = native.GitState
type Actions = fixtures.Actions

func (pr *repository) setHistoryFixture(state GitHistoryState) {
	pr.view.log = state
	pr.changed(gitLog)
}
func (pr *repository) setTargetsFixture(stashes []string, tags map[string]string) {
	pr.view.stashIDs, pr.view.tagIDs = stashes, tags
}

// A conversation can review saved edits even in a folder without a repository.
func TestTurnReviewWithoutRepository(t *testing.T) {
	pr := viewOf(fixtures.PreviewProject(false))
	pr.Actions = &Actions{}
	review := true
	pr.host.TurnReview = func() bool { return review }
	const path = "assets/character_factory/live.gd"
	pr.Data.Changes = []native.WorkspaceChange{{Path: path, Status: "M", Unstaged: "M", Added: 44, Hunks: native.ParseDiff("@@ -1 +1 @@\n-old\n+new\n")}}
	pr.Git.Show(path)
	pr.view.view = 1
	pr.changed(gitNavigation)
	tt := ui.NewTester(func() { c := ui.Current(); pageView(c, Changes, pr) }, 1100, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	for _, state := range []GitState{{}, {Known: true, Kind: "directory"}} {
		pr.SetGitState(state)
		for _, target := range []string{path, allChanges} {
			pr.Git.Show(target)
			pr.GitReviewChanged()
			tt.Frame()
			tt.Frame()
			if tt.HasText(en("git_directory_title")) || tt.HasText(en("git_initialize")) || tt.HasText(en("git_stage")) || !tt.HasText("live.gd") || !tt.HasText("+44") {
				t.Fatalf("review %q (%+v) hidden by repository controls: %q", target, state, tt.Texts())
			}
			if target == path && !tt.HasText(path) {
				t.Fatalf("missing single-file diff: %q", tt.Texts())
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, en("turn_changes_undo")); ok {
				t.Fatal("combined review offered Git discard")
			}
		}
	}
	review = false
	pr.Git.Show(path)
	pr.GitReviewChanged()
	tt.Frame()
	if !tt.HasText(en("git_directory_title")) {
		t.Fatal("ordinary repository view lost its initialization state")
	}
}
