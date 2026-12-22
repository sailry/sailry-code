package desktop

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/sailry/sailry-harness/sdk/desktop/i18n"
	"github.com/sailry/sailry-harness/sdk/desktop/native"
	"github.com/sailry/sailry-harness/sdk/desktop/theme"
)

func TestRetainedGitPatchAndStatusKeepDraft(t *testing.T) {
	project := &native.Project{ID: "test", Data: &native.WorkspaceData{Changes: []native.WorkspaceChange{{Path: "a.go", Unstaged: "M"}, {Path: "b.go", Unstaged: "M"}}}}
	pr := viewOf(project)
	project.Git.Show(allChanges)
	mounts := 0
	tt := ui.NewTester(func() {
		mounts++
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { pr.document(c, project.Git.Change, func() bool { return false }) })
			ui.Column().Style(s.Width(336)).Children(func() { pr.GitRepository(c, true, false, project.Git.Show, nil) })
		})
	}, 1100, 760)
	t.Cleanup(func() {
		if tt != nil {
			tt.Close()
		}
	})
	tt.SetLocale("en")
	tt.Frame()
	before := mounts
	label := i18n.In("en", "git_commit_message")
	if err := tt.Focus(label); err != nil {
		t.Fatalf("commit editor: %v; %v", err, tt.Texts())
	}
	tt.Type("draft")
	b := pr.bindings()
	other := b.patches["b.go"]
	if other == nil || len(b.patches) != 2 {
		t.Fatalf("mounted patches: %v", b.patches)
	}
	project.Data.Changes[0].Hunks = native.ParseDiff("@@ -1 +1 @@\n-before\n+after\n")
	pr.GitDiffChanged("a.go")
	tt.Frame()
	if b.patches["b.go"] != other {
		t.Fatal("patch notification remounted the other file")
	}
	project.Data.Changes[0].Added = 2
	pr.GitReviewChanged()
	tt.Frame()
	tt.Type(" preserved")
	if mounts != before || !tt.Focused(label) || pr.view.commit != "draft preserved" || !tt.HasText("+2") {
		t.Fatalf("status change lost the editor: mounts=%d, focused=%v, draft=%q, texts=%v", mounts, tt.Focused(label), pr.view.commit, tt.Texts())
	}
	project.Git.Show("a.go")
	pr.GitSelectionChanged()
	tt.Frame()
	if len(b.patches) != 1 || b.patches["a.go"] == nil {
		t.Fatal("combined diff subscriptions survived the tab change")
	}
	tt.Close()
	tt = nil
	if len(b.patches) != 0 {
		t.Fatal("patch subscriptions survived unmount")
	}
}

func TestRetainedGitNavigatorAndHistory(t *testing.T) {
	project := &native.Project{ID: "test", Data: &native.WorkspaceData{
		Changes: []native.WorkspaceChange{{Path: "src/a.go", Unstaged: "M"}, {Path: "b.go", Staged: "A"}},
		Repo:    native.WorkspaceRepository{Commits: []native.WorkspaceCommit{{ID: "0123456789", Message: "first", Parents: []string{}}}},
	}}
	pr := viewOf(project)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		box := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
		pr.GitKeys(c, box)
		box.Children(func() { pr.GitRepository(c, true, false, project.Git.Show, nil); pr.GitDialogs(c) })
	}, 360, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	click := func(role ui.AccessRole, label string) {
		t.Helper()
		e, ok := tt.AccessByRole(role, label)
		if !ok || e.Bounds.W <= 0 || e.Bounds.H <= 0 {
			t.Fatalf("missing row %s: %v", label, tt.Texts())
		}
		tt.ClickAt(ui.Point{X: e.Bounds.X + e.Bounds.W/2, Y: e.Bounds.Y + e.Bounds.H/2})
		tt.Frame()
	}
	click(ui.RoleTreeItem, "src")
	if _, ok := tt.AccessByRole(ui.RoleTreeItem, "a.go"); ok {
		t.Fatal("folder did not collapse")
	}
	click(ui.RoleTreeItem, "src")
	click(ui.RoleTreeItem, "a.go")
	if pr.Git.Change() != "src/a.go" {
		t.Fatalf("opened %q", pr.Git.Change())
	}
	tt.Key(ui.Ctrl, ui.KeyG)
	if !pr.view.chord {
		t.Fatal("shortcut scope lost its prefix")
	}
	tt.Key(0, ui.KeyDown)
	if pr.view.chord {
		t.Fatal("tree navigation did not consume the chord")
	}
	if err := tt.Click(i18n.In("en", "git_view_history")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	click(ui.RoleListItem, "first")
	if pr.view.commitID != "0123456789" {
		t.Fatalf("selected commit %q", pr.view.commitID)
	}
}

func TestCombinedDiffRetainsFilesAcrossSelectionAndStatus(t *testing.T) {
	project := &native.Project{ID: "test", Data: &native.WorkspaceData{Changes: []native.WorkspaceChange{{Path: "a.go", Unstaged: "M"}, {Path: "b.go", Unstaged: "M"}}}}
	pr := viewOf(project)
	project.Git.Show(allChanges)
	tt := ui.NewTester(func() {
		c := ui.Current()
		theme.Apply(c, "", theme.Light)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() { pr.document(c, project.Git.Change, func() bool { return false }) })
			ui.Column().Style(s.Width(336)).Children(func() { pr.GitRepository(c, true, false, project.Git.Show, nil) })
		})
	}, 1100, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()
	b := pr.bindings()
	first, second := b.patches["a.go"], b.patches["b.go"]
	if first == nil || second == nil {
		t.Fatal("combined files are not mounted")
	}
	made := tt.Stats().Made
	if err := tt.Click(i18n.In("en", "git_diff")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if n := tt.Stats().Made - made; n > 0 {
		t.Errorf("clicking the active Diff button built %d nodes", n)
	}
	if b.patches["a.go"] != first || b.patches["b.go"] != second {
		t.Error("clicking the active Diff button remounted all editors")
	}
	project.Data.Changes = []native.WorkspaceChange{{Path: "b.go", Unstaged: "M"}, {Path: "a.go", Added: 47, Unstaged: "M"}}
	pr.GitReviewChanged()
	tt.Frame()
	if !tt.HasText("+47") || b.patches["a.go"] != first || b.patches["b.go"] != second {
		t.Error("fresh status reordered or replaced mounted files incorrectly")
	}
	project.Data.Changes[0].Diff = native.WorkspaceDiffState{Scope: "all", Binary: true, Size: 512}
	pr.GitDiffChanged("b.go")
	tt.Frame()
	if !tt.HasText(i18n.In("en", "git_diff_binary")) {
		t.Fatalf("patch did not follow replacement entry: %v", tt.Texts())
	}
	heading, ok := tt.AccessByRole(ui.RoleButton, "b.go")
	if !ok {
		t.Fatalf("missing b.go heading: %v", tt.Texts())
	}
	point := heading.Bounds.Center()
	tt.Press(point, 0)
	tt.Frame()
	made = tt.Stats().Made
	for range 3 {
		pr.GitReviewChanged()
		tt.Frame()
	}
	if n := tt.Stats().Made - made; n > 0 {
		t.Errorf("equivalent status updates built %d nodes", n)
	}
	tt.Release(point)
	tt.Frame()
	if b.patches["b.go"] != nil {
		t.Error("equivalent status updates interrupted the heading click")
	}
	project.Data.Changes = project.Data.Changes[1:]
	pr.GitReviewChanged()
	tt.Frame()
	if len(b.patches) != 1 || b.patches["a.go"] != first {
		t.Fatal("removing a file also replaced the surviving editor")
	}
}
